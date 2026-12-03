package backup

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestUploadWebDAV 用 httptest 模拟 WebDAV：验证逐级 MKCOL + PUT 上传成功。
func TestUploadWebDAV(t *testing.T) {
	var mu sync.Mutex
	var created []string
	var putBodyLen int
	var putAuthOK bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		user, pass, ok := r.BasicAuth()
		if !ok || user != "u" || pass != "p" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case "MKCOL":
			created = append(created, r.URL.Path)
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			putAuthOK = true
			n, _ := io.Copy(io.Discard, r.Body)
			putBodyLen = int(n)
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	local := filepath.Join(dir, "amc-backup-test.zip")
	payload := []byte("hello-webdav-payload")
	if err := os.WriteFile(local, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := UploadWebDAV(context.Background(), WebDAVConfig{
		BaseURL:  srv.URL + "/dav/amc",
		Username: "u",
		Password: "p",
	}, local)
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if !putAuthOK {
		t.Fatal("PUT 未携带正确 Basic Auth")
	}
	if putBodyLen != len(payload) {
		t.Fatalf("上传字节数不符：%d != %d", putBodyLen, len(payload))
	}
	if res.Remote != "amc-backup-test.zip" {
		t.Fatalf("远端文件名错误：%s", res.Remote)
	}
	// 应逐级创建 /dav 与 /dav/amc 两个目录
	joined := strings.Join(created, ",")
	if !strings.Contains(joined, "/dav") || !strings.Contains(joined, "/dav/amc") {
		t.Fatalf("未逐级创建目录：%v", created)
	}
}

func TestUploadWebDAVRejectsBadScheme(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "x.zip")
	_ = os.WriteFile(local, []byte("x"), 0o644)
	_, err := UploadWebDAV(context.Background(), WebDAVConfig{BaseURL: "ftp://x/y", Username: "u"}, local)
	if err == nil {
		t.Fatal("非 http(s) 地址应被拒绝")
	}
}
