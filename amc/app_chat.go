package main

import (
	"database/sql"
	"fmt"
	"strings"

	"amc/internal/capture"
	"amc/internal/chatimport"
	"amc/internal/chatsift"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// ChatCandidate 是预览时列出的一条候选消息。
type ChatCandidate struct {
	Text        string  `json:"text"`
	Importance  float64 `json:"importance"`
	Fingerprint string  `json:"fingerprint"`
}

// ChatScanResult 是「读取当前聊天窗口」的预览结果。
type ChatScanResult struct {
	Window     string          `json:"window"`
	Pages      int             `json:"pages"`
	Chars      int             `json:"chars"`
	Candidates []ChatCandidate `json:"candidates"`
	// Hint 是给用户的非阻断提示（如窗口偏窄导致消息被拆行）。
	Hint string `json:"hint"`
}

// ChatWriteResult 是写入结果。
type ChatWriteResult struct {
	Written    int     `json:"written"` // 新增写入
	Skipped    int     `json:"skipped"` // 与库中已存在的消息重复而跳过
	SegmentIDs []int64 `json:"segment_ids"`
}

// chatEngine 复用一个 OCR 引擎：采集在跑就借用运行中的，否则临时创建一个。
func (a *App) chatEngine() (interface {
	RecognizePNG([]byte) (string, error)
}, func(), error) {
	a.mu.Lock()
	running := a.ocrEngine
	a.mu.Unlock()
	if running != nil {
		return running, func() {}, nil
	}
	name, dir, err := resolveScreenEngine("auto")
	if err != nil {
		return nil, nil, err
	}
	created, local, err := newScreenEngine(name, dir, false)
	if err != nil {
		return nil, nil, err
	}
	closer := func() {
		if local != nil {
			local.Close()
		}
	}
	return created, closer, nil
}

// ChatScanPreview 对当前前台聊天窗口做滚动 OCR，返回按重要度筛选后的候选消息（不写库）。
//
// 调用前请先把微信/QQ 会话窗口切到前台；本方法自身不切窗口。
func (a *App) ChatScanPreview(maxPages int, minScore float64) (ChatScanResult, error) {
	if err := a.ensureDB(); err != nil {
		return ChatScanResult{}, err
	}
	if maxPages <= 0 {
		maxPages = 30
	}
	if minScore <= 0 {
		minScore = 0.3
	}
	engine, closeEngine, err := a.chatEngine()
	if err != nil {
		return ChatScanResult{}, err
	}
	defer closeEngine()

	info, err := capture.ForegroundWindowInfo()
	if err != nil {
		return ChatScanResult{}, err
	}
	if info == nil {
		return ChatScanResult{}, fmt.Errorf("没有可读取的前台窗口，请先把微信/QQ 聊天窗口切到前台")
	}
	if strings.Contains(info.Title, "AI 记忆增强伙伴") {
		return ChatScanResult{}, fmt.Errorf("当前前台是本应用；请切到微信/QQ 的聊天窗口后再试")
	}

	scan := &capture.ScrollScan{OCREngine: engine, MinChars: 6}
	scan.Callback = func(page int, _ string, _ bool) {
		a.mu.Lock()
		a.chatScanPage = page
		a.mu.Unlock()
	}
	a.mu.Lock()
	a.chatScanPage = 0
	a.mu.Unlock()
	res, err := scan.ScrollForWindow(*info, capture.ScrollOptions{MaxPages: maxPages, DryRun: true, RestoreBottom: true, ContentLeftRatio: 0.3, LastFrames: 2})
	if err != nil {
		return ChatScanResult{}, err
	}

	cands := chatsift.CandidatesFromCaptures(res.Captures, minScore, chatsift.DefaultRules())
	out := ChatScanResult{Window: info.Title, Pages: res.Pages, Chars: res.Chars}
	for _, c := range cands {
		out.Candidates = append(out.Candidates, ChatCandidate{
			Text: c.Text, Importance: c.Importance, Fingerprint: c.Fingerprint,
		})
	}
	// 窄窗口会把一条气泡拆成多行，导致消息被切成碎片、难以还原。给个提示，但不阻断。
	if contentWidth := info.Width * 7 / 10; contentWidth < 640 {
		out.Hint = "聊天内容区偏窄，长消息可能被换行拆散；建议把微信/QQ 窗口拉宽或最大化后再读取，可提升完整性。"
	}
	return out, nil
}

// ChatWriteCandidates 把用户确认后的消息写入记忆（segment source=chat，走脱敏与去重）。
// 通过 segment.chat_meta 记录的指纹做跨次持久去重：同一条消息反复读取也只入库一次。
func (a *App) ChatWriteCandidates(texts []string) (ChatWriteResult, error) {
	if err := a.ensureDB(); err != nil {
		return ChatWriteResult{}, err
	}
	out := ChatWriteResult{}
	seen := map[string]bool{}
	for _, raw := range texts {
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		fp := chatsift.Fingerprint(text, "", "")
		if seen[fp] {
			out.Skipped++
			continue
		}
		seen[fp] = true

		if exists, err := a.chatFingerprintExists(fp); err == nil && exists {
			out.Skipped++
			continue
		}

		res, err := capture.IngestCapturedText(a.db, text, "chat", capture.IngestOptions{Dedup: true, MinChars: 6})
		if err != nil || res.SegmentID == 0 {
			out.Skipped++
			continue
		}
		_, _ = a.db.Exec("UPDATE segment SET chat_meta = ? WHERE id = ?", fp, res.SegmentID)
		out.SegmentIDs = append(out.SegmentIDs, res.SegmentID)
		out.Written++
	}
	return out, nil
}

// ChatScanState 返回当前预览进度（已扫描页数），供界面轮询显示。
func (a *App) ChatScanState() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.chatScanPage
}

