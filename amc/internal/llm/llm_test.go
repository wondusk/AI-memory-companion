package llm

import (
	"bytes"
	"net/http"
	"net/url"
	"testing"
)

// TestSameOriginRedirect 锁住同源重定向策略：scheme、主机、端口三者都必须一致。
// 回归背景：早期实现只比 Hostname()，https → http 降级与同主机换端口都会放行，
// 导致 x-api-key 明文外发。
func TestSameOriginRedirect(t *testing.T) {
	mustURL := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", s, err)
		}
		return u
	}
	cases := []struct {
		name    string
		from    string
		to      string
		wantErr bool
	}{
		{"同源放行", "https://api.example.com/v1", "https://api.example.com/v2", false},
		{"主机大小写放行", "https://API.example.com/v1", "https://api.example.com/v1", false},
		{"协议降级拒绝", "https://api.example.com/v1", "http://api.example.com/v1", true},
		{"协议升级拒绝", "http://api.example.com/v1", "https://api.example.com/v1", true},
		{"换端口拒绝", "https://api.example.com/v1", "https://api.example.com:8443/v1", true},
		{"跨主机拒绝", "https://api.example.com/v1", "https://evil.example.net/v1", true},
		{"子域拒绝", "https://api.example.com/v1", "https://evil.api.example.com/v1", true},
		{"后缀伪装拒绝", "https://api.example.com/v1", "https://api.example.com.evil.net/v1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			via := []*http.Request{{URL: mustURL(tc.from)}}
			req := &http.Request{URL: mustURL(tc.to)}
			err := sameOriginRedirect(req, via)
			if (err != nil) != tc.wantErr {
				t.Fatalf("from=%s to=%s 期望报错=%v，实际 err=%v", tc.from, tc.to, tc.wantErr, err)
			}
		})
	}
}

func TestSameOriginRedirectTooManyHops(t *testing.T) {
	via := make([]*http.Request, 5)
	for i := range via {
		via[i] = &http.Request{URL: &url.URL{Scheme: "https", Host: "api.example.com"}}
	}
	req := &http.Request{URL: &url.URL{Scheme: "https", Host: "api.example.com"}}
	if err := sameOriginRedirect(req, via); err == nil {
		t.Fatal("超过 5 跳应被拒绝")
	}
}

func TestParseJSONPlain(t *testing.T) {
	v, err := ParseJSON(`{"a":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := v.(map[string]any); !ok || m["a"] != float64(1) {
		t.Fatalf("解析结果错误: %#v", v)
	}
}

func TestParseJSONFence(t *testing.T) {
	text := "好的，结果如下：\n```json\n{\"cards\": []}\n```\n以上。"
	v, err := ParseJSON(text)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.(map[string]any); !ok {
		t.Fatalf("代码块解析失败: %#v", v)
	}
}

func TestParseJSONNested(t *testing.T) {
	text := `prefix {"summary":"a","parts":[{"type":"fact","content":"b"}]} suffix`
	v, err := ParseJSON(text)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if m["summary"] != "a" {
		t.Fatalf("嵌套解析错误: %#v", m)
	}
}
func TestReadResponseRejectsOversize(t *testing.T) {
	big := make([]byte, maxResponseBytes+1)
	if _, err := readResponse(bytes.NewReader(big)); err == nil {
		t.Fatal("超大响应应当报错")
	}
	if _, err := readResponse(bytes.NewReader([]byte("{}"))); err != nil {
		t.Fatalf("正常响应不应报错: %v", err)
	}
}
