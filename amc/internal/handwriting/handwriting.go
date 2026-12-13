// Package handwriting 把 Markdown 笔记渲染成「手写笔记」风格的 HTML：
// A4 纸张、横线/方格背景、手写体字体栈，浏览器打印成 PDF 即可当作手写笔记。
//
// 之所以输出 HTML 而不是图片：完全离线、不需要额外服务，用户可以自己选字体、
// 也能交给 GitHub 上的在线项目（如 saurabhdaware/text-to-handwriting）继续美化。
package handwriting

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

// Options 是渲染参数。
type Options struct {
	Title    string `json:"title"`
	Markdown string `json:"markdown"`
	Paper    string `json:"paper"` // lined | grid | plain
	Font     string `json:"font"`  // 自定义字体名，留空用默认手写体栈
	Date     string `json:"date"`
	Note     string `json:"note"`
}

// DefaultFontStack 是一组常见的中文手写/楷体字体。
const DefaultFontStack = `"LXGW WenKai", "霞鹜文楷", "KaiTi", "楷体", "STKaiti", "Kaiti SC", "Segoe Print", "Segoe Script", cursive`

var (
	boldRe   = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	italicRe = regexp.MustCompile(`(^|[^*])\*([^*]+)\*`)
	codeRe   = regexp.MustCompile("`([^`]+)`")
)

// RenderHTML 生成完整的、可直接打印的 HTML。
func RenderHTML(o Options) string {
	title := strings.TrimSpace(o.Title)
	if title == "" {
		title = deriveTitle(o.Markdown)
	}
	if title == "" {
		title = "手写笔记"
	}
	paper := normalizePaper(o.Paper)
	font := DefaultFontStack
	if f := strings.TrimSpace(o.Font); f != "" {
		// N-34：字体名白名单清洗，去掉会突破 <style>/注入 CSS·HTML 的字符（< > " { } ; : / \ 等）。
		clean := strings.Map(func(r rune) rune {
			if strings.ContainsRune("\"<>{};:/\\\n\r", r) {
				return -1
			}
			return r
		}, f)
		if strings.TrimSpace(clean) != "" {
			font = fmt.Sprintf("%q, %s", clean, DefaultFontStack)
		}
	}
	note := strings.TrimSpace(o.Note)
	if note == "" {
		note = "提示：在浏览器里「打印 → 另存为 PDF」即可得到手写风格的笔记；想更像手写可以换成霞鹜文楷等手写体。"
	}

	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	fmt.Fprintf(&b, "<title>%s</title>\n", html.EscapeString(title))
	b.WriteString("<style>\n")
	fmt.Fprintf(&b, ":root{--ink:#2b2b2b;--accent:#8a5a44;--paper:#fdfbf5;--line:#e6dfd0;}\n")
	b.WriteString(`*{box-sizing:border-box}
@page{size:A4;margin:16mm 14mm}
body{margin:0;background:#efeee9;color:var(--ink);font-family:` + font + `;font-size:19px;line-height:34px}
.page{position:relative;max-width:180mm;margin:10mm auto;padding:14mm 13mm;background:var(--paper);
  box-shadow:0 2px 18px rgba(0,0,0,.12);border-radius:2px}
.head{display:flex;justify-content:space-between;align-items:baseline;border-bottom:2px solid var(--accent);
  padding-bottom:6px;margin-bottom:18px}
.head h1{font-size:26px;margin:0;letter-spacing:1px}
.head .date{font-size:14px;color:var(--accent)}
.body{position:relative}
p{margin:0 0 12px}
h2{font-size:21px;margin:22px 0 8px;color:var(--accent)}
h3{font-size:20px;margin:18px 0 6px}
ul,ol{margin:0 0 12px 1.2em;padding:0}
li{margin:2px 0}
code{font-family:Consolas,monospace;font-size:16px;background:rgba(0,0,0,.05);padding:0 4px;border-radius:3px}
blockquote{margin:10px 0;padding:6px 12px;border-left:3px solid var(--accent);color:#555;background:rgba(138,90,68,.06)}
.foot{margin-top:22px;padding-top:8px;border-top:1px dashed var(--line);font-size:13px;color:#8a8577}
`)
	switch paper {
	case "grid":
		b.WriteString(`.page{background-image:linear-gradient(var(--line) 1px,transparent 1px),linear-gradient(90deg,var(--line) 1px,transparent 1px);
  background-size:34px 34px,34px 34px;background-position:0 -1px,-1px 0}
`)
	case "plain":
		b.WriteString(".body{background:none}\n")
	default: // lined
		b.WriteString(`.body{background-image:repeating-linear-gradient(var(--paper) 0 33px,var(--line) 33px 34px)}
`)
	}
	b.WriteString("@media print{body{background:#fff}.page{box-shadow:none;margin:0;max-width:none;padding:0}}\n")
	b.WriteString("</style>\n</head>\n<body>\n<div class=\"page\">\n")
	b.WriteString("<div class=\"head\"><h1>" + html.EscapeString(title) + "</h1>")
	if d := strings.TrimSpace(o.Date); d != "" {
		b.WriteString("<span class=\"date\">" + html.EscapeString(d) + "</span>")
	}
	b.WriteString("</div>\n<div class=\"body\">\n")
	b.WriteString(renderMarkdown(o.Markdown))
	b.WriteString("\n</div>\n")
	b.WriteString("<div class=\"foot\">" + html.EscapeString(note) + "</div>\n")
	b.WriteString("</div>\n</body>\n</html>\n")
	return b.String()
}

