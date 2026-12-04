package qqdb

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DBPaths 描述探测到的 NTQQ 数据目录。
type DBPaths struct {
	Account  string `json:"account"` // 账号目录名（QQ 号，如 728519549）
	DataRoot string `json:"data_root"`
	DBDir    string `json:"db_dir"`
	Found    bool   `json:"found"`
	Detail   string `json:"detail"`
}

// DetectDBDir 探测 NTQQ 数据库目录；override 为空时从常见位置找含 nt_msg.db 的 nt_db。
func DetectDBDir(override string) DBPaths {
	for _, cand := range locateCandidates(override) {
		if _, err := os.Stat(cand); err != nil {
			continue
		}
		if dir, acc, ok := findNTDB(cand); ok {
			return DBPaths{Account: acc, DataRoot: cand, DBDir: dir, Found: true, Detail: "已找到 nt_msg.db"}
		}
	}
	return DBPaths{Found: false, Detail: "未找到 QQ 数据目录；可在界面手动指定 Tencent Files 路径"}
}

func locateCandidates(override string) []string {
	var out []string
	if s := strings.TrimSpace(override); s != "" {
		out = append(out, s)
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, "Documents", "Tencent Files"))
	}
	// NTQQ 偶尔装在非系统盘。
	out = append(out, `D:\Tencent Files`, `E:\Tencent Files`, `D:\Documents\Tencent Files`)
	return out
}

// findNTDB 在 root 下找含 nt_msg.db 的 nt_db 目录（通常是 <root>/<QQ号>/nt_qq/nt_db）。
// 多个账号时选最近修改的那个（最可能是当前登录账号）。
func findNTDB(root string) (dbDir, account string, ok bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", "", false
	}
	var bestPath, bestAcct string
	var bestMod int64
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		cand := filepath.Join(root, e.Name(), "nt_qq", "nt_db", "nt_msg.db")
		if info, statErr := os.Stat(cand); statErr == nil {
			if mod := info.ModTime().UnixNano(); mod > bestMod {
				bestMod, bestPath, bestAcct = mod, cand, e.Name()
			}
		}
	}
	if bestPath != "" {
		return filepath.Dir(bestPath), bestAcct, true
	}
	// override 本身就是 nt_db。
	if fileExists(filepath.Join(root, "nt_msg.db")) {
		return root, "", true
	}
	return "", "", false
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// tableExists 判断解密库中是否存在某表。
func tableExists(db *sql.DB, name string) bool {
	var one int
	err := db.QueryRow(`SELECT 1 FROM sqlite_master WHERE type='table' AND name=? LIMIT 1`, name).Scan(&one)
	return err == nil
}

// quoteIdent 给纯数字/特殊列名加方括号（QQ 列名是数字，必须方括号）。
func quoteIdent(name string) string {
	return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
}

var errNoMsgTable = errors.New("没有找到 QQ 消息表（nt_msg.db 可能未完全解密）")

func ensureMsgTables(db *sql.DB) error {
	if tableExists(db, "c2c_msg_table") || tableExists(db, "group_msg_table") || tableExists(db, "discuss_msg_table") {
		return nil
	}
	return errNoMsgTable
}

func fmtTableMissing() error {
	return fmt.Errorf("%w", errNoMsgTable)
}