// chatFingerprintExists 判断同一消息指纹是否已入库（持久去重）。
func (a *App) chatFingerprintExists(fp string) (bool, error) {
	if fp == "" {
		return false, nil
	}
	var one int
	err := a.db.QueryRow("SELECT 1 FROM segment WHERE source='chat' AND chat_meta=? LIMIT 1", fp).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// ChatImportPreview 是聊天记录文件导入的预览结果。
type ChatImportPreview struct {
	Title      string          `json:"title"`
	Parsed     int             `json:"parsed"`
	Candidates []ChatCandidate `json:"candidates"`
}

// PickChatFile 打开文件选择器，选取微信/QQ 导出的聊天记录文件（txt/html/mht）。
func (a *App) PickChatFile() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未启动")
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择聊天记录文件",
		Filters: []runtime.FileFilter{
			{DisplayName: "聊天记录 (*.txt;*.html;*.htm;*.mht;*.mhtml)", Pattern: "*.txt;*.html;*.htm;*.mht;*.mhtml"},
		},
	})
	return path, err
}

// ImportChatFile 解析聊天记录文件并返回筛选后的候选（默认只预览，不写库）。
func (a *App) ImportChatFile(path string, minScore float64, write bool) (ChatImportPreview, error) {
	if strings.TrimSpace(path) == "" {
		return ChatImportPreview{}, fmt.Errorf("请选择聊天记录文件")
	}
	if minScore <= 0 {
		minScore = 0.3
	}
	res, err := chatimport.ParseFile(path)
	if err != nil {
		return ChatImportPreview{}, err
	}
	cands := chatimport.Filter(res.Messages, minScore)
	out := ChatImportPreview{Title: res.Title, Parsed: res.Parsed}
	for _, c := range cands {
		out.Candidates = append(out.Candidates, ChatCandidate{Text: c.Text, Importance: c.Importance, Fingerprint: c.Fingerprint})
	}
	if write && len(out.Candidates) > 0 {
		if err := a.ensureDB(); err != nil {
			return out, err
		}
		texts := make([]string, len(out.Candidates))
		for i, c := range out.Candidates {
			texts[i] = c.Text
		}
		_, _ = a.ChatWriteCandidates(texts)
	}
	return out, nil
}