// renderMarkdown 做最小的 Markdown 转换：标题、列表、引用、粗体、行内代码。
// 不追求完整语法，只保证正文能按手写笔记的段落排下来。
func renderMarkdown(md string) string {
	var b strings.Builder
	inList, inOrdered := false, false
	closeList := func() {
		if inList {
			if inOrdered {
				b.WriteString("</ol>\n")
			} else {
				b.WriteString("</ul>\n")
			}
			inList, inOrdered = false, false
		}
	}
	for _, raw := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t")
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			closeList()
		case strings.HasPrefix(trimmed, "### "):
			closeList()
			b.WriteString("<h3>" + inline(trimmed[4:]) + "</h3>\n")
		case strings.HasPrefix(trimmed, "## "):
			closeList()
			b.WriteString("<h2>" + inline(trimmed[3:]) + "</h2>\n")
		case strings.HasPrefix(trimmed, "# "):
			closeList()
			b.WriteString("<h2>" + inline(trimmed[2:]) + "</h2>\n")
		case strings.HasPrefix(trimmed, "> "):
			closeList()
			b.WriteString("<blockquote>" + inline(trimmed[2:]) + "</blockquote>\n")
		case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
			if !inList || inOrdered {
				closeList()
				b.WriteString("<ul>\n")
				inList = true
			}
			b.WriteString("<li>" + inline(trimmed[2:]) + "</li>\n")
		case orderedRe.MatchString(trimmed):
			if !inList || !inOrdered {
				closeList()
				b.WriteString("<ol>\n")
				inList, inOrdered = true, true
			}
			b.WriteString("<li>" + inline(orderedRe.ReplaceAllString(trimmed, "")) + "</li>\n")
		default:
			closeList()
			b.WriteString("<p>" + inline(trimmed) + "</p>\n")
		}
	}
	closeList()
	return b.String()
}

var orderedRe = regexp.MustCompile(`^\d+[.)]\s+`)

// inline 处理行内格式并转义 HTML。
func inline(s string) string {
	s = html.EscapeString(s)
	s = codeRe.ReplaceAllString(s, "<code>$1</code>")
	s = boldRe.ReplaceAllString(s, "<strong>$1</strong>")
	s = italicRe.ReplaceAllString(s, "$1<em>$2</em>")
	return s
}

func normalizePaper(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "grid", "方格":
		return "grid"
	case "plain", "空白":
		return "plain"
	default:
		return "lined"
	}
}

// deriveTitle 从 Markdown 的第一个标题里取标题。
func deriveTitle(md string) string {
	for _, raw := range strings.Split(md, "\n") {
		if t := strings.TrimSpace(raw); strings.HasPrefix(t, "#") {
			return strings.TrimSpace(strings.TrimLeft(t, "#"))
		}
	}
	return ""
}
