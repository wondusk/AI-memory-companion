package main

// 本文件把「直接读取并分析微信聊天记录」接入 AMC：底层由 internal/wechatdb 完成
// 读微信进程内存取密钥 → 解密本地库 → 查询。这是全应用风险最高的功能，因此：
//   - 所有入口都返回 RiskNotice，界面必须原样展示并二次确认；
//   - 读出的原始文本绝不直接入库；写入记忆一律走 chatsift 本地筛选 + 脱敏，
//     与「读取聊天窗口」共享同一套指纹去重；
//   - 解密副本只存在于临时目录，一批操作结束即删除；密钥从不落盘。

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"amc/internal/chatsift"
	"amc/internal/privacy"
	"amc/internal/wechatdb"
)

// WeChatRiskNotice 是高风险的统一文案，前端三处以同一份内容标注，避免口径漂移。
// 注意措辞准确性：解密与读取链路确实全程不联网，但「AI 摘要」会把所选会话
// 文本发送到用户配置的模型服务商——这是唯一的对外传输路径，必须明示，否则
// 用户会误以为整个功能离线从而放心外发隐私。
const WeChatRiskNotice = "高风险：本功能会读取正在运行的微信进程内存以提取数据库密钥，并解密本机聊天库副本。" +
	"它能读到你的全部历史消息，仅限备份与分析你本人账号的数据，请勿用于获取他人聊天记录。" +
	"解密与读取全程不联网；若使用 AI 摘要，所选会话文本会发送到你配置的模型服务商。"

// WeChatRiskNoticeShort 是列表/按钮旁的短标注。
const WeChatRiskNoticeShort = "高风险：读取微信进程内存并解密本地聊天库"

// WeChatStatus 描述当前微信直连读取的可达性。
type WeChatStatus struct {
	Available  bool     `json:"available"`  // 是否已建立连接
	DBDir      string   `json:"db_dir"`     // 探测/指定的数据目录
	Found      bool     `json:"found"`      // 是否找到数据目录
	Sessions   int      `json:"sessions"`   // 会话数
	Messages   int      `json:"messages"`   // 累计读到的消息数（本次会话）
	Detail     string   `json:"detail"`     // 诊断信息
	Risk       string   `json:"risk"`       // 高风险文案
	RiskShort  string   `json:"risk_short"` // 短风险标注
	LastOpenAt string   `json:"last_open_at"`
	Log        []string `json:"log"` // 打开阶段阶段性日志
}

// WeChatSession 是给前端的一条会话。
type WeChatSession struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	LastMsg  string `json:"last_message"`
	LastTime string `json:"last_time"`
	Unread   int    `json:"unread"`
	IsGroup  bool   `json:"is_group"` // 群聊（username 以 @chatroom 结尾）
}

// WeChatMessage 是给前端的一条消息。
type WeChatMessage struct {
	Seq     int64  `json:"seq"`
	Time    string `json:"time"`
	Sender  string `json:"sender"`
	IsSelf  bool   `json:"is_self"`
	Type    int    `json:"type"`
	Content string `json:"content"`
}

// WeChatAnalyzeResult 是一次「读并分析」的结果。
type WeChatAnalyzeResult struct {
	Session    string          `json:"session"`
	Total      int             `json:"total"`      // 读到的消息总数
	Candidates []ChatCandidate `json:"candidates"` // 本地筛选后的高价值候选
	Summary    string          `json:"summary"`    // AI 摘要（未配置模型时为空）
	Warning    string          `json:"warning"`    // 友好提示（如未配置模型、部分媒体被略过）
	Risk       string          `json:"risk"`
	RiskShort  string          `json:"risk_short"`
}

var (
	wechatMu     sync.Mutex
	wechatReader *wechatdb.Reader
	wechatDir    string
	wechatMesCnt int
	wechatOpened time.Time
	wechatLog    []string
)

// WeChatDetect 探测微信数据目录（不读内存、不解密，安全）。
func (a *App) WeChatDetect(override string) WeChatStatus {
	paths := wechatdb.DetectDBDir(override)
	st := WeChatStatus{
		Found: paths.Found, DBDir: paths.DBDir, Detail: paths.Detail,
		Risk: WeChatRiskNotice, RiskShort: WeChatRiskNoticeShort,
	}
	wechatMu.Lock()
	st.Available = wechatReader != nil
	st.Messages = wechatMesCnt
	if !wechatOpened.IsZero() {
		st.LastOpenAt = wechatOpened.Format("2006-01-02 15:04:05")
	}
	wechatMu.Unlock()
	return st
}

