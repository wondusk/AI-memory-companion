package ocr

import "testing"

// 动态验证 H-2：Deploy 对不安全的自定义来源必须拒绝（不发起下载）。
func TestSecDyn_DeployRejectsUnsafeURL(t *testing.T) {
	cases := []struct{ name, url, sha string }{
		{"http-scheme", "http://example.com/x.7z", "deadbeef"},
		{"loopback", "https://127.0.0.1/x.7z", "deadbeef"},
		{"missing-sha", "https://example.com/x.7z", ""},
	}
	for _, c := range cases {
		_, err := Deploy(DeployOptions{Engine: "rapid", URL: c.url, SHA256: c.sha})
		if err == nil {
			t.Errorf("[H-2] %s: 预期拒绝，但被接受", c.name)
		} else {
			t.Logf("[H-2] %s -> 已拒绝: %v", c.name, err)
		}
	}
}
