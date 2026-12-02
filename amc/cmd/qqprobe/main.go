// Command qqprobe 一次性探测 QQ NTQQ 数据库结构（仅用于开发验证）。
package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("用法: qqprobe <nt_db 目录>")
		os.Exit(1)
	}
	dir := os.Args[1]
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Println("读目录失败:", err)
		os.Exit(1)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if filepath.Ext(e.Name()) != ".db" {
			continue
		}
		probe(filepath.Join(dir, e.Name()))
	}
}

func probe(path string) {
	name := filepath.Base(path)
	dsn := "file:" + path + "?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		fmt.Printf("[%-28s] 打开失败: %v\n", name, err)
		return
	}
	defer db.Close()
	if err := db.Ping(); err != nil {
		fmt.Printf("[%-28s] 加密/不可读: %v\n", name, err)
		return
	}
	// 列出表
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type IN ('table','view') ORDER BY name LIMIT 8")
	if err != nil {
		fmt.Printf("[%-28s] 可读但列表失败: %v\n", name, err)
		return
	}
	defer rows.Close()
	var tb []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tb = append(tb, n)
	}
	fmt.Printf("[%-28s] 明文可读, 表: %v\n", name, tb)
}

