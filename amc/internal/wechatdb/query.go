package wechatdb

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

// Message 是从本地库解析出的一条消息（已剔除大部分二进制媒体，只保留可读文本与引用）。
type Message struct {
	Seq           int64  `json:"seq"`
	Time          string `json:"time"`
	Talker        string `json:"talker"`
	Sender        string `json:"sender"`
	IsSelf        bool   `json:"is_self"`
	IsChatRoom    bool   `json:"is_chat_room"`
	Type          int    `json:"type"`
	Content       string `json:"content"`
	ReferContent  string `json:"refer_content,omitempty"`
	ReferSender   string `json:"refer_sender,omitempty"`
	RevokedSource string `json:"revoked_source,omitempty"`
}

// Session 是一个会话概览。
type Session struct {
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Remark   string `json:"remark"`
	Alias    string `json:"alias"`
	LastMsg  string `json:"last_message"`
	LastTime string `json:"last_time"`
	Unread   int    `json:"unread"`
}

var zstdReader, _ = zstd.NewReader(nil,
	zstd.WithDecoderConcurrency(1),
	zstd.WithDecoderMaxMemory(64<<20),
	zstd.WithDecoderMaxWindow(64<<20),
)

// decodeContent 先尝试 zstd 解压（消息正文常被压缩），失败按 UTF-8 直读。
func decodeContent(raw []byte) string {
	if len(raw) >= 4 && raw[0] == 0x28 && raw[1] == 0xb5 && raw[2] == 0x2f && raw[3] == 0xfd {
		if zstdReader != nil {
			if dec, err := zstdReader.DecodeAll(raw, nil); err == nil {
				if len(dec) > 8<<20 {
					return "" // 防压缩炸弹：单条消息解压后超过 8MB 直接丢弃
				}
				return string(dec)
			}
		}
	}
	return string(raw)
}

// md5Hex 计算会话表名用的 md5。
func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

var (
	reAppTitle   = regexp.MustCompile(`(?s)<title>(?:<!\[CDATA\[)?(.*?)(?:\]\]>)?</title>`)
	reAppDes     = regexp.MustCompile(`(?s)<des>(?:<!\[CDATA\[)?(.*?)(?:\]\]>)?</des>`)
	reAppType    = regexp.MustCompile(`<type>(\d+)</type>`)
	reContentTag = regexp.MustCompile(`(?s)<content>(.*?)</content>`)
	reCDATA      = regexp.MustCompile(`(?s)<!\[CDATA\[(.*?)\]\]>`)
	reEmojiCDN   = regexp.MustCompile(`cdnurl\s*=\s*"([^"]+)"`)
	reVoiceLen   = regexp.MustCompile(`voicelength="(\d+)"`)
	reLocLabel   = regexp.MustCompile(`label="([^"]+)"`)
	reLocPoi     = regexp.MustCompile(`poiname="([^"]+)"`)
	reAppSize    = regexp.MustCompile(`<totalsize>(\d+)</totalsize>`)
	reReferMsg   = regexp.MustCompile(`(?s)<refermsg>(.*?)</refermsg>`)
	reReferName  = regexp.MustCompile(`(?s)<displayname>(.*?)</displayname>`)
)

var appTypeLabels = map[int]string{
	5: "", 6: "[文件]", 8: "[动画表情]", 17: "[实时位置]", 19: "[合并转发]",
	21: "[名片]", 33: "[小程序]", 36: "[小程序]", 51: "[服务通知]", 57: "",
	62: "[视频号]", 63: "[视频号直播]", 76: "[视频号视频]", 87: "[群公告]",
	88: "[红包]", 95: "[投票]", 109: "[游戏]", 2000: "[服务通知]",
}

func mediaLabel(t int) string {
	switch t {
	case 3:
		return "[图片]"
	case 34:
		return "[语音]"
	case 43:
		return "[视频]"
	case 47:
		return "[表情]"
	case 48:
		return "[位置]"
	case 49:
		return "[文件]"
	}
	return fmt.Sprintf("[消息类型:%d]", t)
}

