package qqdb

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"amc/internal/securefs"

	_ "modernc.org/sqlite"
)

func openFileRead(p string) (*os.File, error) { return os.Open(p) }

// Reader 持有一次 QQ 读取会话：解密出的临时目录与打开的 nt_msg 连接。
// 必须先 Close，Close 会删除全部解密副本。
type Reader struct {
	dir   string
	db    *sql.DB
	names *nameBook
	info  []string
}

// Open 执行：探测目录→提取密钥→解密 nt_msg.db 到临时目录→打开。dbDir 为空时自动探测。
func Open(dbDir string, progress func(string)) (*Reader, error) {
	emit := func(s string) {
		if progress != nil {
			progress(s)
		}
	}
	target := dbDir
	if strings.TrimSpace(target) == "" {
		paths := DetectDBDir("")
		if !paths.Found {
			return nil, errors.New("未找到 QQ 数据目录：" + paths.Detail)
		}
		target = paths.DBDir
	}
	msgDB := filepath.Join(target, "nt_msg.db")
	if _, err := os.Stat(msgDB); err != nil {
		return nil, fmt.Errorf("目录里没有 nt_msg.db：%s", target)
	}

	emit("正在读取 QQ 进程内存以提取密钥…")
	// 昵称/群名在 profile_info.db、group_info.db，各库密钥不同，需一并提取。
	targets := []string{msgDB}
	for _, f := range []string{"profile_info.db", "group_info.db"} {
		p := filepath.Join(target, f)
		if _, err := os.Stat(p); err == nil {
			targets = append(targets, p)
		}
	}
	keys, details, err := extractKeysFor(targets)
	if err != nil {
		return nil, err
	}
	msgKey := keys["nt_msg.db"]
	if msgKey == "" {
		return nil, errors.New("未能提取 nt_msg.db 的密钥")
	}
	emit("已获得密钥，正在解密 nt_msg.db…")

	tmp, err := os.MkdirTemp("", fmt.Sprintf("amc-qqdump-%d-*", os.Getpid()))
	if err != nil {
		return nil, err
	}
	// 解密后的明文库就落在这个目录里。%TEMP% 的默认 ACL 允许本机其它用户读取，
	// 所以必须收紧——wechatdb 一直是这么做的，QQ 这条路径此前漏了（C-2）。
	securefs.LockDownDir(tmp)
	r := &Reader{dir: tmp, info: details}

	outPath := filepath.Join(tmp, "nt_msg.db")
	res, derr := decryptDatabaseReport(msgDB, outPath, msgKey)
	if derr == nil && res.OK {
		// 各库用各自密钥解密；昵称读取失败不影响消息读取。
		r.names = loadNameBook(target, keys, tmp)
		if res.BadPages > 0 {
			emit(fmt.Sprintf("注意：%d/%d 页校验失败已跳过（不影响其余数据）", res.BadPages, res.TotalPages))
		}
		if res.Params != "" && res.Params != candidateParams[0].name {
			emit("已按 " + res.Params + " 参数解密（QQ 版本页参数与默认不同）")
		}
	}
	// 解密后立即清空密钥引用。
	keys = nil
	msgKey = ""
	if derr != nil || !res.OK {
		r.Close()
		if derr != nil {
			return nil, derr
		}
		return nil, errors.New("nt_msg.db 解密失败")
	}

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(outPath)+"?_pragma=busy_timeout(3000)")
	if err != nil {
		r.Close()
		return nil, err
	}
	r.db = db
	if err := ensureMsgTables(db); err != nil {
		r.Close()
		return nil, fmtTableMissing()
	}
	emit("已解密并可查询")
	return r, nil
}

// Sessions 返回会话列表（按最近活跃倒序）。
func (r *Reader) Sessions(limit int) ([]Session, error) {
	if r.db == nil {
		return nil, errors.New("未打开数据库")
	}
	return listSessions(r.db, limit, r.names)
}

// Messages 读取某会话最近消息（跨 c2c/group 表合并，按时间升序）。
func (r *Reader) Messages(talker string, limit int) ([]Message, error) {
	if r.db == nil {
		return nil, errors.New("未打开数据库")
	}
	if talker == "" {
		return nil, errors.New("会话不能为空")
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	type tbl struct {
		name  string
		group bool
	}
	var all []Message
	for _, t := range []tbl{{"c2c_msg_table", false}, {"group_msg_table", true}, {"discuss_msg_table", true}} {
		rows, err := queryTable(r.db, t.name, talker, limit)
		if err != nil {
			continue
		}
		for _, row := range rows {
			content := textFromBody(row.body)
			if content == "" {
				continue
			}
			sender := row.sendName
			if !row.isSelf {
				disp := row.sendNick
				if disp == "" {
					disp = row.sendCard
				}
				if disp == "" && t.group {
					disp = r.names.card(row.talker, row.senderID)
				}
				if disp == "" {
					disp = r.names.friend(row.senderID)
				}
				if disp != "" {
					sender = disp
				}
			}
			ts := ""
			if row.msgTime > 0 {
				ts = unixToLocal(row.msgTime)
			}
			all = append(all, Message{
				Seq: row.seq, Time: ts, Talker: row.talker, Sender: sender,
				SenderID: row.senderID, IsSelf: row.isSelf, IsGroup: t.group, Content: content,
			})
		}
	}
	sortMessages(all)
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all, nil
}

// Details 返回密钥提取阶段诊断（不含密钥）。
func (r *Reader) Details() []string { return r.info }

// SessionTitle 返回 QQ 会话显示名（群名/好友名，查不到返回原值）。
func (r *Reader) SessionTitle(talker string) string {
	if r == nil {
		return talker
	}
	if g := r.names.group(talker); g != "" {
		return g
	}
	if f := r.names.friend(talker); f != "" {
		return f
	}
	return talker
}

// Close 关闭连接并删除解密临时目录。
func (r *Reader) Close() {
	if r.db != nil {
		_ = r.db.Close()
		r.db = nil
	}
	if r.dir != "" {
		_ = os.RemoveAll(r.dir)
		r.dir = ""
	}
}
