// Package chatimport 解析微信 / QQ 导出的聊天记录文件（txt / mht / html），
// 提取消息文本，供重要性筛选后写入记忆库。只读取用户主动导出的明文文件，不解析加密本地库。
package chatimport

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"amc/internal/chatsift"
)

// Message 是一条从文件解析出的聊天消息。
type Message struct {
	Text string
}

// Result 是一次解析的结果。
type Result struct {
	Title    string    // 文件标题（去扩展名）
	Messages []Message // 全部消息
	Parsed   int       // 解析出的消息数
}

// ParseFile 读取文件并按扩展名解析。
func ParseFile(path string) (Result, error) {
	ext := strings.ToLower(filepath.Ext(path))
	raw, err := os.ReadFile(path)
	if err != nil {
		return Result{}, err
	}
	text := string(raw)
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))

	var msgs []Message
	switch ext {
	case ".mht", ".mhtml":
		msgs = parseMHT(text)
	case ".html", ".htm":
		msgs = parseHTML(text)
	case ".txt":
		msgs = parseTXT(text)
	default:
		return Result{}, fmt.Errorf("不支持的聊天记录类型：%s（支持 txt / html / mht）", ext)
	}
	return Result{Title: title, Messages: msgs, Parsed: len(msgs)}, nil
}

// 时间戳行：如「2026-12-03 14:32」「2026/12/3 14:32」「2026年12月3日 14:32」。
var timeLineRe = regexp.MustCompile(`^\s*(?:\d{4}[-/年]\d{1,2}[-/月]\d{1,2}日?\s+)?\d{1,2}:\d{2}(?::\d{2})?\s*$`)

// 发送者行：如「张三 2026-12-03 14:32」「张三(123456) 14:32」。QQ 导出常见「昵称 时间」。
var senderTimeRe = regexp.MustCompile(`^\s*(.{1,40}?)\s+(\d{4}[-/年].{0,20}\d{1,2}:\d{2}(?::\d{2})?)\s*$`)

// QQ 消息头：`2026-12-03 14:32:05 张三(123456)`
var qqHeaderRe = regexp.MustCompile(`^\s*(\d{4}[-/]\d{1,2}[-/]\d{1,2}\s+\d{1,2}:\d{2}(?::\d{2})?)\s+(.+?)\s*$`)

// parseTXT 处理纯文本导出（微信「复制为文本」/ QQ 消息管理器导出 txt）。
func parseTXT(text string) []Message {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var msgs []Message
	var buf []string
	flush := func() {
		body := strings.TrimSpace(strings.Join(buf, "\n"))
		if body != "" {
			msgs = append(msgs, Message{Text: body})
		}
		buf = buf[:0]
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			// 空行作为消息分隔
			flush()
		case timeLineRe.MatchString(trimmed):
			// 纯时间行：结束上一条
			flush()
		case qqHeaderRe.MatchString(trimmed) || senderTimeRe.MatchString(trimmed):
			// 「时间 发送者」或「发送者 时间」头部：结束上一条
			flush()
		default:
			buf = append(buf, trimmed)
		}
	}
	flush()
	// 头部信息被丢弃时，很多行会成为独立短消息；交给 chatsift 过滤闲聊。
	return msgs
}

// parseHTML 解析 HTML 导出（微信「导出为 HTML」/ QQ 网页导出）。
func parseHTML(text string) []Message {
	body := stripHTML(text)
	return parseTXT(body)
}

// parseMHT 解析 MHTML（多部分邮件格式）：取其中 HTML 部分再走 parseHTML。
func parseMHT(text string) []Message {
	// MHTML 各部件以 boundary 分隔；找到 text/html 部件。
	if idx := strings.Index(strings.ToLower(text), "content-type: text/html"); idx >= 0 {
		part := text[idx:]
		// 到下一个 boundary 为止
		if b := strings.Index(part, "\n--"); b > 0 {
			part = part[:b]
		}
		// 去掉头部，剩正文
		if h := strings.Index(part, "\r\n\r\n"); h >= 0 {
			part = part[h+4:]
		} else if h := strings.Index(part, "\n\n"); h >= 0 {
			part = part[h+2:]
		}
		return parseHTML(decodeQuotedPrintable(part))
	}
	// 回退：整体按 HTML 处理
	return parseHTML(text)
}

// HTML 清洗正则：包级只编译一次。导入 HTML/MHT 聊天记录时 stripHTML 会被批量调用，
// 原先每次都要重新编译二十余个正则，是明显的重复开销。
var (
	stripScriptRe = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	stripStyleRe  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	// 块级标签（开/闭）统一转成换行，便于按行切分消息。
	stripBlockRe  = regexp.MustCompile(`(?i)</?(?:br|p|div|tr|li|h1|h2|h3|h4|table|blockquote)\b[^>]*>`)
	stripAnyTagRe = regexp.MustCompile(`(?is)<[^>]+>`)
	stripSpaceRe  = regexp.MustCompile("[ \t\u00a0]+")
)

// stripHTML 去掉标签、脚本、样式，返回纯文本，块级标签转成换行以便按行切分。
func stripHTML(s string) string {
	// 移除 script / style
	s = stripScriptRe.ReplaceAllString(s, "")
	s = stripStyleRe.ReplaceAllString(s, "")
	// 块级元素换行（开/闭标签一次替换）
	s = stripBlockRe.ReplaceAllString(s, "\n")
	// 其余标签移除
	s = stripAnyTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	// 折叠多余空白（含 NBSP 全角空格）
	s = stripSpaceRe.ReplaceAllString(s, " ")
	return s
}

// decodeQuotedPrintable 处理 MHTML 里的 quoted-printable 软换行（= 结尾）。
func decodeQuotedPrintable(s string) string {
	s = strings.ReplaceAll(s, "=\r\n", "")
	s = strings.ReplaceAll(s, "=\n", "")
	return s
}

// Filter 用 chatsift 对解析出的消息打分，返回 >= min 的候选（供预览/写入）。
func Filter(msgs []Message, min float64) []chatsift.Scored {
	captures := make([]string, 0, len(msgs))
	for _, m := range msgs {
		captures = append(captures, m.Text)
	}
	return chatsift.CandidatesFromCaptures(captures, min, chatsift.DefaultRules())
}
