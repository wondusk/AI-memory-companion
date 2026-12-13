//go:build sqlcipher

package store

// 加密构建：使用 SQLCipher 驱动（需 CGO + SQLCipher 库）。
//
// 构建前置条件（在具备 C 工具链的机器上）：
//   set CGO_ENABLED=1
//   go get github.com/mutecomm/go-sqlcipher/v4
//   go build -tags sqlcipher ./...
// 运行前置条件：设置环境变量 AMC_DB_KEY（32 字节口令/密钥，或用 DPAPI 保护的种子）。
// 未设置密钥时会退化为明文以便首次迁移（生产必须配置）。

import (
	"net/url"
	"os"
	"strings"

	_ "github.com/mutecomm/go-sqlcipher/v4"
)

const sqlDriverName = "sqlite3"

// sqlcipherDSN 在 DSN 上追加 SQLCipher 的 key/pragma，实现整库加密。
func sqlcipherDSN(path, dsn string) string {
	key := strings.TrimSpace(os.Getenv("AMC_DB_KEY"))
	if key == "" {
		return dsn // 未配密钥：退化明文（应确保生产环境已设置）
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep +
		"_pragma_key=" + url.QueryEscape(key) +
		"&_pragma_cipher_page_size=4096" +
		"&_pragma_kdf_iter=256000"
}
