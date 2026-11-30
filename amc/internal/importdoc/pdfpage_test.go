package importdoc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// buildTestPDF 生成一个最小可解析的多页 PDF（Helvetica 文本）。
func buildTestPDF(pages []string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make(map[int]int)
	writeObj := func(n int, body string) {
		offsets[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	kids := make([]string, 0, len(pages))
	for i := range pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 3+i*2))
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>",
		strings.Join(kids, " "), len(pages)))
	for i, text := range pages {
		pageNum := 3 + i*2
		contentNum := pageNum + 1
		writeObj(pageNum, fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "+
				"/Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>",
			3+len(pages)*2, contentNum))
		stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", text)
		writeObj(contentNum, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream",
			len(stream), stream))
	}
	fontNum := 3 + len(pages)*2
	writeObj(fontNum, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	xref := b.Len()
	total := fontNum + 1
	fmt.Fprintf(&b, "xref\n0 %d\n", total)
	b.WriteString("0000000000 65535 f \n")
	for n := 1; n < total; n++ {
		fmt.Fprintf(&b, "%010d 00000 n \n", offsets[n])
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", total, xref)
	return b.Bytes()
}

func TestExtractPDFSectionsKeepPageLabels(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "two-pages.pdf")
	if err := os.WriteFile(path, buildTestPDF([]string{"First page alpha", "Second page beta"}), 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}

	_, sections, err := ExtractSections(path)
	if err != nil {
		t.Fatalf("ExtractSections: %v", err)
	}
	if len(sections) < 2 {
		t.Fatalf("expected at least 2 sections, got %d", len(sections))
	}
	if sections[0].Label != "[[p.1]]" {
		t.Errorf("page 1 label = %q, want [[p.1]]", sections[0].Label)
	}
	if !strings.Contains(sections[0].Text, "First page") {
		t.Errorf("page 1 text = %q", sections[0].Text)
	}
	if !strings.Contains(sections[1].Label, "p.2") {
		t.Errorf("page 2 label = %q", sections[1].Label)
	}
	if !strings.Contains(sections[1].Text, "Second page") {
		t.Errorf("page 2 text = %q", sections[1].Text)
	}
}
