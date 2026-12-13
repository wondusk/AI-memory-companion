package wechatdb

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"amc/internal/securefs"

	_ "modernc.org/sqlite"
)

// neededDB 只解密查询用到的库：会话、联系人、消息分片。
// 头像、朋友圈、表情、收藏等不参与当前功能，跳过可显著缩短首开时间。
func neededDB(rel string) bool {
	base := strings.ToLower(filepath.Base(rel))
	return reMessage.MatchString(base) || reContact.MatchString(base) || reSession.MatchString(base)
}

// Reader 持有一次读取会话：解密出的临时目录与打开的分片连接。
// 必须先 Close 再丢弃，Close 会删除全部解密副本并把密钥从内存清掉。
type Reader struct {
	dir      string
	contacts *sql.DB
	session  *sql.DB
	shards   []*sql.DB
	names    map[string]string
	info     []string
}

// Open 用「用户已确认高风险」为前提，执行：探测目录→提取密钥→逐库解密到临时目录→打开。
// dbDir 为 nil 时自动探测。progress 用于回显阶段（可空）。
func Open(dbDir string, progress func(string)) (*Reader, error) {
	cleanupStaleDumps()
	emit := func(s string) {
		if progress != nil {
			progress(s)
		}
	}

	target := dbDir
	if strings.TrimSpace(target) == "" {
		paths := DetectDBDir("")
		if !paths.Found {
			return nil, errors.New("未找到微信数据目录：" + paths.Detail)
		}
		target = paths.DBDir
	}

	emit("正在读取微信进程内存以提取密钥…")
	keyStart := time.Now()
	keyMap, details, err := extractDBKeys(target)
	if err != nil {
		return nil, err
	}
	emit(fmt.Sprintf("密钥提取完成（%.2fs）", time.Since(keyStart).Seconds()))

	tmp, err := os.MkdirTemp("", fmt.Sprintf("amc-wxdump-%d-*", os.Getpid()))
	if err != nil {
		return nil, err
	}
	securefs.LockDownDir(tmp)
	r := &Reader{dir: tmp, info: details}

	// 逐个库解密。失败的单库跳过，不阻断（不同 salt 个别缺密钥属正常）。
	decStart := time.Now()
	decrypted, decErr := decryptAll(target, tmp, keyMap, emit)
	wipeKeyMap(keyMap)
	if decErr != nil && decrypted == 0 {
		r.Close()
		return nil, decErr
	}
	emit(fmt.Sprintf("已解密 %d 个库（%.2fs）", decrypted, time.Since(decStart).Seconds()))

	if err := r.open(); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

// wipeKeyMap 尽力清空密钥 map，缩短密钥在内存中的驻留时间（Go 无法保证被 GC 前擦除）。
func wipeKeyMap(m map[string]string) {
	for k := range m {
		delete(m, k)
	}
}

// cleanupStaleDumps 清理上次异常退出遗留的解密临时目录（明文微信库），
// 只删除超过 1 小时的，避免误删正在使用的。
func cleanupStaleDumps() {
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-time.Hour)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "amc-wxdump-") {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(os.TempDir(), e.Name()))
	}
}

// decryptAll 解密 dbDir 下所有能匹配到密钥的库，返回成功数。
func decryptAll(dbDir, outDir string, keyMap map[string]string, emit func(string)) (int, error) {
	files, err := collectDBFiles(dbDir)
	if err != nil {
		return 0, err
	}
	ok := 0
	for _, f := range files {
		if !neededDB(f.rel) {
			continue
		}
		key, has := keyMap[f.salt]
		if !has {
			continue
		}
		outPath := filepath.Join(outDir, f.rel)
		good, derr := decryptDatabase(f.path, outPath, key)
		if derr != nil || !good {
			continue
		}
		ok++
	}
	if ok == 0 {
		return 0, errors.New("所有库都未能解密，密钥可能不匹配")
	}
	return ok, nil
}

