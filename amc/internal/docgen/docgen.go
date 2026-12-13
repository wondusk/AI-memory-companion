// Package docgen 根据用户需求，把记忆库里的节点写成一份 Markdown 文档。
//
// 与复习卡片不同，这里输出的是成篇的笔记/报告/提纲，适合直接存档或打印。
package docgen

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"amc/internal/privacy"
)

// 支持的文档类型。
const (
	KindSummary = "summary" // 学习总结
	KindReport  = "report"  // 主题报告
	KindOutline = "outline" // 复习提纲
	KindBlog    = "blog"    // 手记/博客
	KindFAQ     = "faq"     // 问答整理
)

// KindLabels 是类型的中文名。
var KindLabels = map[string]string{
	KindSummary: "学习总结",
	KindReport:  "主题报告",
	KindOutline: "复习提纲",
	KindBlog:    "手记",
	KindFAQ:     "问答整理",
}

// Request 是生成请求。
type Request struct {
	Kind        string  `json:"kind"`
	Requirement string  `json:"requirement"`
	Query       string  `json:"query"`
	NodeIDs     []int64 `json:"node_ids"`
	DateFrom    string  `json:"date_from"`
	DateTo      string  `json:"date_to"`
	MaxNodes    int     `json:"max_nodes"`
	MaxTokens   int     `json:"max_tokens"`
	Today       string  `json:"today"`
}

// Node 是参与写作的记忆节点。
type Node struct {
	ID         int64
	Type       string
	Title      string
	Content    string
	Summary    string
	Importance float64
	CreatedAt  string
}

// Result 是生成结果。
type Result struct {
	Title        string  `json:"title"`
	Markdown     string  `json:"markdown"`
	Kind         string  `json:"kind"`
	NodeIDs      []int64 `json:"node_ids"`
	ContextChars int     `json:"context_chars"`
}

// Completer 是 LLM 的最小依赖，便于测试注入。
type Completer interface {
	Complete(system, user string, maxTokens int, thinking map[string]any) (string, error)
}

var systemPrompt = `你是一名中文写作助手。用户会给你他过去记录的记忆片段（已脱敏，带 [#id] 编号），
以及他这次的写作需求。请据此写一份中文 Markdown 文档。

要求：
- 只能使用给定记忆里的信息；记忆里没有的内容要明确写“记忆库中没有相关内容”，不要编造
- 引用具体记忆时用 [#id] 标注，例如“洛必达法则的适用条件见 [#12]”
- 保留 [人物1]、[手机1] 等脱敏占位符原样，不要还原真实姓名
- 用二级/三级标题分节，条理清楚，便于以后自己复习
- 直接输出 Markdown 正文；不要输出解释，也不要用代码块把整篇包起来` + privacy.PlaceholderRule

var kindHints = map[string]string{
	KindSummary: "体裁：学习总结。按主题归并，先给 3-5 句总览，再分节写清关键结论、公式/步骤、易错点。",
	KindReport:  "体裁：主题报告。给出背景、现状/过程、结论与后续可做的事，重要事实标注来源 [#id]。",
	KindOutline: "体裁：复习提纲。用多级列表组织，只保留能出题考自己的要点，每条尽量带一个具体例子或数字。",
	KindBlog:    "体裁：第一人称手记。用自然的叙述口吻回顾这段时间学到/遇到的事，保留具体细节与当时的场景。",
	KindFAQ:     "体裁：问答整理。把记忆里的事实整理成“问题 → 答案”的形式，问题要具体，不要泛泛而谈。",
}

