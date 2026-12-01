package embed

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	path, err := downloadTemp(context.Background(), server.URL, good)
	if err != nil {
		t.Fatalf("downloadTemp: %v", err)
	}
	os.Remove(path)
	if _, err := downloadTemp(context.Background(), server.URL, "deadbeef"); err == nil {
		t.Fatalf("校验不一致应失败")
	}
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