// WeChatOpen 关闭旧连接并重新提取密钥、解密、打开。高风险：调用前界面必须二次确认。
func (a *App) WeChatOpen(dbDir string) (WeChatStatus, error) {
	wechatMu.Lock()
	defer wechatMu.Unlock()

	if wechatReader != nil {
		wechatReader.Close()
		wechatReader = nil
	}
	wechatLog = nil
	emit := func(s string) { wechatLog = append(wechatLog, s) }

	reader, err := wechatdb.Open(dbDir, emit)
	if err != nil {
		return WeChatStatus{
			Available: false, Found: false, DBDir: dbDir, Detail: err.Error(),
			Risk: WeChatRiskNotice, RiskShort: WeChatRiskNoticeShort, Log: wechatLog,
		}, err
	}
	wechatReader = reader
	wechatMesCnt = 0
	wechatOpened = time.Now()

	sess, _ := reader.Sessions("", 0)
	// 传入的 dbDir 可能为空（自动探测），改用实际目录，断开后界面仍能显示。
	paths := wechatdb.DetectDBDir(dbDir)
	wechatDir = paths.DBDir
	return WeChatStatus{
		Available: true, Found: true, DBDir: paths.DBDir, Sessions: len(sess),
		Detail: "已连接微信本地库（内存副本已建立，将在关闭时删除）",
		Risk:   WeChatRiskNotice, RiskShort: WeChatRiskNoticeShort,
		LastOpenAt: wechatOpened.Format("2006-01-02 15:04:05"), Log: wechatLog,
	}, nil
}

// WeChatClose 断开并删除解密副本。
func (a *App) WeChatClose() WeChatStatus {
	wechatMu.Lock()
	defer wechatMu.Unlock()
	if wechatReader != nil {
		wechatReader.Close()
		wechatReader = nil
	}
	wechatMesCnt = 0
	return WeChatStatus{
		Available: false, DBDir: wechatDir, Found: wechatDir != "",
		Detail: "已断开；解密副本已删除",
		Risk:   WeChatRiskNotice, RiskShort: WeChatRiskNoticeShort,
	}
}

// WeChatSessions 列出会话（需先 WeChatOpen）。
func (a *App) WeChatSessions(keyword string, limit int) ([]WeChatSession, error) {
	wechatMu.Lock()
	reader := wechatReader
	wechatMu.Unlock()
	if reader == nil {
		return nil, fmt.Errorf("尚未连接微信本地库，请先在「高风险：微信直连」里连接")
	}
	rows, err := reader.Sessions(keyword, limit)
	if err != nil {
		return nil, err
	}
	out := make([]WeChatSession, 0, len(rows))
	for _, s := range rows {
		name := s.Nickname
		if name == "" {
			name = s.Username
		}
		out = append(out, WeChatSession{
			Username: s.Username, Name: name,
			LastMsg: s.LastMsg, LastTime: s.LastTime, Unread: s.Unread,
			IsGroup: strings.HasSuffix(s.Username, "@chatroom"),
		})
	}
	return out, nil
}

// WeChatMessages 读取某会话最近消息（按时间升序，仅文本/可读内容）。
func (a *App) WeChatMessages(talker string, limit int) ([]WeChatMessage, error) {
	wechatMu.Lock()
	reader := wechatReader
	wechatMu.Unlock()
	if reader == nil {
		return nil, fmt.Errorf("尚未连接微信本地库")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	msgs, err := reader.Messages(talker, "", limit, 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]WeChatMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Type == 10000 {
			continue // 系统提示不入分析
		}
		out = append(out, WeChatMessage{
			Seq: m.Seq, Time: m.Time, Sender: m.Sender,
			IsSelf: m.IsSelf, Type: m.Type, Content: m.Content,
		})
	}
	wechatMu.Lock()
	wechatMesCnt += len(out)
	wechatMu.Unlock()
	return out, nil
}

