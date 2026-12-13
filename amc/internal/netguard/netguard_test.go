package netguard

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// mkReq 构造一个只带 URL 的请求（CheckRedirect 只看 URL）。
func mkReq(t *testing.T, raw string) *http.Request {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Request{URL: u}
}

func TestNoSchemeDowngrade(t *testing.T) {
	policy := NoSchemeDowngrade(2)
	httpsReq := mkReq(t, "https://a.example/x")

	if err := policy(mkReq(t, "https://b.example/x"), []*http.Request{httpsReq}); err != nil {
		t.Fatalf("https → https 换主机应允许（Release 跳对象存储）：%v", err)
	}
	if err := policy(mkReq(t, "http://b.example/x"), []*http.Request{httpsReq}); err == nil {
		t.Fatalf("https → http 降级必须拒绝")
	}
	if err := policy(mkReq(t, "https://a.example/x"), []*http.Request{mkReq(t, "http://a.example/x")}); err != nil {
		t.Fatalf("http → https 升级应允许：%v", err)
	}
	if err := policy(mkReq(t, "https://a.example/x"), []*http.Request{httpsReq, httpsReq}); err == nil {
		t.Fatalf("超过跳数上限必须拒绝")
	}
	if err := policy(httpsReq, nil); err != nil {
		t.Fatalf("首跳不应被拦：%v", err)
	}
}

// TestNoRedirectBlocksExfiltration 用真实 server 验证：服务把请求重定向到别处时，
// 客户端必须失败，而不是把请求体（屏幕截图/记忆正文）发过去。
func TestNoRedirectBlocksExfiltration(t *testing.T) {
	var leaked bool
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = true
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer redir.Close()

	client := &http.Client{CheckRedirect: NoRedirect()}
	req, _ := http.NewRequest("POST", redir.URL, strings.NewReader("屏幕截图内容"))
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("重定向未被拒绝")
	}
	if leaked {
		t.Fatalf("请求体已经发到了另一个服务")
	}
	if !errors.Is(err, ErrRedirectNotAllowed) {
		t.Errorf("拒绝原因不像「不允许重定向」：%v", err)
	}
}

// TestDefaultClientFollowsRedirect 是对照组：不给 CheckRedirect 时，Go 会自动
// 把请求发到 evil —— 说明这条策略不是可有可无的。
func TestDefaultClientFollowsRedirect(t *testing.T) {
	var leaked bool
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = true
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer redir.Close()

	resp, err := (&http.Client{}).Get(redir.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !leaked {
		t.Fatalf("对照组失效：默认客户端没有跟随重定向，测试前提不成立")
	}
}
