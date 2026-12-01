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

	// 显式改 model/base：应覆盖
	if _, err := app.SaveAPIKey(SaveKeyRequest{Model: "deepseek-reasoner", BaseURL: "https://example.com/api/v1"}); err != nil {
		t.Fatalf("SaveAPIKey model: %v", err)
	}
	got = readEnvForTest(t, dir)
	if !strings.Contains(got, "DEEPSEEK_MODEL=deepseek-reasoner") ||
		!strings.Contains(got, "ANTHROPIC_BASE_URL=https://example.com/api/v1") {
		t.Errorf("explicit override failed:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".env.bak")); err != nil {
		t.Errorf("expected .env.bak backup: %v", err)
	}
}