// parseRow 把一行消息记录解析成 Message。列序固定：sort_seq, create_time, local_type,
// message_content, compress_content, status, source, packed_info_data。
func parseRow(row []any, talker string) Message {
	getInt := func(i int) int64 {
		switch v := row[i].(type) {
		case int64:
			return v
		case []byte:
			n, _ := strconv.ParseInt(string(v), 10, 64)
			return n
		case string:
			n, _ := strconv.ParseInt(v, 10, 64)
			return n
		}
		return 0
	}
	getBytes := func(i int) []byte {
		switch v := row[i].(type) {
		case []byte:
			return v
		case string:
			return []byte(v)
		}
		return nil
	}

	seq := getInt(0)
	createTime := getInt(1)
	localType := int(getInt(2) & 0xFFFF)
	rawContent := getBytes(3)
	status := getInt(5)
	source := strings.TrimSpace(string(getBytes(6)))

	text := decodeContent(rawContent)
	isRoom := strings.HasSuffix(talker, "@chatroom")

	m := Message{
		Seq:        seq,
		Time:       time.Unix(createTime, 0).Format("2006-01-02 15:04:05"),
		Talker:     talker,
		IsSelf:     status == 2,
		IsChatRoom: isRoom,
		Type:       localType,
	}

	sender := ""
	content := text
	if isRoom && text != "" {
		if idx := strings.Index(text, ":\n"); idx > 0 && idx < 60 {
			sender = text[:idx]
			content = text[idx+2:]
		} else if localType != 10000 && strings.HasPrefix(source, "wxid_") {
			sender = source
		}
	}
	if m.IsSelf {
		sender = "我"
	} else if sender == "" {
		sender = talker
	}
	m.Sender = sender

	content = normalizeContent(content, localType)
	if localType == 49 && strings.Contains(content, "<") {
		content, m.ReferContent, m.ReferSender = parseAppMessage(content)
	}
	if localType == 10002 {
		if c := reCDATA.FindStringSubmatch(content); c != nil {
			content = strings.TrimSpace(c[1])
		}
	}
	m.Content = strings.TrimSpace(content)
	return m
}

func normalizeContent(content string, localType int) string {
	switch localType {
	case 3, 43:
		return mediaLabel(localType)
	case 47:
		return "[表情]"
	case 34:
		// voicelength 单位毫秒；能解析出来就带上时长，便于后续判断哪条语音值得听。
		if v := reVoiceLen.FindStringSubmatch(content); v != nil {
			if ms, err := strconv.Atoi(v[1]); err == nil && ms > 0 {
				secs := (ms + 999) / 1000
				return fmt.Sprintf("[语音 %d秒]", secs)
			}
		}
		return "[语音]"
	case 48:
		if p := reLocPoi.FindStringSubmatch(content); p != nil {
			return p[1]
		}
		if l := reLocLabel.FindStringSubmatch(content); l != nil {
			return l[1]
		}
		return "[位置]"
	case 10000:
		if c := reContentTag.FindStringSubmatch(content); c != nil {
			return strings.TrimSpace(c[1])
		}
	}
	if content == "" || content[0] < 0x20 {
		if localType == 1 || localType == 10000 || localType == 10002 {
			return content
		}
		return mediaLabel(localType)
	}
	_ = reEmojiCDN
	_ = reVoiceLen
	return content
}

// humanBytes 把字节数格式化成可读大小。
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// parseAppMessage 抽取 appmsg（链接/引用/合并转发等）的可读标题与引用。
func parseAppMessage(raw string) (content, referContent, referSender string) {
	title := ""
	if t := reAppTitle.FindStringSubmatch(raw); t != nil {
		title = strings.TrimSpace(t[1])
	}
	des := ""
	if d := reAppDes.FindStringSubmatch(raw); d != nil {
		des = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(d[1], "&#x20;", " "), "&#x0A;", "\n"))
	}
	appType := 0
	if ty := reAppType.FindStringSubmatch(raw); ty != nil {
		appType, _ = strconv.Atoi(ty[1])
	}
	if r := reReferMsg.FindStringSubmatch(raw); r != nil {
		if c := reContentTag.FindStringSubmatch(r[1]); c != nil {
			referContent = strings.TrimSpace(c[1])
		}
		if dn := reReferName.FindStringSubmatch(r[1]); dn != nil {
			referSender = strings.TrimSpace(dn[1])
		}
	}
	prefix := appTypeLabels[appType]
	if title == "" {
		title = mediaLabel(49)
	}
	content = title
	if des != "" && len(des) < 500 {
		content = prefix + title + "\n" + des
	} else if prefix != "" {
		content = prefix + " " + title
	}
	// 文件消息补上大小，便于事后判断要不要找对方要原文件。
	if appType == 6 {
		if s := reAppSize.FindStringSubmatch(raw); s != nil {
			if n, err := strconv.ParseInt(s[1], 10, 64); err == nil && n > 0 {
				content += fmt.Sprintf("（%s）", humanBytes(n))
			}
		}
	}
	if appType == 57 && referContent != "" {
		ref := referContent
		if len([]rune(ref)) > 100 {
			ref = string([]rune(ref)[:100]) + "..."
		}
		content = title + "\n▎回复 " + referSender + ": " + ref
	}
	return content, referContent, referSender
}

