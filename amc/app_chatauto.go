package main

// 聊天日报：每天定时分析指定的微信/QQ 会话（本地筛选 + 可选 AI 摘要），
// 把结果推送成系统通知并存入通知中心；设置页的「立即分析」与定时共用同一逻辑。
//
// 设计约束（与微信/QQ 直连功能同一风险口径）：
//   - 定时任务只调用与手动分析完全相同的读取路径；
//   - 用户在设置里显式开启「聊天日报」即视为授权到点自动连接本地库；连接失败只记警告；
//   - 默认不自动写库（ChatAutoWrite=false），发现的候选由用户在会话页确认后写入；
//     显式开启自动入库时也走同一条脱敏 + 指纹去重管道，并记录来源会话。

import (
	"fmt"
	"strings"
	"time"

	"amc/internal/logging"
	"amc/internal/privacy"
)

// ChatAutoTarget 是一行配置解析后的目标。
type ChatAutoTarget struct {
	Platform string // "wechat" / "qq" / ""（不限平台）
	Name     string
}

// parseChatAutoTarget 解析「微信:名称」「QQ:名称」「名称」三种写法（支持中文冒号）。
func parseChatAutoTarget(line string) (ChatAutoTarget, bool) {
	s := strings.TrimSpace(line)
	if s == "" {
		return ChatAutoTarget{}, false
	}
	lower := strings.ToLower(s)
	for _, p := range []struct {
		prefixes []string
		platform string
	}{
		{[]string{"微信:", "微信：", "wx:", "wechat:"}, "wechat"},
		{[]string{"qq:", "qq："}, "qq"},
	} {
		for _, prefix := range p.prefixes {
			if strings.HasPrefix(lower, prefix) {
				name := strings.TrimSpace(s[len(prefix):])
				if name == "" {
					return ChatAutoTarget{}, false
				}
				return ChatAutoTarget{Platform: p.platform, Name: name}, true
			}
		}
	}
	return ChatAutoTarget{Name: s}, true
}

// matchSessionName 判断配置名与会话显示名是否匹配：完全相等，或会话名包含配置名。
func matchSessionName(target, name string) bool {
	t := strings.ToLower(strings.TrimSpace(target))
	n := strings.ToLower(strings.TrimSpace(name))
	if t == "" || n == "" {
		return false
	}
	return n == t || strings.Contains(n, t)
}

// ChatAutoSessionReport 是单个会话的分析结果。
type ChatAutoSessionReport struct {
	Platform   string   `json:"platform"`
	Session    string   `json:"session"`
	Total      int      `json:"total"`
	Candidates int      `json:"candidates"`
	NewItems   int      `json:"new_items"`
	Written    int      `json:"written"`
	Summary    string   `json:"summary"`
	Top        []string `json:"top"`
	Warning    string   `json:"warning"`
}

// ChatAutoReport 是一次聊天日报的整体结果。
type ChatAutoReport struct {
	RunAt    string                  `json:"run_at"`
	Sessions []ChatAutoSessionReport `json:"sessions"`
	Warnings []string                `json:"warnings"`
}

// RunChatAuto 分析配置的所有会话并推送汇报（定时与手动共用）。
func (a *App) RunChatAuto() (ChatAutoReport, error) {
	a.chatAutoMu.Lock()
	defer a.chatAutoMu.Unlock()
	if err := a.ensureDB(); err != nil {
		return ChatAutoReport{}, err
	}
	s := a.loadSettings()
	report := ChatAutoReport{
		RunAt:    time.Now().Format("2006-01-02 15:04"),
		Sessions: []ChatAutoSessionReport{},
		Warnings: []string{},
	}
	if len(s.ChatAutoTargets) == 0 {
		report.Warnings = append(report.Warnings, "还没有配置要分析的会话")
		return report, nil
	}

	var wxNames, qqNames []string
	for _, line := range s.ChatAutoTargets {
		t, ok := parseChatAutoTarget(line)
		if !ok {
			continue
		}
		switch t.Platform {
		case "wechat":
			wxNames = append(wxNames, t.Name)
		case "qq":
			qqNames = append(qqNames, t.Name)
		default:
			wxNames = append(wxNames, t.Name)
			qqNames = append(qqNames, t.Name)
		}
	}
	if len(wxNames) > 0 {
		report.Sessions = append(report.Sessions, a.chatAutoRunWeChat(s, wxNames)...)
	}
	if len(qqNames) > 0 {
		report.Sessions = append(report.Sessions, a.chatAutoRunQQ(s, qqNames)...)
	}

	body := chatAutoBody(report)
	a.notifyWith("chat_auto", "聊天日报", body, chatAutoLink(report))
	// 日志只记统计量：body 里带聊天原文预览，写进 data/app.log 就等于把
	// 未经 Mask 的聊天内容落到一个默认权限的文本文件里（logging 只做 ScrubPII，
	// 拦不住姓名和整行口令）。诊断价值由「会话数 / 新条目数」已经足够。
	newTotal, written := 0, 0
	for _, s := range report.Sessions {
		newTotal += s.NewItems
		written += s.Written
	}
	logging.Info("聊天日报完成：会话 %d 个，新内容 %d 条，已入库 %d 条",
		len(report.Sessions), newTotal, written)
	return report, nil
}