// open 打开联系人库、会话库与所有消息分片。
func (r *Reader) open() error {
	sqliteQuirk := "?_pragma=busy_timeout(3000)"
	openRead := func(path string) (*sql.DB, error) {
		return sql.Open("sqlite", "file:"+filepath.ToSlash(path)+sqliteQuirk)
	}

	var err error
	if p := findFile(r.dir, reContact); p != "" {
		r.contacts, err = openRead(p)
		if err == nil {
			r.names, _ = loadContacts(r.contacts)
		}
	}
	if r.names == nil {
		r.names = map[string]string{}
	}

	if p := findFile(r.dir, reSession); p != "" {
		r.session, err = openRead(p)
		if err != nil {
			return err
		}
	}

	var msgPaths []string
	filepath.WalkDir(r.dir, func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		if reMessage.MatchString(strings.ToLower(d.Name())) {
			msgPaths = append(msgPaths, path)
		}
		return nil
	})
	sort.Strings(msgPaths)
	for _, p := range msgPaths {
		db, oerr := openRead(p)
		if oerr != nil {
			continue
		}
		r.shards = append(r.shards, db)
	}
	if len(r.shards) == 0 {
		return errors.New("没有找到消息数据库（message*.db）")
	}
	return nil
}

// Sessions 返回会话列表（按最近活跃倒序）。keyword 为空返回全部。
func (r *Reader) Sessions(keyword string, limit int) ([]Session, error) {
	if r.session == nil {
		return nil, errors.New("没有找到 session.db")
	}
	return loadSessions(r.session, r.names, keyword, limit)
}

// Messages 读取某会话的消息（跨分片合并，按时间升序）。since/until 为 Unix 秒，0 表示不限。
func (r *Reader) Messages(talker, keyword string, limit int, since, until int64) ([]Message, error) {
	if talker == "" {
		return nil, errors.New("会话不能为空")
	}
	if limit <= 0 {
		limit = 200
	}
	var all []Message
	seen := map[int64]bool{}
	// 每个分片单独查，再合并去重（同一消息可能因 WAL 重叠出现在相邻分片）。
	per := limit
	for _, db := range r.shards {
		msgs, err := queryMessages(db, talker, keyword, per, 0, false, since, until)
		if err != nil {
			continue
		}
		for _, m := range msgs {
			if seen[m.Seq] {
				continue
			}
			seen[m.Seq] = true
			if strings.HasPrefix(m.Sender, "wxid_") {
				m.Sender = r.ContactName(m.Sender)
			}
			if strings.HasPrefix(m.ReferSender, "wxid_") {
				m.ReferSender = r.ContactName(m.ReferSender)
			}
			all = append(all, m)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Seq < all[j].Seq })
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all, nil
}

// ContactName 把 wxid 解析成显示名（查不到返回原值）。
func (r *Reader) ContactName(wxid string) string {
	if n, ok := r.names[wxid]; ok && n != "" {
		return n
	}
	return wxid
}

// Details 返回密钥提取阶段的诊断行（不含任何密钥值）。
func (r *Reader) Details() []string { return r.info }

// Close 关闭所有连接并删除解密临时目录。
func (r *Reader) Close() {
	for _, db := range r.shards {
		if db != nil {
			_ = db.Close()
		}
	}
	if r.contacts != nil {
		_ = r.contacts.Close()
	}
	if r.session != nil {
		_ = r.session.Close()
	}
	if r.dir != "" {
		_ = os.RemoveAll(r.dir)
		r.dir = ""
	}
}

// findFile 在解密目录里找第一个匹配正则的文件。
func findFile(root string, re interface{ MatchString(string) bool }) string {
	var hit string
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || hit != "" {
			if hit != "" {
				return filepath.SkipAll
			}
			return nil
		}
		if re.MatchString(strings.ToLower(d.Name())) {
			hit = path
			return filepath.SkipAll
		}
		return nil
	})
	return hit
}
