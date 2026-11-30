package ocr

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// UmiEngine 调用用户自己的 Umi-OCR HTTP 服务（默认 127.0.0.1:1224）。
type UmiEngine struct {
	URL     string
	Timeout time.Duration
	HTTP    *http.Client
}

// NewUmi 创建 Umi 客户端；url 为空时读取 UMI_OCR_URL。
func NewUmi(url string) *UmiEngine {
	if url == "" {
		url = os.Getenv("UMI_OCR_URL")
	}
	if url == "" {
		url = "http://127.0.0.1:1224"
	}
	url = strings.TrimRight(url, "/")
	return &UmiEngine{
		URL: url, Timeout: 30 * time.Second,
		HTTP: &http.Client{Timeout: 30 * time.Second},
	}
}

// Info 返回引擎信息。
func (e *UmiEngine) Info() Info {
	return Info{Engine: "umi", EngineDir: e.URL, CPUThreads: 1}
}

// RecognizePNG 通过 Umi HTTP API 识别。
func (e *UmiEngine) RecognizePNG(png []byte) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"base64":  base64.StdEncoding.EncodeToString(png),
		"options": map[string]any{"data.format": "text"},
	})
	req, err := http.NewRequest("POST", e.URL+"/api/ocr", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/json")
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return "", &Error{"连接 Umi-OCR 失败: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", &Error{"读取 Umi-OCR 响应失败: " + err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		return "", &Error{fmt.Sprintf("Umi-OCR 返回 HTTP %d", resp.StatusCode)}
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return "", &Error{"Umi-OCR 返回非 JSON"}
	}
	code := -1
	if v, ok := data["code"].(float64); ok {
		code = int(v)
	}
	if code == 101 {
		return "", nil
	}
	if code != 100 {
		return "", &Error{fmt.Sprintf("Umi-OCR 失败（code=%d）：%v", code, data["data"])}
	}
	return umiText(data["data"]), nil
}

func umiText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if obj, ok := item.(map[string]any); ok {
				if s, ok := obj["text"].(string); ok && s != "" {
					parts = append(parts, s)
				}
			} else if s, ok := item.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}