// chatAutoRunWeChat 按名称匹配微信会话并逐个分析。
func (a *App) chatAutoRunWeChat(s Settings, names []string) []ChatAutoSessionReport {
	wechatMu.Lock()
	reader := wechatReader
	wechatMu.Unlock()
	if reader == nil {
		// 用户已显式开启定时分析，视为授权自动连接；失败不中断其他平台。
		if _, err := a.WeChatOpen(""); err != nil {
			return []ChatAutoSessionReport{{
				Platform: "wechat", Session: strings.Join(names, "、"),
				Warning: "微信本地库未连接且自动连接失败：" + err.Error(),
			}}
		}
		wechatMu.Lock()
		reader = wechatReader
		wechatMu.Unlock()
		if reader == nil {
			return []ChatAutoSessionReport{{
				Platform: "wechat", Session: strings.Join(names, "、"),
				Warning: "微信本地库未能建立连接",
			}}
		}
	}
	sessions, err := reader.Sessions("", 500)
	if err != nil {
		return []ChatAutoSessionReport{{
			Platform: "wechat", Session: strings.Join(names, "、"),
			Warning: "读取微信会话列表失败：" + err.Error(),
		}}
	}
	out := make([]ChatAutoSessionReport, 0, len(names))
	for _, name := range names {
		talker, display := "", ""
		for _, sess := range sessions {
			if matchSessionName(name, sess.Nickname) {
				talker, display = sess.Username, sess.Nickname
				break
			}
		}
		if talker == "" {
			out = append(out, ChatAutoSessionReport{Platform: "wechat", Session: name, Warning: "没有找到匹配的会话"})
			continue
		}
		out = append(out, a.chatAutoAnalyzeOne("wechat", talker, display, s))
	}
	return out
}

// chatAutoRunQQ 按名称/群号匹配 QQ 会话并逐个分析。
func (a *App) chatAutoRunQQ(s Settings, names []string) []ChatAutoSessionReport {
	qqMu.Lock()
	reader := qqReader
	qqMu.Unlock()
	if reader == nil {
		if _, err := a.QQOpen(""); err != nil {
			return []ChatAutoSessionReport{{
				Platform: "qq", Session: strings.Join(names, "、"),
				Warning: "QQ 本地库未连接且自动连接失败：" + err.Error(),
			}}
		}
		qqMu.Lock()
		reader = qqReader
		qqMu.Unlock()
		if reader == nil {
			return []ChatAutoSessionReport{{
				Platform: "qq", Session: strings.Join(names, "、"),
				Warning: "QQ 本地库未能建立连接",
			}}
		}
	}
	sessions, err := reader.Sessions(1000)
	if err != nil {
		return []ChatAutoSessionReport{{
			Platform: "qq", Session: strings.Join(names, "、"),
			Warning: "读取 QQ 会话列表失败：" + err.Error(),
		}}
	}
	out := make([]ChatAutoSessionReport, 0, len(names))
	for _, name := range names {
		talker, display := "", ""
		for _, sess := range sessions {
			if matchSessionName(name, sess.Title) || matchSessionName(name, sess.Talker) {
				talker, display = sess.Talker, sess.Title
				break
			}
		}
		if talker == "" {
			out = append(out, ChatAutoSessionReport{Platform: "qq", Session: name, Warning: "没有找到匹配的会话"})
			continue
		}
		out = append(out, a.chatAutoAnalyzeOne("qq", talker, display, s))
	}
	return out
}

