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

// TestListAndDownloadWebDAV 验证 PROPFIND 列目录与下载。
func TestListAndDownloadWebDAV(t *testing.T) {
	propfindBody := `<?xml version="1.0"?>
<D:multistatus xmlns:D="DAV:">
 <D:response><D:href>/dav/amc/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop></D:propstat></D:response>
 <D:response><D:href>/dav/amc/amc-backup-20261203-150000.zip</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>1234</D:getcontentlength></D:prop></D:propstat></D:response>
 <D:response><D:href>/dav/amc/amc-backup-20261203-160000.zip</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>999</D:getcontentlength></D:prop></D:propstat></D:response>
 <D:response><D:href>/dav/amc/amc-backup-20261203-170000.amcbackup</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>777</D:getcontentlength></D:prop></D:propstat></D:response>
 <D:response><D:href>/dav/amc/notes.txt</D:href><D:propstat><D:prop><D:resourcetype/></D:prop></D:propstat></D:response>
</D:multistatus>`
	var gotDownload bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "u" || pass != "p" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(propfindBody))
		case http.MethodGet:
			gotDownload = true
			_, _ = w.Write([]byte("zipdata"))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	cfg := WebDAVConfig{BaseURL: srv.URL + "/dav/amc", Username: "u", Password: "p"}
	files, err := ListWebDAV(context.Background(), cfg)
	if err != nil {
		t.Fatalf("列目录失败: %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("应列出 2 个 zip + 1 个加密包，实际 %d：%+v", len(files), files)
	}
	// 倒序：加密包在首位
	if files[0].Name != "amc-backup-20261203-170000.amcbackup" || !files[0].Encrypted {
		t.Fatalf("加密包识别/排序错误：%+v", files)
	}
	dest := filepath.Join(t.TempDir(), "restore.zip")
	n, err := DownloadWebDAV(context.Background(), cfg, files[0].URL, dest)
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if !gotDownload || n != int64(len("zipdata")) {
		t.Fatalf("下载内容异常 n=%d", n)
	}
	if b, _ := os.ReadFile(dest); string(b) != "zipdata" {
		t.Fatalf("落盘内容错误：%q", string(b))
	}
}
