package qqdb

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Message 是从 QQ 本地库解析出的一条消息（只保留可读文本与关键元信息）。
type Message struct {
	Seq      int64  `json:"seq"`
	Time     string `json:"time"`
	Talker   string `json:"talker"` // 会话标识（好友 uin / 群号）
	Sender   string `json:"sender"` // 发送者显示名或 uin
	SenderID string `json:"sender_id"`
	IsSelf   bool   `json:"is_self"`
	IsGroup  bool   `json:"is_group"`
	Content  string `json:"content"`
}

// Session 是一个会话概览。
type Session struct {
	Talker   string `json:"talker"`
	Title    string `json:"title"`
	LastMsg  string `json:"last_message"`
	LastTime string `json:"last_time"`
	IsGroup  bool   `json:"is_group"`
}

// msgRow 是从某张消息表读出的一行原始数据。
type msgRow struct {
	msgID    int64
	seq      int64
	msgTime  int64
	talker   string
	senderID string
	sendName string
	isSelf   bool
	body     []byte
}

// queryTable 从指定消息表读取最近消息。各列用「列名探测」避免版本差异。
func queryTable(db *sql.DB, table, talker string, limit int) ([]msgRow, error) {
	if !tableExists(db, table) {
		return nil, nil
	}
	cols, err := tableColumns(db, table)
	if err != nil {
		return nil, err
	}
	has := func(name string) bool {
		_, ok := cols[name]
		return ok
	}
	// 关键列（数字列名）按 QQ 约定；不同版本若缺失则跳过对应字段。
	pick := func(candidates ...string) string {
		for _, c := range candidates {
			if has(c) {
				return quoteIdent(c)
			}
		}
		return ""
	}
	colMsgID := pick("40001", "40010")
	colSeq := pick("40003", "40002")
	colTime := pick("40050", "40051")
	colTalker := pick("40021", "40020")
	colSender := pick("40033", "40030")
	colBody := pick("40800")

	if colBody == "" || colTalker == "" {
		return nil, fmt.Errorf("表 %s 缺少关键列（消息体/会话），可能版本不受支持", table)
	}

	sel := []string{}
	if colMsgID != "" {
		sel = append(sel, colMsgID)
	} else {
		sel = append(sel, "0")
	}
	if colSeq != "" {
		sel = append(sel, colSeq)
	} else {
		sel = append(sel, "0")
	}
	if colTime != "" {
		sel = append(sel, colTime)
	} else {
		sel = append(sel, "0")
	}
	sel = append(sel, colTalker)
	if colSender != "" {
		sel = append(sel, colSender)
	} else {
		sel = append(sel, "''")
	}
	sel = append(sel, colBody)

	orderBy := colSeq
	if orderBy == "" {
		orderBy = colMsgID
	}
	if orderBy == "" {
		orderBy = "rowid"
	}

	where := ""
	args := []any{}
	if strings.TrimSpace(talker) != "" {
		where = " WHERE " + colTalker + " = ?"
		args = append(args, talker)
	}
	args = append(args, limit)
	sqlStr := fmt.Sprintf(`SELECT %s FROM %s%s ORDER BY %s DESC LIMIT ?`,
		strings.Join(sel, ", "), quoteIdent(table), where, orderBy)

	rows, err := db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []msgRow
	for rows.Next() {
		var msgID, seq, mt int64
		var talkerVal, sender string
		var body []byte
		if err := rows.Scan(&msgID, &seq, &mt, &talkerVal, &sender, &body); err != nil {
			continue
		}
		r := msgRow{msgID: msgID, seq: seq, msgTime: mt, talker: talkerVal, senderID: sender, body: body}
		r.sendName, r.isSelf = decodeSender(sender)
		out = append(out, r)
	}
	// 恢复时间升序。
	sort.Slice(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	return out, rows.Err()
}

// tableColumns 返回表的列名集合。
func tableColumns(db *sql.DB, table string) (map[string]struct{}, error) {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", quoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]struct{}{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			continue
		}
		cols[name] = struct{}{}
	}
	return cols, rows.Err()
}

func unixToLocal(sec int64) string {
	return time.Unix(sec, 0).Format("2006-01-02 15:04:05")
}

func sortMessages(msgs []Message) {
	sort.SliceStable(msgs, func(i, j int) bool {
		if msgs[i].Time == msgs[j].Time {
			return msgs[i].Seq < msgs[j].Seq
		}
		return msgs[i].Time < msgs[j].Time
	})
}

// decodeSender 把 QQ 的「uid」字段拆成显示名与是否自己。
// 常见形态： "u_xxxx" 或 "123456" ；群聊里可能带昵称前缀 "昵称<uin>"。
func decodeSender(raw string) (name string, isSelf bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.EqualFold(raw, "self") || raw == "0" {
		return "我", true
	}
	return raw, false
}

