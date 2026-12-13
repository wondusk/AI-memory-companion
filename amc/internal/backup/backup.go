// Package backup 负责本地备份与整库导出。
//
// 备份是一个 zip：数据库快照 + .env + settings.json + 采集排除规则，
// 方便换机器或误删后恢复；导出则是把记忆库写成一个 Markdown 文件。
package backup

import (
	"archive/zip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"amc/internal/secret"
	"amc/internal/store"
)

// Result 描述一次备份的结果。
type Result struct {
	Path         string `json:"path"`
	IncludedEnv  bool   `json:"included_env"`
	PlaintextKey bool   `json:"plaintext_key"`
	Encrypted    bool   `json:"encrypted"`
}

// Create 生成一份 zip 备份，返回文件路径。
//
// dbPath 指向 SQLite 文件（可能不在 root 下，例如 MEMORY_DB 指到别处）；
// 备份前会先做一次 WAL checkpoint，保证 zip 里的 db 是完整的。
func Create(db *sql.DB, root, dbPath string) (Result, error) {
	return create(db, root, dbPath, "amc-backup-")
}

// CreateAuto 生成自动备份；与手动备份分开命名，滚动清理时互不影响。
func CreateAuto(db *sql.DB, root, dbPath string) (Result, error) {
	return create(db, root, dbPath, "amc-auto-backup-")
}

// CreateEncrypted 生成口令加密备份（.amcbackup），中间 zip 用后即删。
func CreateEncrypted(db *sql.DB, root, dbPath, passphrase string) (Result, error) {
	return createEncrypted(db, root, dbPath, "amc-backup-", passphrase)
}

// CreateAutoEncrypted 生成今日自动加密备份。
//
// 注意：本函数目前没有任何调用点，自动备份走的仍是明文版 CreateAuto。
// 接线需要一个「可移植的用户口令」——不能复用 DPAPI 保护的 key（那把密钥绑在
// 本机，备份拷到别处就解不开，等于废掉备份），而现有配置里没有存放备份口令的
// 字段（见 config.Settings）。在产品决定口令存哪之前，这里保持未接线状态，
// 不要把它当成「自动备份已加密」的证据。
func CreateAutoEncrypted(db *sql.DB, root, dbPath, passphrase string) (Result, error) {
	return createEncrypted(db, root, dbPath, "amc-auto-backup-", passphrase)
}

func createEncrypted(db *sql.DB, root, dbPath, prefix, passphrase string) (Result, error) {
	plain, err := create(db, root, dbPath, prefix)
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(plain.Path)
	dst := strings.TrimSuffix(plain.Path, ".zip") + EncryptedExt
	if _, err := EncryptFile(plain.Path, dst, passphrase); err != nil {
		return Result{}, err
	}
	return Result{
		Path: dst, IncludedEnv: plain.IncludedEnv,
		PlaintextKey: plain.PlaintextKey, Encrypted: true,
	}, nil
}

// createMu 串行化备份。
//
// create 的文件名只精确到秒，并发的自动备份（调度器）与手动备份（UI/CLI）会撞到
// 同一个 zip 路径，互相写坏对方。锁必须放在包里而不是调用方：app.go 只在手动备份
// 入口持 backupMu，调度器触发的 CreateAuto 完全没有锁。
var createMu sync.Mutex

