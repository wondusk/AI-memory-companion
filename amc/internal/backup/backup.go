// Package backup 负责本地备份与整库导出。
//
// 备份是一个 zip：数据库快照 + .env + settings.json + 采集排除规则，
// 方便换机器或误删后恢复；导出则是把记忆库写成一个 Markdown 文件。
package backup

import (
	"archive/zip"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Create 生成一份 zip 备份，返回文件路径。
//
// dbPath 指向 SQLite 文件（可能不在 root 下，例如 MEMORY_DB 指到别处）；
// 备份前会先做一次 WAL checkpoint，保证 zip 里的 db 是完整的。
func Create(db *sql.DB, root, dbPath string) (string, error) {
	if db == nil {
		return "", fmt.Errorf("数据库未打开")
	}
	// 尽量把 WAL 里的内容落到主库文件；失败也不影响后续复制
	_, _ = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")

	dir := filepath.Join(root, "data", "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := "amc-backup-" + time.Now().Format("20060102-150405") + ".zip"
	path := filepath.Join(dir, name)

	f, err := os.Create(path)
	if err != nil {
		return "", err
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

	if err := add(dbPath, "memory.db", true); err != nil {
		cleanup()
		return "", err
	}
	optional := []struct{ src, inner string }{
		{filepath.Join(root, ".env"), ".env"},
		{filepath.Join(root, "data", "settings.json"), "settings.json"},
		{filepath.Join(root, "data", "screen_exclusions.json"), "screen_exclusions.json"},
		{filepath.Join(root, "README.md"), "README.md"},
	}
	for _, item := range optional {
		if err := add(item.src, item.inner, false); err != nil {
			cleanup()
			return "", err
		}
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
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
