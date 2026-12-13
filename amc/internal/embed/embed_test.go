package embed

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbedHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			vec := make([]float32, Dim)
			vec[0] = float32(i + 1)
			data[i] = map[string]any{"embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()

	m := NewManager()
	vecs, err := m.embedHTTP(context.Background(), server.URL, []string{"a", "b"})
	if err != nil {
		t.Fatalf("embedHTTP: %v", err)
	}
	if len(vecs) != 2 || len(vecs[0]) != Dim || vecs[1][0] != 2 {
		t.Fatalf("vectors = %d, first=%v", len(vecs), vecs[0][:2])
	}
}

func TestEmbedHTTPRejectsWrongDimension(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": []float32{1, 2, 3}}},
		})
	}))
	defer server.Close()
	if _, err := NewManager().embedHTTP(context.Background(), server.URL, []string{"a"}); err == nil {
		t.Fatalf("维度不符应报错")
	}
}

func TestDownloadVerifiesSHA(t *testing.T) {
	payload := []byte("hello")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()
	sum := sha256.Sum256(payload)
	good := hex.EncodeToString(sum[:])

	path, err := downloadTemp(context.Background(), server.URL, good, maxModelBytes)
	if err != nil {
		t.Fatalf("downloadTemp: %v", err)
	}
	os.Remove(path)
	if _, err := downloadTemp(context.Background(), server.URL, "deadbeef", maxModelBytes); err == nil {
		t.Fatalf("校验不一致应失败")
	}
}

// SHA256 只在整份下载完成后才校验，所以下载过程本身必须有上限——
// 否则被劫持的镜像只要无限流地推数据就能把磁盘写满。
func TestDownloadEnforcesSizeCap(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 4096)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	// 上限小于实际大小：必须拒绝，且不能留下临时文件。
	path, err := downloadTemp(context.Background(), server.URL, "", 1024)
	if err == nil {
		os.Remove(path)
		t.Fatalf("超过上限应失败，却成功了：%s", path)
	}
	if !strings.Contains(err.Error(), "超过上限") {
		t.Fatalf("错误信息应说明超限，实际：%v", err)
	}
	if path != "" {
		t.Fatalf("超限路径不应返回文件：%q", path)
	}

	// 上限足够时正常下载。
	path, err = downloadTemp(context.Background(), server.URL, "", maxModelBytes)
	if err != nil {
		t.Fatalf("正常下载失败：%v", err)
	}
	os.Remove(path)
}

// 超限的临时文件必须被清掉，否则反复重试会把磁盘占满。
func TestDownloadCapLeavesNoTempFile(t *testing.T) {
	payload := bytes.Repeat([]byte("y"), 8192)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	before := countEmbedTemp()
	for i := 0; i < 3; i++ {
		if _, err := downloadTemp(context.Background(), server.URL, "", 512); err == nil {
			t.Fatalf("超限应失败")
		}
	}
	if after := countEmbedTemp(); after > before {
		t.Fatalf("超限后残留临时文件：%d → %d", before, after)
	}
}

func countEmbedTemp() int {
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "amc-embed-") {
			n++
		}
	}
	return n
}

func TestExtractRuntimeWritesBinaries(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "runtime.zip")
	file, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	writer, _ := zw.Create("llama-server.exe")
	_, _ = writer.Write(make([]byte, 8<<10))
	writer, _ = zw.Create("llama-server-impl.dll")
	_, _ = writer.Write(make([]byte, 2<<20))
	writer, _ = zw.Create("ggml.dll")
	_, _ = writer.Write([]byte("dll"))
	writer, _ = zw.Create("README.txt")
	_, _ = writer.Write([]byte("skip"))
	_ = zw.Close()
	_ = file.Close()

	dir := t.TempDir()
	if err := extractRuntime(zipPath, dir); err != nil {
		t.Fatalf("extractRuntime: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ggml.dll")); err != nil {
		t.Fatalf("缺少 DLL: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "README.txt")); err == nil {
		t.Fatalf("非二进制文件不应解压")
	}
}