// c2cSessions / groupSessions 从两张消息表聚合会话列表。
func listSessions(db *sql.DB, limit int) ([]Session, error) {
	var out []Session
	for _, tc := range []struct {
		table string
		group bool
	}{
		{"c2c_msg_table", false},
		{"group_msg_table", true},
		{"discuss_msg_table", true},
	} {
		if !tableExists(db, tc.table) {
			continue
		}
		cols, err := tableColumns(db, tc.table)
		if err != nil {
			continue
		}
		has := func(n string) bool { _, ok := cols[n]; return ok }
		pick := func(cs ...string) string {
			for _, c := range cs {
				if has(c) {
					return quoteIdent(c)
				}
			}
			return ""
		}
		colTalker := pick("40021", "40020")
		colSeq := pick("40003", "40002")
		colTime := pick("40050", "40051")
		colBody := pick("40800")
		if colTalker == "" || colTime == "" || colBody == "" {
			continue
		}
		order := colSeq
		if order == "" {
			order = colTime
		}
		sqlStr := fmt.Sprintf(`SELECT %s, %s, %s FROM %s ORDER BY %s DESC LIMIT ?`,
			colTalker, colTime, colBody, quoteIdent(tc.table), order)
		rows, err := db.Query(sqlStr, limit*50)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for rows.Next() {
			var talker string
			var mt int64
			var body []byte
			if err := rows.Scan(&talker, &mt, &body); err != nil {
				continue
			}
			if talker == "" || seen[talker] {
				continue
			}
			seen[talker] = true
			s := Session{
				Talker:  talker,
				Title:   talker,
				LastMsg: textFromBody(body),
				IsGroup: tc.group,
			}
			if mt > 0 {
				s.LastTime = time.Unix(mt, 0).Format("2006-01-02 15:04:05")
			}
			out = append(out, s)
		}
		rows.Close()
	}
	// 按时间倒序。
	sort.Slice(out, func(i, j int) bool { return out[i].LastTime > out[j].LastTime })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// textFromBody 从 [40800] 的 protobuf 里抽取可读文本。
func textFromBody(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	fields := parseProto(body)
	t := extractText(fields)
	if t == "" {
		if kind := guessMedia(fields); kind != "" {
			return kind
		}
	}
	return t
}

// protoMap 是 fieldNumber -> 原始值（bytes 或 varint）。
type protoMap map[int][][]byte

// parseProto 解析一层 protobuf，返回每个字段号对应的若干 bytes 值。
// varint 值以十进制字符串存入（便于文本字段判断）。
func parseProto(buf []byte) protoMap {
	out := protoMap{}
	i := 0
	for i < len(buf) {
		key, n := readVarint(buf, i)
		if n == 0 {
			break
		}
		i += n
		field := int(key >> 3)
		wire := int(key & 7)
		switch wire {
		case 0: // varint
			v, m := readVarint(buf, i)
			if m == 0 {
				return out
			}
			i += m
			out[field] = append(out[field], []byte(strconv.FormatUint(v, 10)))
		case 2: // length-delimited
			l, m := readVarint(buf, i)
			if m == 0 || l > uint64(len(buf)-i-m) {
				return out
			}
			i += m
			out[field] = append(out[field], buf[i:i+int(l)])
			i += int(l)
		case 5:
			i += 4
		case 1:
			i += 8
		default:
			return out
		}
	}
	return out
}

func readVarint(buf []byte, i int) (uint64, int) {
	var v uint64
	var s uint
	for k := 0; k < 10; k++ {
		if i >= len(buf) {
			return 0, 0
		}
		b := buf[i]
		v |= uint64(b&0x7f) << s
		i++
		if b&0x80 == 0 {
			return v, k + 1
		}
		s += 7
	}
	return 0, 0
}

// extractText 在 protobuf 里递归找可读 UTF-8 文本。
// QQ 文本消息的元素结构：外层 [40800] -> 子消息含若干字段，文本内容一般是长度有限的 UTF-8。
func extractText(fields protoMap) string {
	best := ""
	for _, vals := range fields {
		for _, v := range vals {
			if t := printableText(v); len([]rune(t)) > len([]rune(best)) {
				best = t
			}
			// 递归一层，处理嵌套元素。
			if sub := parseProto(v); len(sub) > 0 {
				if t := extractText(sub); len([]rune(t)) > len([]rune(best)) {
					best = t
				}
			}
		}
	}
	return strings.TrimSpace(best)
}

// printableText 判断 bytes 是否是「可读文本」；过滤图片/XML/二进制。
func printableText(b []byte) string {
	if len(b) == 0 || len(b) > 4000 {
		return ""
	}
	if !utf8.Valid(b) {
		return ""
	}
	s := string(b)
	// 去掉控制字符后统计可打印比例。
	printable := 0
	total := 0
	for _, r := range s {
		total++
		if r == '\n' || r == '\t' || (r >= 0x20 && r != 0x7f) {
			printable++
		}
	}
	if total == 0 || float64(printable)/float64(total) < 0.85 {
		return ""
	}
	// 过滤明显是媒体占位/元数据的短串（如 6 位十六进制 md5、纯文件名）。
	trimmed := strings.TrimSpace(s)
	if looksLikeBinaryLabel(trimmed) {
		return ""
	}
	return trimmed
}

func looksLikeBinaryLabel(s string) bool {
	if s == "" {
		return true
	}
	// 纯 hex 且长度 32/40（md5/sha1）、纯数字、单字符标点。
	onlyHex := true
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			onlyHex = false
			break
		}
	}
	if onlyHex && (len(s) == 32 || len(s) == 40) {
		return true
	}
	return false
}

// guessMedia 判断非文本消息的大致类型（图片/语音/文件等）。
func guessMedia(fields protoMap) string {
	// 仅做粗略判断：有 45416（图片类型）→ 图片。
	if _, ok := fields[45416]; ok {
		return "[图片]"
	}
	if _, ok := fields[45402]; ok {
		return "[文件]"
	}
	return ""
}
