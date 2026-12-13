// Package phmap 统一 placeholder_map 的读写：真实值（姓名/手机/邮箱/证件号）
// 一律以 Windows DPAPI 密文落盘，库里不再留明文。
//
// 背景：`placeholder_map.real_value` 是脱敏的**逆向表**——`[人物1]` 对应「张三」。
// 它必须留着，否则同一个真实值在不同入口会拿到不同编号，模型与库里的记忆对不上。
// 但它同时是全库唯一一处**故意保存明文 PII** 的地方：库是明文 SQLite（`data/memory.db`），
// 任何拿到库文件的人（或被同步盘/备份带走的副本）都能直接读出全部真实姓名与手机号。
//
// 做法：写入时 `secret.Protect`（DPAPI，当前用户作用域），存储格式 `amcv1:<base64>`；
// 读取时解密，解不开的行跳过并告警（换机器/换用户恢复备份后，这些占位符无法还原真实值，
// 文本保持脱敏状态——安全方向上的失败）。
//
// 两个必须注意的点：
//   - `real_value` 上的 UNIQUE 索引原来承担「同一真实值不占两个占位符」的职责。密文带随机
//     IV，同一明文每次加密结果不同，**UNIQUE 不再等价于「真实值不重复」**，所以 Save 在
//     事务里先把已有真实值解密成集合做去重，行为与旧实现一致。
//   - 写入失败一律返回错误，绝不退回明文。
package phmap

import (
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"

	"amc/internal/logging"
	"amc/internal/privacy"
	"amc/internal/secret"
)

// sealPrefix 标记已加密的存储值；不以它开头的按旧库明文处理（兼容 + 迁移）。
const sealPrefix = "amcv1:"

// Sealed 判断存储值是否已是密文。
func Sealed(stored string) bool { return strings.HasPrefix(stored, sealPrefix) }

func seal(plain string) (string, error) {
	if plain == "" {
		return "", fmt.Errorf("phmap: 真实值为空")
	}
	cipher, err := secret.Protect([]byte(plain))
	if err != nil {
		return "", fmt.Errorf("phmap: 加密失败: %w", err)
	}
	return sealPrefix + base64.StdEncoding.EncodeToString(cipher), nil
}

func unseal(stored string) (string, error) {
	if !Sealed(stored) {
		return stored, nil // 旧库明文行：仍可读，等 Migrate 改写
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, sealPrefix))
	if err != nil {
		return "", fmt.Errorf("phmap: 密文格式错误: %w", err)
	}
	plain, err := secret.Unprotect(raw)
	if err != nil {
		return "", fmt.Errorf("phmap: 解密失败: %w", err)
	}
	return string(plain), nil
}

// queryer 抽象 *sql.DB 与 *sql.Tx 的公共查询能力。
type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func loadRows(q queryer, withKind bool) (map[string]string, []string, error) {
	cols := "placeholder, real_value"
	if withKind {
		cols += ", kind"
	}
	rows, err := q.Query("SELECT " + cols + " FROM placeholder_map")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	existing := map[string]string{}
	var persons []string
	broken := 0
	for rows.Next() {
		var ph, stored, kind string
		if withKind {
			err = rows.Scan(&ph, &stored, &kind)
		} else {
			err = rows.Scan(&ph, &stored)
		}
		if err != nil {
			return nil, nil, err
		}
		real, err := unseal(stored)
		if err != nil {
			broken++
			continue
		}
		if real == "" {
			continue
		}
		existing[ph] = real
		if withKind && kind == "person" {
			persons = append(persons, real)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if broken > 0 {
		logging.Warn("placeholder_map 有 %d 行无法解密（多为换机器/换用户后恢复的备份）：对应占位符暂时还原不出真实值，正文保持脱敏", broken)
	}
	return existing, persons, nil
}

// Load 返回占位符→真实值映射与已登记的人名（供 privacy.Mask 复用）。
func Load(db *sql.DB) (map[string]string, []string, error) {
	if db == nil {
		return nil, nil, fmt.Errorf("phmap: 数据库未打开")
	}
	return loadRows(db, true)
}

// LoadAll 只返回映射（不需要 kind 的调用点用这个）。
func LoadAll(db *sql.DB) (map[string]string, error) {
	if db == nil {
		return nil, fmt.Errorf("phmap: 数据库未打开")
	}
	m, _, err := loadRows(db, false)
	return m, err
}

// Persons 只返回已登记的人名。
func Persons(db *sql.DB) ([]string, error) {
	if db == nil {
		return nil, fmt.Errorf("phmap: 数据库未打开")
	}
	_, persons, err := loadRows(db, true)
	return persons, err
}

// Save 批量写入占位符映射；真实值加密后落库。
//
// 去重：同一真实值只允许占一个占位符（沿用旧 UNIQUE(real_value) + INSERT OR IGNORE
// 的语义；密文不可比，所以改成事务内解密比对）。
func Save(db *sql.DB, mapping map[string]string) error {
	if len(mapping) == 0 {
		return nil
	}
	if db == nil {
		return fmt.Errorf("phmap: 数据库未打开")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	existing, _, err := loadRows(tx, false)
	if err != nil {
		return err
	}
	known := make(map[string]struct{}, len(existing))
	for _, real := range existing {
		known[real] = struct{}{}
	}
	for ph, real := range mapping {
		if real == "" {
			continue
		}
		if _, dup := known[real]; dup {
			continue
		}
		sealed, err := seal(real)
		if err != nil {
			return err // 宁可整体失败，也不退回明文
		}
		if _, err := tx.Exec(
			"INSERT OR IGNORE INTO placeholder_map(placeholder, real_value, kind) VALUES (?, ?, ?)",
			ph, sealed, privacy.KindOf(ph)); err != nil {
			return err
		}
		known[real] = struct{}{}
	}
	return tx.Commit()
}

// Migrate 把仍以明文存放的 real_value 改写成密文，返回改写行数。
//
// 在 store.InitDB 里调用：任何入口（GUI / 托盘 / CLI）打开库都会走到，不会漏。
// 失败只返回错误，由调用方记日志——读路径对明文行是兼容的，迁移失败不影响启动。
func Migrate(db *sql.DB) (int, error) {
	if db == nil {
		return 0, fmt.Errorf("phmap: 数据库未打开")
	}
	rows, err := db.Query("SELECT rowid, real_value FROM placeholder_map WHERE real_value NOT LIKE ?", sealPrefix+"%")
	if err != nil {
		return 0, err
	}
	type pending struct {
		id   int64
		real string
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.real); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	done := 0
	for _, p := range todo {
		if p.real == "" {
			continue
		}
		sealed, err := seal(p.real)
		if err != nil {
			return done, err
		}
		if _, err := db.Exec("UPDATE placeholder_map SET real_value=? WHERE rowid=?", sealed, p.id); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}