func create(db *sql.DB, root, dbPath, prefix string) (Result, error) {
	createMu.Lock()
	defer createMu.Unlock()
	if db == nil {
		return Result{}, fmt.Errorf("数据库未打开")
	}
	dir := filepath.Join(root, "data", "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{}, err
	}
	name := prefix + time.Now().Format("20060102-150405") + ".zip"
	path := filepath.Join(dir, name)

	// N-13：用 VACUUM INTO 生成单事务一致性快照（含 WAL 中最新事务），
	// 取代「checkpoint 结果丢弃 + 裸拷贝主库」——避免备份少事务或撕裂。
	//
	// 快照放在 data/backups 而不是 %TEMP%：后者的默认 ACL 允许本机其它用户读取，
	// 等于在备份过程中短暂落一份明文库；data 目录已由 securefs.LockDownDir 收紧。
	//
	// defer 必须写在 Exec 之前：VACUUM INTO 失败时可能已经留下半截文件，
	// 旧实现把 defer 放在 Exec 之后，失败路径上快照会一直留在临时目录里。
	snap := filepath.Join(dir, fmt.Sprintf("amc-backsnap-%d.db", time.Now().UnixNano()))
	_ = os.Remove(snap)
	defer os.Remove(snap)
	if _, err := db.Exec("VACUUM INTO ?", snap); err != nil {
		return Result{}, fmt.Errorf("生成备份快照失败：%w", err)
	}

	f, err := os.Create(path)
	if err != nil {
		return Result{}, err
	}
	zw := zip.NewWriter(f)
	cleanup := func() {
		_ = zw.Close()
		_ = f.Close()
		_ = os.Remove(path)
	}
	add := func(src, inner string, required bool) error {
		if src == "" {
			return nil
		}
		if _, err := os.Stat(src); err != nil {
			if required {
				return fmt.Errorf("备份源不存在：%s", src)
			}
			return nil
		}
		w, err := zw.Create(inner)
		if err != nil {
			return err
		}
		in, err := os.Open(src)
		if err != nil {
			if required {
				return err
			}
			return nil
		}
		_, copyErr := io.Copy(w, in)
		closeErr := in.Close()
		if copyErr != nil {
			return fmt.Errorf("写入 %s 失败：%w", inner, copyErr)
		}
		return closeErr
	}

	if err := add(snap, "memory.db", true); err != nil {
		cleanup()
		return Result{}, err
	}
	optional := []struct{ src, inner string }{
		{filepath.Join(root, "data", "settings.json"), "settings.json"},
		{filepath.Join(root, "data", "screen_exclusions.json"), "screen_exclusions.json"},
		{filepath.Join(root, "README.md"), "README.md"},
	}
	includeEnv := true
	if _, ok, _ := secret.Load(filepath.Join(root, "data", "secret.bin")); ok {
		// Key 已由 DPAPI 加密存放，备份不再携带 .env，避免任何明文扩散。
		includeEnv = false
	}
	plaintextKey := false
	if includeEnv {
		envPath := filepath.Join(root, ".env")
		if data, err := os.ReadFile(envPath); err == nil && envHasPlaintextKey(data) {
			plaintextKey = true
		}
		optional = append([]struct{ src, inner string }{{envPath, ".env"}}, optional...)
	}
	for _, item := range optional {
		if err := add(item.src, item.inner, false); err != nil {
			cleanup()
			return Result{}, err
		}
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return Result{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return Result{}, err
	}
	return Result{Path: path, IncludedEnv: includeEnv, PlaintextKey: plaintextKey}, nil
}

// envHasPlaintextKey 判断 .env 里是否还有未加密的 API Key。
func envHasPlaintextKey(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		for _, key := range []string{"ANTHROPIC_AUTH_TOKEN=", "ANTHROPIC_API_KEY="} {
			if strings.HasPrefix(line, key) && strings.TrimSpace(strings.TrimPrefix(line, key)) != "" {
				return true
			}
		}
	}
	return false
}

// ExtractDatabase 把 zip 内的 memory.db 解到 dest，并做 quick_check 校验。
func ExtractDatabase(zipPath, dest string) error {
	encrypted, err := IsEncryptedFile(zipPath)
	if err != nil {
		return err
	}
	if !encrypted {
		return extractDatabaseFromZip(zipPath, dest)
	}
	return ErrNeedPassword
}

