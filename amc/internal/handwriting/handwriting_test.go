package handwriting

import (
	"strings"
	"testing"
)

func TestRenderHTMLContainsTitlePaperAndContent(t *testing.T) {
	html := RenderHTML(Options{
		Title: "线性代数手写笔记",
		Markdown: "# 洛必达法则\n\n适用条件：0/0 型。\n\n- 分子分母分别求导\n- 导数极限存在\n\n1. 先验证未定式\n2. 再求极限",
		Paper: "lined",
		Date:  "2026-12-01",
	})
	for _, want := range []string{"线性代数手写笔记", "<li>分子分母分别求导</li>", "<ol>", "<h2>洛必达法则</h2>", "2026-12-01"} {
		if !strings.Contains(html, want) {
			t.Fatalf("HTML 缺少 %q", want)
		}
	}
	if !strings.Contains(html, "repeating-linear-gradient") {
		t.Fatal("横线纸背景缺失")
	}
}

func TestRenderHTMLEscapesAndFormats(t *testing.T) {
	html := RenderHTML(Options{Title: "x", Markdown: "a <script>alert(1)</script> **重点** `code`"})
	if strings.Contains(html, "<script>alert(1)") {
		t.Fatal("必须转义 HTML")
	}
	if !strings.Contains(html, "&lt;script&gt;") {
		t.Fatal("转义结果不正确")
	}
	if !strings.Contains(html, "<strong>重点</strong>") || !strings.Contains(html, "<code>code</code>") {
		t.Fatal("行内格式未渲染")
	}
}

func TestRenderHTMLPaperVariants(t *testing.T) {
	grid := RenderHTML(Options{Paper: "grid", Markdown: "内容"})
	if !strings.Contains(grid, "background-size:34px 34px") {
		t.Fatal("方格纸样式缺失")
	}
	plain := RenderHTML(Options{Paper: "plain", Markdown: "内容"})
	if strings.Contains(plain, "repeating-linear-gradient") || strings.Contains(plain, "background-size:34px") {
		t.Fatal("空白纸不应带网格")
	}
}

func TestDeriveTitleFromMarkdown(t *testing.T) {
	if got := deriveTitle("## 我的标题\n正文"); got != "我的标题" {
		t.Fatalf("deriveTitle = %q", got)
	}
}
