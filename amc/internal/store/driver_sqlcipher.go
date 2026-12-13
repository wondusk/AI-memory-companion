//go:build sqlcipher

package store

// 加密构建：使用 SQLCipher 驱动（需 CGO + SQLCipher 库）。
//
// 构建前置条件（在具备 C 工具链的机器上）：
//   set CGO_ENABLED=1
//   go build -tags sqlcipher ./...
// 运行前置条件：设置环境变量 AMC_DB_KEY（32 字节口令/密钥，或用 DPAPI 保护的种子）。
// 未设置密钥时会退化为明文以便首次迁移（生产必须配置），并**每次连接都打警告**。

import (
	"net/url"
	"os"
	"strings"

	_ "github.com/mutecomm/go-sqlcipher/v4"

	"amc/internal/logging"
)

const sqlDriverName = "sqlite3"

// dsnPragmas 返回本驱动能识别的 per-connection pragma 写法。
//
// go-sqlcipher 是 mattn/go-sqlite3 的分支，只认 `_foreign_keys` / `_busy_timeout`
// 这一套参数名；`Connect` 里原来写的 modernc 写法（`_pragma=foreign_keys(1)`）在这里
// 会被**静默忽略**——加密构建因此既没开外键（级联删除失效）也没有 busy_timeout
// （并发访问直接报 database is locked）。两个参数名必须按驱动分开写。
func dsnPragmas() string {
	return "_foreign_keys=1&_busy_timeout=5000"
}

// sqlcipherDSN 在 DSN 上追加 SQLCipher 的 key/pragma，实现整库加密。
func sqlcipherDSN(path, dsn string) string {
	key := strings.TrimSpace(os.Getenv("AMC_DB_KEY"))
	if key == "" {
		// 未配密钥：退化明文（应确保生产环境已设置）。
		//
		// 这里不能默默退化：用户按「加密构建」编译、却忘了设 AMC_DB_KEY，得到的
		// 是一份**明文库**，而他以为自己做了静态加密。每次连接都警告一次。
		logging.Warn("以 sqlcipher 构建但未设置 AMC_DB_KEY：数据库将以明文打开（仅用于首次迁移，生产必须配置密钥）")
		return dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	// 注意：不再写 `_pragma_kdf_iter=256000`——go-sqlcipher v4.4.2 的 DSN 解析里
	// 没有这个参数，写了会被静默忽略，留下「已加固 KDF」的假象。SQLCipher 4 的
	// 默认值本身就是 256000 次 PBKDF2，所以行为没有变差；等驱动支持后再显式设置。
	return dsn + sep +
		"_pragma_key=" + url.QueryEscape(key) +
		"&_pragma_cipher_page_size=4096"
}
