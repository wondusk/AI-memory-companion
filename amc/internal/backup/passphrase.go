package backup

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"amc/internal/secret"
)

// 备份口令的本地存放。
//
// 为什么单独一个文件、而不是复用 API Key 那份（data/secret.bin）：那份 DPAPI 密文绑死
// 「本机 + 当前 Windows 用户」，拷到别的机器解不开，拿它加密备份等于把备份废掉。
// 备份口令本身必须是**可移植**的——用户拿着口令就能在任意机器上恢复；
// DPAPI 只保护「本机这份口令副本」不被同一台机器上的其它用户/进程直接读走。
//
// 备份包（zip / .amcbackup）**不包含**这个文件：把口令和它加密的东西放在一起没有意义。

const passphraseFileName = "backup_key.bin"

// 口令长度上下限（按字符计）。下限挡弱口令，上限避免把任意大的输入塞进 DPAPI 与 Argon2id。
const (
	minPassphraseLen = 8
	maxPassphraseLen = 256
)

// PassphrasePath 返回备份口令文件路径。
func PassphrasePath(root string) string {
	return filepath.Join(root, "data", passphraseFileName)
}

// ValidatePassphrase 校验口令：去空白后 8~256 个字符。
func ValidatePassphrase(passphrase string) error {
	p := strings.TrimSpace(passphrase)
	if p == "" {
		return errors.New("备份口令不能为空")
	}
	n := utf8.RuneCountInString(p)
	if n < minPassphraseLen {
		return fmt.Errorf("备份口令至少 %d 个字符（当前 %d 个）", minPassphraseLen, n)
	}
	if n > maxPassphraseLen {
		return fmt.Errorf("备份口令最长 %d 个字符（当前 %d 个）", maxPassphraseLen, n)
	}
	return nil
}

// SetPassphrase 校验口令并用 DPAPI 保护后落盘，写入后立即回读比对——
// DPAPI 不可用或回读不一致时撤销本次写入，绝不留下一个「看起来配好了、其实解不开」的文件。
func SetPassphrase(root, passphrase string) error {
	if err := ValidatePassphrase(passphrase); err != nil {
		return err
	}
	p := strings.TrimSpace(passphrase)
	path := PassphrasePath(root)
	if err := secret.Save(path, p); err != nil {
		return fmt.Errorf("保存备份口令失败：%w", err)
	}
	got, ok, err := secret.Load(path)
	if err != nil || !ok || got != p {
		_ = secret.Remove(path)
		return errors.New("备份口令回读校验失败，已撤销本次写入")
	}
	return nil
}

// LoadPassphrase 读取备份口令；未配置返回 ("", false, nil)。
// 文件存在但解不开（换了 Windows 用户/机器）时返回错误——调用方必须据此中止，
// 不能静默降级成明文备份。
func LoadPassphrase(root string) (string, bool, error) {
	p, ok, err := secret.Load(PassphrasePath(root))
	if err != nil {
		return "", false, err
	}
	if !ok || strings.TrimSpace(p) == "" {
		return "", false, nil
	}
	return p, true, nil
}

// ClearPassphrase 删除备份口令；此后自动备份回到明文 zip。
func ClearPassphrase(root string) error {
	return secret.Remove(PassphrasePath(root))
}

// AutoBackup 是自动备份的统一入口：
//   - 已配置备份口令 → 加密的 .amcbackup；
//   - 未配置 → 明文 zip（与历史行为一致，但不含 DPAPI 保护下的 API Key）；
//   - 口令文件存在却解不开 → 直接报错，**不生成任何备份**。
//
// 最后一条是刻意的：用户勾选了「自动备份也加密」之后，静默降级成明文备份等于
// 在他不知情的情况下把记忆库摊在磁盘上；而完全停止备份的风险由调用方在日志与
// 状态接口里显式暴露，让用户去重新配置口令。
func AutoBackup(db *sql.DB, root, dbPath string) (Result, error) {
	pass, ok, err := LoadPassphrase(root)
	if err != nil {
		return Result{}, fmt.Errorf("读取备份口令失败，已停止本次自动备份（避免静默降级为明文）：%w", err)
	}
	if !ok {
		return CreateAuto(db, root, dbPath)
	}
	return CreateAutoEncrypted(db, root, dbPath, pass)
}
