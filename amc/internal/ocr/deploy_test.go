package ocr

import "testing"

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