// loadContacts 读取 contact.db 的 username→显示名映射。
func loadContacts(db *sql.DB) (map[string]string, error) {
	out := map[string]string{}
	rows, err := db.Query(`SELECT username, COALESCE(remark,''), COALESCE(nick_name,''), COALESCE(alias,'') FROM contact`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var username, remark, nick, alias string
		if err := rows.Scan(&username, &remark, &nick, &alias); err != nil {
			continue
		}
		name := remark
		if name == "" {
			name = nick
		}
		if name == "" {
			name = alias
		}
		if name == "" {
			name = username
		}
		out[username] = name
	}
	return out, rows.Err()
}

// loadSessions 读取 session.db 的会话列表。
func loadSessions(db *sql.DB, contacts map[string]string, keyword string, limit int) ([]Session, error) {
	rows, err := db.Query(`SELECT username, COALESCE(summary,''), last_timestamp, COALESCE(unread_count,0)
		FROM SessionTable WHERE is_hidden=0 ORDER BY sort_timestamp DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	kw := strings.ToLower(strings.TrimSpace(keyword))
	for rows.Next() {
		var username, summary string
		var lastTS int64
		var unread int
		if err := rows.Scan(&username, &summary, &lastTS, &unread); err != nil {
			continue
		}
		// brand*sessionholder 是品牌会话的内部占位，不是真实聊天。
		if strings.HasPrefix(username, "brand") && strings.HasSuffix(username, "sessionholder") {
			continue
		}
		name := contacts[username]
		if name == "" {
			name = username
		}
		if kw != "" && !strings.Contains(strings.ToLower(username), kw) && !strings.Contains(strings.ToLower(name), kw) && !strings.Contains(strings.ToLower(summary), kw) {
			continue
		}
		s := Session{Username: username, Nickname: name, LastMsg: summary, Unread: unread}
		if lastTS > 0 {
			s.LastTime = time.Unix(lastTS, 0).Format("2006-01-02 15:04:05")
		}
		out = append(out, s)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// queryMessages 从已解密的某分片库按会话读消息。talker 决定表名 Msg_<md5(talker)>。
func queryMessages(db *sql.DB, talker string, keyword string, limit, offset int, asc bool, since, until int64) ([]Message, error) {
	table := "Msg_" + md5Hex(talker)
	var exists int
	if err := db.QueryRow(`SELECT 1 FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&exists); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}

	var conds []string
	var args []any
	if keyword != "" {
		conds = append(conds, "message_content LIKE ?")
		args = append(args, "%"+keyword+"%")
	}
	if since > 0 {
		conds = append(conds, "create_time >= ?")
		args = append(args, since)
	}
	if until > 0 {
		conds = append(conds, "create_time <= ?")
		args = append(args, until)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	order := "DESC"
	if asc {
		order = "ASC"
	}
	sqlStr := fmt.Sprintf(`SELECT sort_seq, create_time, local_type, message_content, compress_content, status, source, packed_info_data
		FROM "%s" %s ORDER BY sort_seq %s LIMIT ? OFFSET ?`, table, where, order)
	args = append(args, limit, offset)

	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, _ := rows.Columns()
	var out []Message
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			continue
		}
		out = append(out, parseRow(vals, talker))
	}
	if !asc {
		sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	}
	return out, rows.Err()
}