// Generate 组织上下文并调用 LLM 生成文档。
func Generate(db *sql.DB, client Completer, req Request) (Result, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = KindSummary
	}
	if _, ok := KindLabels[kind]; !ok {
		return Result{}, fmt.Errorf("未知的文档类型 %q（可选：summary/report/outline/blog/faq）", req.Kind)
	}
	if strings.TrimSpace(req.Requirement) == "" {
		return Result{}, fmt.Errorf("请先写清楚你要什么文档")
	}
	nodes, err := loadNodes(db, req)
	if err != nil {
		return Result{}, err
	}
	if len(nodes) == 0 {
		return Result{}, fmt.Errorf("没有找到可用的记忆节点：换个关键词、日期范围，或先在采集页记点东西")
	}

	context, ids := buildContext(nodes)
	hint := kindHints[kind]
	today := req.Today
	if today == "" {
		today = "（未提供）"
	}
	user := fmt.Sprintf("写作需求：%s\n\n体裁提示：%s\n\n今天日期：%s\n\n## 记忆片段\n%s",
		strings.TrimSpace(req.Requirement), hint, today, context)

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	markdown, err := client.Complete(systemPrompt, user, maxTokens, nil)
	if err != nil {
		return Result{}, err
	}
	markdown = strings.TrimSpace(markdown)
	if markdown == "" {
		return Result{}, fmt.Errorf("云端返回了空内容")
	}
	return Result{
		Title:        deriveTitle(markdown, req.Requirement, kind),
		Markdown:     markdown,
		Kind:         kind,
		NodeIDs:      ids,
		ContextChars: len([]rune(context)),
	}, nil
}

// loadNodes 按 id / 关键词 / 日期范围挑节点。
func loadNodes(db *sql.DB, req Request) ([]Node, error) {
	limit := req.MaxNodes
	if limit <= 0 {
		limit = 30
	}
	if limit > 80 {
		limit = 80
	}

	where := []string{"status = 'active'", "type != 'day'"}
	var args []any

	if len(req.NodeIDs) > 0 {
		placeholders := make([]string, 0, len(req.NodeIDs))
		for _, id := range req.NodeIDs {
			placeholders = append(placeholders, "?")
			args = append(args, id)
		}
		where = append(where, "id IN ("+strings.Join(placeholders, ",")+")")
	} else {
		if q := strings.TrimSpace(req.Query); q != "" {
			where = append(where, "(title LIKE ? OR content LIKE ? OR summary LIKE ?)")
			like := "%" + q + "%"
			args = append(args, like, like, like)
		}
		if from := strings.TrimSpace(req.DateFrom); from != "" {
			where = append(where, "substr(created_at,1,10) >= ?")
			args = append(args, from)
		}
		if to := strings.TrimSpace(req.DateTo); to != "" {
			where = append(where, "substr(created_at,1,10) <= ?")
			args = append(args, to)
		}
	}

	query := "SELECT id, type, title, COALESCE(content,''), COALESCE(summary,''), importance, created_at " +
		"FROM node WHERE " + strings.Join(where, " AND ") +
		" ORDER BY importance DESC, updated_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Node
	for rows.Next() {
		var n Node
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Content, &n.Summary, &n.Importance, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// buildContext 把节点拼成带编号的文本，并控制总长度。
func buildContext(nodes []Node) (string, []int64) {
	const budget = 24000 // 字符预算，避免把一次写作变成天价调用
	var b strings.Builder
	var ids []int64
	for _, n := range nodes {
		body := n.Content
		if strings.TrimSpace(body) == "" {
			body = n.Summary
		}
		body = strings.TrimSpace(body)
		if r := []rune(body); len(r) > 900 {
			body = string(r[:900]) + "…"
		}
		block := fmt.Sprintf("[#%d][%s|重要度 %.1f] %s\n%s\n\n", n.ID, n.Type, n.Importance, n.Title, body)
		if b.Len()+len([]rune(block)) > budget {
			break
		}
		b.WriteString(block)
		ids = append(ids, n.ID)
	}
	return strings.TrimSpace(b.String()), ids
}

var headingRe = regexp.MustCompile(`(?m)^#{1,3}\s+(.+)$`)

// deriveTitle 优先取正文第一个标题，其次用需求前 24 个字。
func deriveTitle(markdown, requirement, kind string) string {
	if m := headingRe.FindStringSubmatch(markdown); len(m) == 2 {
		t := strings.TrimSpace(m[1])
		if t != "" {
			return t
		}
	}
	req := strings.TrimSpace(requirement)
	if req != "" {
		r := []rune(req)
		if len(r) > 24 {
			r = r[:24]
		}
		return string(r)
	}
	return KindLabels[kind]
}