// chatAutoAnalyzeOne 分析单个会话：复用与手动分析相同的路径，统计新内容，按需入库。
func (a *App) chatAutoAnalyzeOne(platform, talker, display string, s Settings) ChatAutoSessionReport {
	if display == "" {
		display = talker
	}
	r := ChatAutoSessionReport{Platform: platform, Session: display, Top: []string{}}
	var cands []ChatCandidate
	var err error
	if platform == "wechat" {
		var res WeChatAnalyzeResult
		res, err = a.WeChatAnalyze(talker, 200, 0.3, s.ChatAutoUseAI)
		if err == nil {
			cands, r.Summary, r.Warning, r.Total = res.Candidates, res.Summary, res.Warning, res.Total
		}
	} else {
		var res QQAnalyzeResult
		res, err = a.QQAnalyze(talker, 200, 0.3, s.ChatAutoUseAI)
		if err == nil {
			cands, r.Summary, r.Warning, r.Total = res.Candidates, res.Summary, res.Warning, res.Total
		}
	}
	if err != nil {
		r.Warning = err.Error()
		return r
	}
	r.Candidates = len(cands)
	newItems := make([]ChatCandidate, 0, len(cands))
	for _, c := range cands {
		if exists, err := a.chatFingerprintExists(c.Fingerprint); err == nil && !exists {
			newItems = append(newItems, c)
		}
	}
	r.NewItems = len(newItems)
	for i, c := range newItems {
		if i >= 3 {
			break
		}
		r.Top = append(r.Top, c.Text)
	}
	if s.ChatAutoWrite && len(newItems) > 0 {
		items := make([]ChatWriteItem, 0, len(newItems))
		for _, c := range newItems {
			origin := c.Source
			if origin == "" {
				origin = display
			}
			items = append(items, ChatWriteItem{Text: c.Text, Origin: origin})
		}
		if out, err := a.ChatWriteItems(items); err == nil {
			r.Written = out.Written
		}
	}
	return r
}

// chatAutoLink 选择通知跳转页：只分析 QQ 时去 QQ 页，其余去微信页。
func chatAutoLink(report ChatAutoReport) string {
	if len(report.Sessions) == 0 {
		return "wechat"
	}
	for _, s := range report.Sessions {
		if s.Platform != "qq" {
			return "wechat"
		}
	}
	return "qq"
}

// chatAutoBody 组装通知正文。
func chatAutoBody(report ChatAutoReport) string {
	newTotal, written := 0, 0
	var parts []string
	for _, s := range report.Sessions {
		newTotal += s.NewItems
		written += s.Written
		if s.NewItems > 0 && len(parts) < 4 {
			label := s.Session
			if s.Platform == "wechat" {
				label = "微信·" + label
			} else if s.Platform == "qq" {
				label = "QQ·" + label
			}
			parts = append(parts, fmt.Sprintf("%s %d 条新内容", label, s.NewItems))
		}
	}
	head := fmt.Sprintf("分析了 %d 个会话", len(report.Sessions))
	switch {
	case newTotal > 0 && written > 0:
		head += fmt.Sprintf("，发现 %d 条新内容（已入库 %d）", newTotal, written)
	case newTotal > 0:
		head += fmt.Sprintf("，发现 %d 条新内容", newTotal)
	default:
		head += "，没有新的高价值内容"
	}
	body := head
	if len(parts) > 0 {
		body += "；" + strings.Join(parts, "；")
	}
	if len(report.Warnings) > 0 {
		body += fmt.Sprintf("（%d 条提示，详见通知中心）", len(report.Warnings))
	}
	// 附带少量原文摘要，让通知中心不用再逐个会话翻找；最多 3 个会话、每条 60 字。
	previewed := 0
	for _, s := range report.Sessions {
		if len(s.Top) == 0 || previewed >= 3 {
			continue
		}
		label := s.Session
		if s.Platform == "wechat" {
			label = "微信·" + label
		} else if s.Platform == "qq" {
			label = "QQ·" + label
		}
		lines := make([]string, 0, 2)
		for i, t := range s.Top {
			if i >= 2 {
				break
			}
			// 预览会进系统通知（可能被旁人看到、也可能被同步到其它设备）：
			// 整行口令/密钥/卡号直接不展示。notifyWith 里的 ScrubPII 只能替换
			// 手机号/证件号，拦不住 "password: xxx" 这种整行。
			kept, dropped := privacy.DropSensitiveLines(t)
			if dropped > 0 {
				continue
			}
			lines = append(lines, truncateRunes(kept, 60))
		}
		if len(lines) > 0 {
			body += "\n" + label + "：" + strings.Join(lines, " / ")
			previewed++
		}
	}
	return body
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
