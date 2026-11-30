package main

import (
	"database/sql"

	"amc/internal/demo"
)

// seedDemo 兼容旧入口，实际逻辑在 internal/demo。
func seedDemo(db *sql.DB) (int, error) {
	return demo.Seed(db)
}