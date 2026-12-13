package main

// 本文件把「直接读取并分析 QQ(NTQQ) 本地聊天记录」接入 AMC：底层由 internal/qqdb 完成
// 读 QQ 进程内存取密钥 → 剥离 1024 头 → 解密 nt_msg.db → 查询。这是高风险功能：
//   - 所有入口返回 RiskNotice，界面必须展示并二次确认；
//   - 原始文本绝不直接入库；写入记忆走 chatsift 本地筛选 + 脱敏 + 指纹去重；
//   - 解密副本只存在于临时目录，一批操作结束即删除；密钥仅内存使用，不落盘。

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"amc/internal/chatsift"
	"amc/internal/privacy"
	"amc/internal/qqdb"
)

// QQRiskNotice 与微信侧同一口径：解密/读取不联网，AI 摘要除外（见 app_wechat.go 说明）。
const QQRiskNotice = "高风险：本功能会读取正在运行的 QQ 进程内存以提取数据库密钥，并解密本机聊天库副本。" +
	"它能读到你的全部 QQ 历史消息，仅限备份与分析你本人账号的数据，请勿用于获取他人聊天记录。" +
	"解密与读取全程不联网；若使用 AI 摘要，所选会话文本会发送到你配置的模型服务商。"

const QQRiskNoticeShort = "高风险：读取 QQ 进程内存并解密本地聊天库"

// QQStatus 描述 QQ 直连可达性。
type QQStatus struct {
	Available  bool     `json:"available"`
	DBDir      string   `json:"db_dir"`
	Account    string   `json:"account"`
	Found      bool     `json:"found"`
	Sessions   int      `json:"sessions"`
	Detail     string   `json:"detail"`
	Risk       string   `json:"risk"`
	RiskShort  string   `json:"risk_short"`
	LastOpenAt string   `json:"last_open_at"`
	Log        []string `json:"log"`
}

type QQSession struct {
	Talker   string `json:"talker"`
	Name     string `json:"name"`
	LastMsg  string `json:"last_message"`
	LastTime string `json:"last_time"`
	IsGroup  bool   `json:"is_group"`
}

type QQMessage struct {
	Seq     int64  `json:"seq"`
	Time    string `json:"time"`
	Sender  string `json:"sender"`
	IsSelf  bool   `json:"is_self"`
	Content string `json:"content"`
}

type QQAnalyzeResult struct {
	Session    string          `json:"session"`
	Total      int             `json:"total"`
	Candidates []ChatCandidate `json:"candidates"`
	Summary    string          `json:"summary"`
	Warning    string          `json:"warning"`
	Risk       string          `json:"risk"`
	RiskShort  string          `json:"risk_short"`
}

var (
	qqMu     sync.Mutex
	qqReader *qqdb.Reader
	qqDir    string
	qqOpened time.Time
	qqLog    []string
)

// QQDetect 探测 QQ 数据目录（不读内存、不解密）。
func (a *App) QQDetect(override string) QQStatus {
	paths := qqdb.DetectDBDir(override)
	st := QQStatus{
		Found: paths.Found, DBDir: paths.DBDir, Account: paths.Account, Detail: paths.Detail,
		Risk: QQRiskNotice, RiskShort: QQRiskNoticeShort,
	}
	qqMu.Lock()
	st.Available = qqReader != nil
	if !qqOpened.IsZero() {
		st.LastOpenAt = qqOpened.Format("2006-01-02 15:04:05")
	}
	qqMu.Unlock()
	return st
}

// QQOpen 关闭旧连接并重新提取密钥、解密、打开。高风险：调用前界面必须二次确认。
func (a *App) QQOpen(dbDir string) (QQStatus, error) {
	qqMu.Lock()
	defer qqMu.Unlock()
	if qqReader != nil {
		qqReader.Close()
		qqReader = nil
	}
	qqLog = nil
	emit := func(s string) { qqLog = append(qqLog, s) }

	reader, err := qqdb.Open(dbDir, emit)
	if err != nil {
		return QQStatus{
			Available: false, DBDir: dbDir, Detail: err.Error(),
			Risk: QQRiskNotice, RiskShort: QQRiskNoticeShort, Log: qqLog,
		}, err
	}
	qqReader = reader
	qqOpened = time.Now()
	sess, _ := reader.Sessions(1000)
	// 传入的 dbDir 可能为空（自动探测），这里改用实际探测到的目录，断开后界面仍能显示。
	paths := qqdb.DetectDBDir(dbDir)
	qqDir = paths.DBDir
	return QQStatus{
		Available: true, Found: true, DBDir: paths.DBDir, Account: paths.Account,
		Sessions: len(sess), Detail: "已连接 QQ 本地库（内存副本将在断开时删除）",
		Risk: QQRiskNotice, RiskShort: QQRiskNoticeShort,
		LastOpenAt: qqOpened.Format("2006-01-02 15:04:05"), Log: qqLog,
	}, nil
}

// QQClose 断开并删除解密副本。
func (a *App) QQClose() QQStatus {
	qqMu.Lock()
	defer qqMu.Unlock()
	if qqReader != nil {
		qqReader.Close()
		qqReader = nil
	}
	return QQStatus{
		Available: false, DBDir: qqDir, Found: qqDir != "",
		Detail: "已断开；解密副本已删除",
		Risk:   QQRiskNotice, RiskShort: QQRiskNoticeShort,
	}
}

