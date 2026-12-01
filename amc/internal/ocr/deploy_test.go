package ocr

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

func TestDownloadCandidatesPrefersProxy(t *testing.T) {
	cands := downloadCandidates(RapidOCRURL, true)
	if len(cands) != len(ProxyPrefixes)+1 {
		t.Fatalf("candidates = %d, want %d", len(cands), len(ProxyPrefixes)+1)
	}
	if cands[0] != ProxyPrefixes[0]+RapidOCRURL {
		t.Errorf("first candidate = %s", cands[0])
	}
	if cands[len(cands)-1] != RapidOCRURL {
		t.Errorf("last candidate must be official, got %s", cands[len(cands)-1])
	}

	custom := downloadCandidates("https://example.com/x.7z", false)
	if len(custom) != 1 || custom[0] != "https://example.com/x.7z" {
		t.Fatalf("custom URL should not be proxied: %v", custom)
	}
}

func TestVerifySHA256(t *testing.T) {
	path := t.TempDir() + "/blob"
	data := []byte("amc")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := verifySHA256(path, hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("正确摘要不应失败: %v", err)
	}
	if err := verifySHA256(path, "d0f7c54ab1a0f4a68d4f0f1e8a6c7a0f8d9c9e4fb8b1f4b1e6c5e3b2f4a1c2d3"); err == nil {
		t.Fatal("错误摘要应当失败")
	}
}