// WeChatAnalyze 读取某会话最近消息，做本地重要度筛选；若已配置模型，再生成一段结构化摘要。
// 返回的候选可直接交给 ChatWriteCandidates 写入记忆（脱敏 + 指纹去重）。
func (a *App) WeChatAnalyze(talker string, limit int, minScore float64, useAI bool) (WeChatAnalyzeResult, error) {
	wechatMu.Lock()
	reader := wechatReader
	name := ""
	if reader != nil {
		name = reader.ContactName(talker)
	}
	wechatMu.Unlock()
	if reader == nil {
		return WeChatAnalyzeResult{}, fmt.Errorf("尚未连接微信本地库")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if minScore <= 0 {
		minScore = 0.3
	}
	msgs, err := reader.Messages(talker, "", limit, 0, 0)
	if err != nil {
		return WeChatAnalyzeResult{}, err
	}

	res := WeChatAnalyzeResult{
		Session: name, Total: len(msgs),
		Risk: WeChatRiskNotice, RiskShort: WeChatRiskNoticeShort,
	}

	// 本地筛选：复用「读取聊天窗口」同一套 chatsift，保证打分一致。
	var lines []string
	for _, m := range msgs {
		if m.Type == 10000 || strings.TrimSpace(m.Content) == "" {
			continue
		}
		lines = append(lines, m.Content)
	}
	for _, c := range chatsift.CandidatesFromCaptures(lines, minScore, chatsift.DefaultRules()) {
		res.Candidates = append(res.Candidates, ChatCandidate{
			Text: c.Text, Importance: c.Importance, Fingerprint: c.Fingerprint, Source: name,
		})
	}

	if !useAI {
		return res, nil
	}
	client := a.llmClient()
	if client == nil {
		res.Warning = "未配置 API key：已完成本地筛选；配置模型后可生成会话摘要"
		return res, nil
	}
	// 会话名与发言人昵称都是真实身份，而 Mask 只认占位符表里的姓名和
	// 手机号/证件号这类形状——过去的实现只脱敏正文，昵称原样发给了模型。
	senders := make([]string, 0, len(msgs))
	for _, m := range msgs {
		senders = append(senders, m.Sender)
	}
	labels, maskNames := speakerLabels(senders)
	title, titleNames := chatTitleLabel(name)
	transcript := a.redactForCloudWith(buildTranscript(msgs, title, labels, 6000),
		append(maskNames, titleNames...))
	if transcript == "" {
		res.Warning = "该会话没有可摘要的文本消息"
		return res, nil
	}
	system := "你是记忆整理助手。阅读一段微信聊天记录，输出简洁中文摘要：" +
		"1) 讨论主题；2) 明确的决定/结论；3) 待办事项（含时间与负责人，如提到）；4) 风险或需跟进点。" +
		"只依据原文，不要编造；不确定的不要写。用短段落或要点，总长不超过 300 字。" +
		privacy.PlaceholderRule
	answer, err := client.WithTask("wechat").Complete(system, transcript, 800, nil)
	if err != nil {
		res.Warning = "本地筛选已完成，但生成摘要失败：" + err.Error()
		return res, nil
	}
	res.Summary = strings.TrimSpace(answer)
	return res, nil
}

// buildTranscript 把消息拼成带发言人的转录，按字符预算截断（保留最近部分）。
//
// labels 是「昵称 → 转录里写的标签」：多字昵称仍写原名（随后由 Mask 脱敏成 [人物N]），
// 单字昵称写「发言人N」（不参与整篇替换，见 speakerLabels）。
func buildTranscript(msgs []wechatdb.Message, title string, labels map[string]string, budget int) string {
	var b strings.Builder
	if title != "" {
		b.WriteString("会话：" + title + "\n\n")
	}
	start := 0
	// 先算总长，超出预算则从尾部回溯。
	parts := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if m.Type == 10000 || strings.TrimSpace(m.Content) == "" {
			continue
		}
		who := strings.TrimSpace(m.Sender)
		if who == "" {
			who = "对方"
		} else if label, ok := labels[who]; ok {
			who = label
		}
		parts = append(parts, "["+m.Time+"] "+who+"："+m.Content)
	}
	total := 0
	for i := len(parts) - 1; i >= 0; i-- {
		total += len([]rune(parts[i])) + 1
		if total > budget {
			start = i + 1
			break
		}
	}
	for _, p := range parts[start:] {
		b.WriteString(p + "\n")
	}
	return strings.TrimSpace(b.String())
}
