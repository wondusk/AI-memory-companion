package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"amc/internal/config"
	"amc/internal/llm"
)

// correctSpeech 会把「最近几句上下文 + 当前这句」一起发给云端做同音字纠错。
// 这条路径此前没有回归门禁：只要 redactForCloud 退步，原始手机号/姓名就会随
// 语音转写一起上云。这里锁住「请求体里只有脱敏后的文本」。
func TestCorrectSpeechSendsRedactedText(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物1]', '张三', 'person')",
	); err != nil {
		t.Fatalf("写入占位符表失败: %v", err)
	}

	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{{"type": "text", "text": "我的手机是 13812345678"}},
		})
	}))
	defer srv.Close()

	a.llmMu.Lock()
	a.client = llm.New(config.LLMConfig{
		APIKey: "test", BaseURL: srv.URL, Model: "test",
		MaxTokens: 512, Timeout: 5 * time.Second,
	})
	a.llmMu.Unlock()
	a.ctx = context.Background()

	a.recentSpeechMu.Lock()
	a.recentSpeech = []string{"上次 [人物1] 说要带报告"}
	a.recentSpeechMu.Unlock()

	a.correctSpeech("我的手机是 13812345678，张三让我提醒你")

	if len(bodies) == 0 {
		t.Fatal("纠错请求没有发出（检查 SpeechCorrect 默认值与 client 注入）")
	}
	// 只看 user 消息：system 里现在带着占位符规则本身，会提到 [L人物1]。
	var sent []string
	for _, body := range bodies {
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Fatalf("解析请求体失败: %v（%s）", err, body)
		}
		for _, m := range payload.Messages {
			if m.Role == "user" {
				sent = append(sent, m.Content)
			}
		}
	}
	joined := strings.Join(sent, "\n")
	if strings.Contains(joined, "13812345678") {
		t.Errorf("手机号不得出现在发往云端的请求体里：%s", joined)
	}
	if strings.Contains(joined, "张三") {
		t.Errorf("已知人物的真名不得出现在请求体里：%s", joined)
	}
	if !strings.Contains(joined, "[人物1]") {
		t.Errorf("上下文里已有的占位符应原样保留（否则会被改写成 [L人物1]）：%s", joined)
	}
	if strings.Contains(joined, "[L人物1]") {
		t.Errorf("库里已有的占位符不该被当成字面量隔离：%s", joined)
	}
}
