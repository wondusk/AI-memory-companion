package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amc/internal/secret"
)

func readEnvForTest(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatalf("read env: %v", err)
	}
	return string(data)
}

func TestSaveAPIKeyKeepsModelAndBase(t *testing.T) {
	dir := t.TempDir()
	os.Setenv("AMC_HOME", dir)
	defer os.Unsetenv("AMC_HOME")
	original := "ANTHROPIC_AUTH_TOKEN=sk-real-key\nDEEPSEEK_MODEL=deepseek-chat\nANTHROPIC_BASE_URL=https://models.sjtu.edu.cn/api/v1\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	app := &App{}
	// 只改 key：模型与网关必须保留
	if _, err := app.SaveAPIKey(SaveKeyRequest{Key: "sk-new-key"}); err != nil {
		t.Fatalf("SaveAPIKey: %v", err)
	}
	got := readEnvForTest(t, dir)
	if !strings.Contains(got, "DEEPSEEK_MODEL=deepseek-chat") {
		t.Errorf("model lost:\n%s", got)
	}
	if !strings.Contains(got, "ANTHROPIC_BASE_URL=https://models.sjtu.edu.cn/api/v1") {
		t.Errorf("base url lost:\n%s", got)
	}
	if strings.Contains(got, "ANTHROPIC_AUTH_TOKEN=") {
		t.Errorf("key should be encrypted, not written in .env:\n%s", got)
	}
	tok, ok, err := secret.Load(filepath.Join(dir, "data", "secret.bin"))
	if err != nil || !ok || tok != "sk-new-key" {
		t.Errorf("encrypted key not saved: tok=%q ok=%v err=%v", tok, ok, err)
	}

	// 空 key + 空 model/base：全部保留
	if _, err := app.SaveAPIKey(SaveKeyRequest{}); err != nil {
		t.Fatalf("SaveAPIKey empty: %v", err)
	}
	got = readEnvForTest(t, dir)
	if !strings.Contains(got, "DEEPSEEK_MODEL=deepseek-chat") ||
		!strings.Contains(got, "ANTHROPIC_BASE_URL=https://models.sjtu.edu.cn/api/v1") {
		t.Errorf("empty request should keep model/base:\n%s", got)
	}
	if tok, ok, err := secret.Load(filepath.Join(dir, "data", "secret.bin")); err != nil || !ok || tok != "sk-new-key" {
		t.Errorf("empty request must not drop encrypted key: tok=%q ok=%v err=%v", tok, ok, err)
	}

	// 换主机但没给 key：必须拒绝（否则旧 key 会被带去新主机）
	if _, err := app.SaveAPIKey(SaveKeyRequest{BaseURL: "https://example.com/api/v1"}); err == nil {
		t.Errorf("换主机未重新输入 key 时应拒绝")
	}

	// 显式改 model/base（同时给 key）：应覆盖
	if _, err := app.SaveAPIKey(SaveKeyRequest{
		Key: "sk-new-key", Model: "deepseek-reasoner", BaseURL: "https://example.com/api/v1",
	}); err != nil {
		t.Fatalf("SaveAPIKey model: %v", err)
	}
	got = readEnvForTest(t, dir)
	if !strings.Contains(got, "DEEPSEEK_MODEL=deepseek-reasoner") ||
		!strings.Contains(got, "ANTHROPIC_BASE_URL=https://example.com/api/v1") {
		t.Errorf("explicit override failed:\n%s", got)
	}
	// 安全：不得再落明文 .env.bak；备份改为 DPAPI 加密文件。
	if _, err := os.Stat(filepath.Join(dir, ".env.bak")); err == nil {
		t.Errorf("不应再产生明文 .env.bak（会把 API key 留在磁盘上）")
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "env.bak.bin")); err != nil {
		t.Errorf("expected encrypted env backup: %v", err)
	}
}
