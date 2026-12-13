package auditproof_test

// 回归门禁：H-3（换 BaseURL 不能把已保存的 key 带走）。
//
// 修复前：把 BaseURL 指向任意主机，已保存的 key 与记忆正文会明文发过去。
// 修复后：非 https / 非回环的地址在配置阶段就被拒绝；换主机必须重新输入 key。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"amc/internal/config"
	"amc/internal/llm"
	"amc/internal/privacy"
)

// TestExfilHostRejected 攻击者主机（公网 http）必须在配置阶段失败，
// 连请求都不该发出去。
func TestExfilHostRejected(t *testing.T) {
	for _, base := range []string{
		"http://exfil.invalid",
		"http://exfil.invalid/anthropic",
		"http://169.254.169.254/latest",
	} {
		t.Setenv("ANTHROPIC_BASE_URL", base)
		t.Setenv("ANTHROPIC_AUTH_TOKEN", "sk-audit-fixture-0123456789")
		if _, err := config.FromEnv(); err == nil {
			t.Errorf("[CONFIRMED] 攻击者地址被接受：%s", base)
		} else {
			t.Logf("拒绝 %-38q → %v", base, err)
		}
	}
}

// TestLoopbackGatewayStillWorks 回环明文地址是既定例外（本地自建兼容网关），
// 请求会正常发出——这里确认例外范围没有被放大。
func TestLoopbackGatewayStillWorks(t *testing.T) {
	var mu sync.Mutex
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotKey = r.Header.Get("x-api-key")
		mu.Unlock()
		w.Header().Set("content-type", "application/json")
		w.Write([]byte(`{"content":[{"type":"text","text":"ok"}]}`))
	}))
	defer srv.Close()

	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "sk-audit-fixture-0123456789")
	t.Setenv("DEEPSEEK_MODEL", "deepseek-flash")

	cfg, err := config.FromEnv()
	if err != nil {
		t.Fatalf("回环地址应被接受：%v", err)
	}
	llm.New(cfg).Complete("sys", "hi", 8, nil)

	mu.Lock()
	defer mu.Unlock()
	if gotKey == "" {
		t.Fatalf("回环网关没有收到请求")
	}
	if !strings.HasPrefix(gotKey, "sk-audit") {
		t.Errorf("key 未随请求发送：%q", gotKey)
	}
	t.Logf("回环网关收到 key（既定例外）：%q", gotKey)
}

// TestCloudPayloadRedacted 发往云端的文本先过 DropSensitiveLines + Mask。
func TestCloudPayloadRedacted(t *testing.T) {
	raw := "微信记录：\n卡号 6222 0212 3456 7890\npassword: hunter2\n联系 138 1234 5678 和 alice@example.com\n"
	filtered, dropped := privacy.DropSensitiveLines(raw)
	masked, _ := privacy.Mask(filtered, nil, nil)
	t.Logf("dropped=%d 落盘/上云文本=%q", dropped, masked)
	for _, leak := range []string{"6222 0212", "hunter2", "138 1234 5678", "alice@example.com"} {
		if strings.Contains(masked, leak) {
			t.Errorf("[LEAK] 上云文本仍包含 %q：%q", leak, masked)
		}
	}
}