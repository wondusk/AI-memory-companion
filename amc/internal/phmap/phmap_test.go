package phmap

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "phmap.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE placeholder_map (
	    placeholder TEXT PRIMARY KEY,
	    real_value  TEXT NOT NULL UNIQUE,
	    kind        TEXT NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func rawValue(t *testing.T, db *sql.DB, ph string) string {
	t.Helper()
	var v string
	if err := db.QueryRow("SELECT real_value FROM placeholder_map WHERE placeholder=?", ph).Scan(&v); err != nil {
		t.Fatalf("读取 %s 失败: %v", ph, err)
	}
	return v
}

// TestSaveSealsRealValue 真实值必须以密文落库，且能原样读回。
func TestSaveSealsRealValue(t *testing.T) {
	db := openTestDB(t)
	if err := Save(db, map[string]string{"[人物1]": "张三", "[手机1]": "13812345678"}); err != nil {
		t.Fatal(err)
	}
	for _, ph := range []string{"[人物1]", "[手机1]"} {
		stored := rawValue(t, db, ph)
		if !Sealed(stored) {
			t.Fatalf("%s 应以密文存储，实际 %q", ph, stored)
		}
		if strings.Contains(stored, "张三") || strings.Contains(stored, "13812345678") {
			t.Fatalf("%s 的密文里出现了明文：%q", ph, stored)
		}
	}
	m, persons, err := Load(db)
	if err != nil {
		t.Fatal(err)
	}
	if m["[人物1]"] != "张三" || m["[手机1]"] != "13812345678" {
		t.Fatalf("解密后映射不对：%+v", m)
	}
	if len(persons) != 1 || persons[0] != "张三" {
		t.Fatalf("人名列表不对：%+v", persons)
	}
}

// TestSaveDeduplicatesByRealValue 同一真实值只能占一个占位符。
//
// 旧实现靠 UNIQUE(real_value) + INSERT OR IGNORE 保证；密文带随机 IV，
// 同一明文每次加密结果不同，UNIQUE 不再等价，必须由 Save 自己比对。
func TestSaveDeduplicatesByRealValue(t *testing.T) {
	db := openTestDB(t)
	if err := Save(db, map[string]string{"[手机1]": "13812345678"}); err != nil {
		t.Fatal(err)
	}
	if err := Save(db, map[string]string{"[手机2]": "13812345678"}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM placeholder_map").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("同一真实值应只占一个占位符，实际行数 %d", n)
	}
	m, _, err := Load(db)
	if err != nil {
		t.Fatal(err)
	}
	if m["[手机1]"] != "13812345678" {
		t.Fatalf("原占位符应保留：%+v", m)
	}
}

// TestLoadReadsLegacyPlaintext 旧库的明文行仍可读（迁移失败时不能把功能打死）。
func TestLoadReadsLegacyPlaintext(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物1]', '张三', 'person')"); err != nil {
		t.Fatal(err)
	}
	m, persons, err := Load(db)
	if err != nil {
		t.Fatal(err)
	}
	if m["[人物1]"] != "张三" || len(persons) != 1 {
		t.Fatalf("明文旧行应可读：%+v / %+v", m, persons)
	}
}

// TestMigrateRewritesPlaintext 迁移把明文改写成密文，且幂等。
func TestMigrateRewritesPlaintext(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物1]', '张三', 'person')"); err != nil {
		t.Fatal(err)
	}
	n, err := Migrate(db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应改写 1 行，实际 %d", n)
	}
	if !Sealed(rawValue(t, db, "[人物1]")) {
		t.Fatal("迁移后应变成密文")
	}
	m, _, err := Load(db)
	if err != nil {
		t.Fatal(err)
	}
	if m["[人物1]"] != "张三" {
		t.Fatalf("迁移后应仍能读回：%+v", m)
	}
	if n, err := Migrate(db); err != nil || n != 0 {
		t.Fatalf("重复迁移应无改动，实际 n=%d err=%v", n, err)
	}
}

// TestLoadSkipsUndecryptableRows 解不开的行跳过并继续（换机器恢复备份的情形）：
// 宁可这些占位符还原不出真实值，也不能让整张表读不出来。
func TestLoadSkipsUndecryptableRows(t *testing.T) {
	db := openTestDB(t)
	if err := Save(db, map[string]string{"[人物1]": "张三"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		"INSERT INTO placeholder_map(placeholder, real_value, kind) VALUES ('[人物2]', ?, 'person')",
		"amcv1:bm90LWEtcmVhbC1kcGFwaS1ibG9i"); err != nil {
		t.Fatal(err)
	}
	m, persons, err := Load(db)
	if err != nil {
		t.Fatalf("解不开的行不应让整表失败: %v", err)
	}
	if m["[人物1]"] != "张三" {
		t.Fatalf("可解的行必须保留：%+v", m)
	}
	if _, ok := m["[人物2]"]; ok {
		t.Fatalf("解不开的行必须跳过：%+v", m)
	}
	if len(persons) != 1 {
		t.Fatalf("人名列表应只含可解的行：%+v", persons)
	}
}

// TestOnlyPhmapTouchesPlaceholderMap 门禁：除 phmap 自己的读写、scheduler 的按占位符
// 清理、store 的建表之外，任何包都不得直接 SQL 访问 placeholder_map——
// 绕过 phmap 就等于把明文真实值写回库里。
func TestOnlyPhmapTouchesPlaceholderMap(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := map[string]bool{
		filepath.Join("internal", "phmap", "phmap.go"):         true,
		filepath.Join("internal", "scheduler", "scheduler.go"): true, // DELETE ... WHERE placeholder=?
		filepath.Join("internal", "store", "store.go"):         true, // CREATE TABLE
	}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == "frontend" || name == "node_modules" || name == "build" || name == "models" || name == "third_party" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if allowed[rel] {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			if !strings.Contains(line, "placeholder_map") {
				continue
			}
			upper := strings.ToUpper(strings.TrimSpace(line))
			if strings.HasPrefix(upper, "//") || strings.HasPrefix(upper, "*") {
				continue // 注释
			}
			t.Fatalf("%s:%d 直接访问 placeholder_map（必须走 phmap）：%s", rel, i+1, strings.TrimSpace(line))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