// QQSessions 列出会话（需先 QQOpen）。
func (a *App) QQSessions(keyword string, limit int) ([]QQSession, error) {
	qqMu.Lock()
	reader := qqReader
	qqMu.Unlock()
	if reader == nil {
		return nil, fmt.Errorf("尚未连接 QQ 本地库，请先在「高风险：QQ 直连」里连接")
	}
	rows, err := reader.Sessions(limit)
	if err != nil {
		return nil, err
	}
	kw := strings.ToLower(strings.TrimSpace(keyword))
	out := make([]QQSession, 0, len(rows))
	for _, s := range rows {
		if kw != "" &&
			!strings.Contains(strings.ToLower(s.Talker), kw) &&
			!strings.Contains(strings.ToLower(s.LastMsg), kw) {
			continue
		}
		name := s.Title
		if name == "" {
			name = s.Talker
		}
		out = append(out, QQSession{
			Talker: s.Talker, Name: name, LastMsg: s.LastMsg, LastTime: s.LastTime, IsGroup: s.IsGroup,
		})
	}
	return out, nil
}

// QQMessages 读取某会话最近消息。
func (a *App) QQMessages(talker string, limit int) ([]QQMessage, error) {
	qqMu.Lock()
	reader := qqReader
	qqMu.Unlock()
	if reader == nil {
		return nil, fmt.Errorf("尚未连接 QQ 本地库")
	}
	msgs, err := reader.Messages(talker, limit)
	if err != nil {
		return nil, err
	}
	out := make([]QQMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, QQMessage{
			Seq: m.Seq, Time: m.Time, Sender: m.Sender, IsSelf: m.IsSelf, Content: m.Content,
		})
	}
	return out, nil
}

// QQAnalyze 读取某会话最近消息，本地筛选；若已配置模型再生成摘要。
func (a *App) QQAnalyze(talker string, limit int, minScore float64, useAI bool) (QQAnalyzeResult, error) {
	qqMu.Lock()
	reader := qqReader
	qqMu.Unlock()
	if reader == nil {
		return QQAnalyzeResult{}, fmt.Errorf("尚未连接 QQ 本地库")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if minScore <= 0 {
		minScore = 0.3
	}
	msgs, err := reader.Messages(talker, limit)
	if err != nil {
		return QQAnalyzeResult{}, err
	}
	sessionTitle := reader.SessionTitle(talker)
	res := QQAnalyzeResult{
		Session: sessionTitle, Total: len(msgs),
		Risk: QQRiskNotice, RiskShort: QQRiskNoticeShort,
	}
	var lines []string
	for _, m := range msgs {
		if strings.TrimSpace(m.Content) != "" {
			lines = append(lines, m.Content)
		}
	}
	for _, c := range chatsift.CandidatesFromCaptures(lines, minScore, chatsift.DefaultRules()) {
		res.Candidates = append(res.Candidates, ChatCandidate{Text: c.Text, Importance: c.Importance, Fingerprint: c.Fingerprint, Source: sessionTitle})
	}
	if !useAI {
		return res, nil
	}
	client := a.llmClient()
	if client == nil {
		res.Warning = "未配置 API key：已完成本地筛选；配置模型后可生成会话摘要"
		return res, nil
	}
	// 发言人昵称是真实身份，Mask 认不出来（它只认占位符表里的姓名和
	// 手机号/证件号这类形状），过去的实现只脱敏正文，昵称原样发给了模型。
	senders := make([]string, 0, len(msgs))
	for _, m := range msgs {
		senders = append(senders, m.Sender)
	}
	labels, maskNames := speakerLabels(senders)
	_, titleNames := chatTitleLabel(sessionTitle)
	transcript := a.redactForCloudWith(buildQQTranscript(msgs, labels, 6000),
		append(maskNames, titleNames...))
	if transcript == "" {
		res.Warning = "该会话没有可摘要的文本消息"
		return res, nil
	}
	system := "你是记忆整理助手。阅读一段 QQ 聊天记录，输出简洁中文摘要：" +
		"1) 讨论主题；2) 明确的决定/结论；3) 待办事项（含时间与负责人，如提到）；4) 风险或需跟进点。" +
		"只依据原文，不要编造；不确定的不要写。用短段落或要点，总长不超过 300 字。" +
		privacy.PlaceholderRule
	answer, err := client.WithTask("qq").Complete(system, transcript, 800, nil)
	if err != nil {
		res.Warning = "本地筛选已完成，但生成摘要失败：" + err.Error()
		return res, nil
	}
	res.Summary = strings.TrimSpace(answer)
	return res, nil
}

// buildQQTranscript 拼带发言人的转录；labels 见 speakerLabels。
func buildQQTranscript(msgs []qqdb.Message, labels map[string]string, budget int) string {
	parts := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if strings.TrimSpace(m.Content) == "" {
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
	start := 0
	for i := len(parts) - 1; i >= 0; i-- {
		total += len([]rune(parts[i])) + 1
		if total > budget {
			start = i + 1
			break
		}
	}
	return strings.TrimSpace(strings.Join(parts[start:], "\n"))
}
