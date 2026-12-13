//go:build !sqlcipher

package store

// 默认构建：使用纯 Go 的 modernc.org/sqlite（无需 CGO，跨平台可编译）。
// 数据库以明文落盘；如需静态加密，请用 `-tags sqlcipher` 构建（见 driver_sqlcipher.go）。

import _ "modernc.org/sqlite"

const sqlDriverName = "sqlite"

// sqlcipherDSN 在默认（未加密）构建下原样返回 DSN。
func sqlcipherDSN(path, dsn string) string { return dsn }