// ExtractBackup 解出备份里的 memory.db：加密备份需提供口令。
func ExtractBackup(path, dest, passphrase string) error {
	encrypted, err := IsEncryptedFile(path)
	if err != nil {
		return err
	}
	if !encrypted {
		return extractDatabaseFromZip(path, dest)
	}
	if strings.TrimSpace(passphrase) == "" {
		return ErrNeedPassword
	}
	tmp := dest + ".inner.zip"
	defer os.Remove(tmp)
	if err := DecryptFile(path, tmp, passphrase); err != nil {
		return err
	}
	return extractDatabaseFromZip(tmp, dest)
}

func extractDatabaseFromZip(zipPath, dest string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return errors.New("不是有效的备份包（zip 解析失败）")
	}
	defer zr.Close()
	var entry *zip.File
	for _, f := range zr.File {
		if f.Name == "memory.db" {
			entry = f
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("备份里没有 memory.db")
	}
	// 这里可以只信头部声明的 UncompressedSize64，是因为 Go 的 archive/zip 自己会强制
	// 执行它：`checksumReader.Read` 在已读字节数超过声明值时直接返回 ErrFormat，
	// 所以「把声明值伪造成很小、实际解出很多」的攻击拿不到超出声明值的字节。
	//
	// 但这个保证来自标准库而不是本函数：一旦有人把这里换成别的 zip 读取方式
	// （或者标准库放宽了校验），这道检查就只剩「快速失败」的作用，挡不住炸弹。
	// `extract_internal_test.go` 用伪造头部的包把这条依赖钉住。
	if entry.UncompressedSize64 > 512<<20 {
		return fmt.Errorf("备份内 memory.db 解压后过大，已拒绝（防解压炸弹）")
	}
	rc, err := entry.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		_ = out.Close()
		_ = os.Remove(dest)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dest)
		return err
	}
	if err := store.CheckFile(dest); err != nil {
		_ = os.Remove(dest)
		return fmt.Errorf("备份数据库校验失败: %w", err)
	}
	return nil
}

// Prune 只保留最近 keep 份自动备份，返回删除数量。
func Prune(dir, prefix string, keep int) (int, error) {
	if keep <= 0 {
		keep = 7
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	names := make([]string, 0)
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasPrefix(n, prefix) {
			continue
		}
		if !strings.HasSuffix(n, ".zip") && !strings.HasSuffix(n, EncryptedExt) {
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)
	remove := len(names) - keep
	if remove <= 0 {
		return 0, nil
	}
	removed := 0
	for _, name := range names[:remove] {
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			removed++
		}
	}
	return removed, nil
}

// ExportMarkdown 把记忆库导出成一份 Markdown 文本。
func ExportMarkdown(db *sql.DB, now time.Time) (string, error) {
	if db == nil {
		return "", fmt.Errorf("数据库未打开")
	}
	rows, err := db.Query(`SELECT id, type, title, COALESCE(summary,''), COALESCE(content,''),
		importance, COALESCE(created_at,'') FROM node
		WHERE status='active' AND type!='day' ORDER BY created_at, id`)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	type row struct {
		id                  int64
		typ, title, summary string
		content             string
		importance          float64
		created             string
	}
	var nodes []row
	for rows.Next() {
		var n row
		if err := rows.Scan(&n.id, &n.typ, &n.title, &n.summary, &n.content, &n.importance, &n.created); err != nil {
			return "", err
		}
		nodes = append(nodes, n)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# AI 记忆库导出（%s）\n\n共 %d 条活跃记忆。\n\n", now.Format("2006-01-02"), len(nodes))
	for _, n := range nodes {
		fmt.Fprintf(&b, "## [#%d] %s\n\n", n.id, n.title)
		fmt.Fprintf(&b, "- 类型：%s\n- 重要度：%.2f\n- 创建：%s\n\n", n.typ, n.importance, n.created)
		body := strings.TrimSpace(n.content)
		if body == "" {
			body = strings.TrimSpace(n.summary)
		}
		if body != "" {
			b.WriteString(body)
			b.WriteString("\n\n")
		}
	}
	return b.String(), nil
}
