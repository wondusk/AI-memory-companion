// Package store 提供 SQLite 存储层：schema v11、连接与幂等迁移。
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"amc/internal/config"
	"amc/internal/logging"
	"amc/internal/phmap"
	"amc/internal/securefs"
)

// SchemaVersion 是历史基线（Python 早期版本曾用 v2）；现仅作兼容标记，迁移不再依赖它。
const SchemaVersion = 2

// LatestSchemaVersion 是 Go 版迁移后的当前版本。InitDB 每次幂等 ensure 到该版本，
// 不按 schema_meta.version 跳过，因此可安全打开任何来源（含被别的实现打过高版本号）的旧库。
const LatestSchemaVersion = 11

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS segment (
	    id          INTEGER PRIMARY KEY AUTOINCREMENT,
	    ts_start    TEXT NOT NULL,
	    ts_end      TEXT NOT NULL,
	    text_masked TEXT NOT NULL,
	    source      TEXT NOT NULL DEFAULT 'manual',
	    processed   INTEGER NOT NULL DEFAULT 0 CHECK (processed IN (0, 1)),
	    document_id INTEGER,
	    chat_origin TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS idx_segment_processed ON segment(processed)`,
	`CREATE INDEX IF NOT EXISTS idx_segment_pending ON segment(processed, document_id, ts_start)`,
	`CREATE TABLE IF NOT EXISTS daily_summary (
	    date     TEXT PRIMARY KEY,
	    summary  TEXT NOT NULL DEFAULT '',
	    topics   TEXT NOT NULL DEFAULT '[]',
	    node_ids TEXT NOT NULL DEFAULT '[]'
	)`,
	`CREATE TABLE IF NOT EXISTS node (
	    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	    type               TEXT NOT NULL CHECK (type IN ('fact','event','person','concept','todo','day')),
	    title              TEXT NOT NULL,
	    content            TEXT NOT NULL,
	    summary            TEXT NOT NULL DEFAULT '',
	    importance         REAL NOT NULL DEFAULT 0.5 CHECK (importance >= 0 AND importance <= 1),
	    status             TEXT NOT NULL DEFAULT 'active'
	                       CHECK (status IN ('active','archived','superseded')),
	    source_segment_ids TEXT NOT NULL DEFAULT '[]',
	    document_id        INTEGER,
	    part_index         INTEGER,
	    embedding          BLOB,
	    embedding_model    TEXT NOT NULL DEFAULT '',
	    created_at         TEXT NOT NULL,
	    updated_at         TEXT NOT NULL,
	    step               INTEGER NOT NULL DEFAULT 0 CHECK (step >= 0),
	    interval_days      INTEGER NOT NULL DEFAULT 1 CHECK (interval_days >= 1),
	    due_at             TEXT,
	    last_reviewed_at   TEXT,
	    reps               INTEGER NOT NULL DEFAULT 0,
	    lapses             INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_node_due ON node(status, due_at)`,
	`CREATE INDEX IF NOT EXISTS idx_node_active_type ON node(status, type)`,
	`CREATE INDEX IF NOT EXISTS idx_node_type ON node(type)`,
	`CREATE TABLE IF NOT EXISTS edge (
	    src        INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
	    dst        INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
	    relation   TEXT NOT NULL CHECK (relation IN ('related','part_of','causes','same_as')),
	    weight     REAL NOT NULL DEFAULT 1.0,
	    created_at TEXT NOT NULL,
	    PRIMARY KEY (src, dst, relation)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_edge_dst ON edge(dst)`,
	`CREATE TABLE IF NOT EXISTS review_log (
	    id          INTEGER PRIMARY KEY AUTOINCREMENT,
	    node_id     INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
	    ts          TEXT NOT NULL,
	    card_type   TEXT NOT NULL,
	    feedback    TEXT NOT NULL CHECK (feedback IN ('remembered','fuzzy','forgot')),
	    step_before INTEGER NOT NULL,
	    step_after  INTEGER NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_review_log_node ON review_log(node_id)`,
	`CREATE TABLE IF NOT EXISTS daily_card (
	    review_date  TEXT NOT NULL,
	    node_id      INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
	    card_type    TEXT NOT NULL,
	    question     TEXT NOT NULL,
	    answer       TEXT NOT NULL,
	    step         INTEGER NOT NULL,
	    content_hash TEXT NOT NULL,
	    source       TEXT NOT NULL DEFAULT 'llm'
	                 CHECK (source IN ('llm', 'local')),
	    created_at   TEXT NOT NULL,
	    PRIMARY KEY (review_date, node_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_daily_card_date ON daily_card(review_date)`,
	`CREATE TABLE IF NOT EXISTS placeholder_map (
	    placeholder TEXT PRIMARY KEY,
	    real_value  TEXT NOT NULL UNIQUE,
	    kind        TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS consolidation_report (
	    date        TEXT PRIMARY KEY,
	    report_json TEXT NOT NULL,
	    created_at  TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS document (
	    id            INTEGER PRIMARY KEY AUTOINCREMENT,
	    sha256        TEXT NOT NULL UNIQUE,
	    path          TEXT NOT NULL DEFAULT '',
	    title         TEXT NOT NULL DEFAULT '',
	    date          TEXT NOT NULL DEFAULT '',
	    chars         INTEGER NOT NULL DEFAULT 0,
	    overview      TEXT NOT NULL DEFAULT '',
	    part_count    INTEGER NOT NULL DEFAULT 0,
	    sections_json TEXT NOT NULL DEFAULT '[]',
	    parts_json    TEXT NOT NULL DEFAULT '[]',
	    status        TEXT NOT NULL DEFAULT 'pending'
	                  CHECK (status IN ('pending','processed')),
	    archived      INTEGER NOT NULL DEFAULT 0,
	    attempts      INTEGER NOT NULL DEFAULT 0,
	    last_error    TEXT NOT NULL DEFAULT '',
	    report_json   TEXT NOT NULL DEFAULT '',
	    created_at    TEXT NOT NULL,
	    processed_at  TEXT
	)`,
	`CREATE INDEX IF NOT EXISTS idx_document_status ON document(status)`,
	`CREATE TABLE IF NOT EXISTS app_lock (
	    name   TEXT PRIMARY KEY,
	    holder TEXT NOT NULL,
	    at     TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS node_history (
	    id          INTEGER PRIMARY KEY AUTOINCREMENT,
	    node_id     INTEGER NOT NULL,
	    action      TEXT NOT NULL,
	    before_json TEXT NOT NULL,
	    created_at  TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_node_history_node ON node_history(node_id)`,
	`CREATE TABLE IF NOT EXISTS schema_meta (
	    key   TEXT PRIMARY KEY,
	    value TEXT NOT NULL
	)`,
}

// PruneEphemeral 清理无长期保留价值的运行时表，防止无限增长：
//   - node_history：保留 30 天（撤销/审计用途）；
//   - app_lock：保留 1 天（陈旧锁由 nightly 的 TTL 负责业务侧回收，这里兜底）。
func PruneEphemeral(db *sql.DB, now time.Time) {
	_, _ = db.Exec("DELETE FROM node_history WHERE created_at < ?", now.AddDate(0, 0, -30).Format(time.RFC3339))
	_, _ = db.Exec("DELETE FROM app_lock WHERE at < ?", now.AddDate(0, 0, -1).Format(time.RFC3339))
}

// Connect 打开数据库、设置 pragma 并执行幂等初始化。
func Connect(path string) (*sql.DB, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// 只加固应用自己的目录。MEMORY_DB 可以指向任意位置（用户把库放在 Documents、
	// 甚至放在某个同步盘里），那时 LockDownDir 会把那个无关目录的继承权限整个拆掉，
	// 顺带把用户已有的其他文件也一起收紧——破坏性远大于收益，所以这里只记警告。
	if securefs.IsUnder(config.RootDir(), dir) {
		securefs.LockDownDir(dir)
	} else {
		logging.Warn("数据库不在应用目录内（%s），跳过目录权限收紧；请自行确认该目录的访问控制", dir)
	}
	// busy_timeout / foreign_keys 必须对每个连接生效，写在 DSN 里。
	// 具体写法由驱动决定（modernc 用 `_pragma=xxx(n)`，go-sqlcipher 用 `_foreign_keys=1`），
	// 见各 driver_*.go 的 dsnPragmas——写成对方不认识的参数会被**静默忽略**。
	dsn := "file:" + filepath.ToSlash(path) + "?" + dsnPragmas()
	db, err := sql.Open(sqlDriverName, sqlcipherDSN(path, dsn))
	if err != nil {
		return nil, err
	}
	// WAL 下读写可以并发：少量连接即可避免夜间整合阻塞界面查询。
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	if _, err := db.Exec("PRAGMA journal_mode = WAL"); err != nil {
		db.Close()
		return nil, fmt.Errorf("PRAGMA journal_mode = WAL: %w", err)
	}
	if err := InitDB(db); err != nil {
		db.Close()
		return nil, err
	}
	PruneEphemeral(db, time.Now())
	return db, nil
}

// InitDB 创建基线表并幂等 ensure 到 LatestSchemaVersion，可安全打开任何来源的旧库。
func InitDB(db *sql.DB) error {
	for _, stmt := range schemaStatements {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("执行 schema 失败: %w", err)
		}
	}
	// 所有迁移都是幂等 DDL（CREATE ... IF NOT EXISTS / addColumnIfMissing）。
	// 这里不再依据 schema_meta.version 跳过：库可能被其他实现（如 Python schema v3）
	// 打过更高的版本号却缺少 Go 需要的列，按数字跳过会漏建（如 document.archived）。
	// 每次启动都幂等 ensure 一遍，任何来源的旧库都能补齐到 v11。
	steps := []func(*sql.DB) error{
		migrateV1ToV2,
		migrateV2ToV3,
		func(d *sql.DB) error {
			return addColumnIfMissing(d, "node", "embedding_model", "TEXT NOT NULL DEFAULT ''")
		},
		func(d *sql.DB) error {
			for _, stmt := range []string{
				`CREATE TABLE IF NOT EXISTS llm_usage (
				    id            INTEGER PRIMARY KEY AUTOINCREMENT,
				    date          TEXT NOT NULL,
				    task          TEXT NOT NULL,
				    model         TEXT NOT NULL DEFAULT '',
				    input_tokens  INTEGER NOT NULL DEFAULT 0,
				    output_tokens INTEGER NOT NULL DEFAULT 0,
				    calls         INTEGER NOT NULL DEFAULT 0,
				    created_at    TEXT NOT NULL
				)`,
				`CREATE INDEX IF NOT EXISTS idx_llm_usage_date ON llm_usage(date, task)`,
			} {
				if _, err := d.Exec(stmt); err != nil {
					return fmt.Errorf("llm_usage 迁移失败: %w", err)
				}
			}
			return nil
		},
		func(d *sql.DB) error {
			if _, err := d.Exec(`CREATE INDEX IF NOT EXISTS idx_node_embedding ON node(status, type, embedding_model)`); err != nil {
				return fmt.Errorf("embedding 索引迁移失败: %w", err)
			}
			return nil
		},
		migrateV6ToV7,
		migrateV7ToV8,
		migrateV8ToV9,
		// 聊天读取：segment.chat_meta 存消息指纹，用于跨次持久去重。
		func(d *sql.DB) error {
			return addColumnIfMissing(d, "segment", "chat_meta", "TEXT NOT NULL DEFAULT ''")
		},
		// 聊天出处：segment.chat_origin 记录消息来自的会话/群名（脱敏后），供节点溯源。
		func(d *sql.DB) error {
			return addColumnIfMissing(d, "segment", "chat_origin", "TEXT NOT NULL DEFAULT ''")
		},
		// N-18：segment 的常用查询列缺索引——采集轮询按 (source,id) 倒序、
		// 聊天导入按 (source,chat_meta) 去重，此前都是全表扫。chat_meta 已在上面
		// 加列，此处补索引。
		func(d *sql.DB) error {
			// 外来旧库可能缺 source 列（Python 早期 schema），先补齐再建索引，
			// 否则 CREATE INDEX 会因 no such column 让整个 InitDB 失败、应用起不来。
			if err := addColumnIfMissing(d, "segment", "source", "TEXT NOT NULL DEFAULT 'manual'"); err != nil {
				return err
			}
			for _, stmt := range []string{
				`CREATE INDEX IF NOT EXISTS idx_segment_source_id ON segment(source, id)`,
				`CREATE INDEX IF NOT EXISTS idx_segment_chat_meta ON segment(chat_meta)`,
			} {
				if _, err := d.Exec(stmt); err != nil {
					return err
				}
			}
			return nil
		},
		migrateV9ToV10,
		migrateV10ToV11,
	}
	for _, step := range steps {
		if err := step(db); err != nil {
			return err
		}
	}
	// 数据迁移：把 placeholder_map 里仍以明文存放的真实值（姓名/手机/邮箱）改写成
	// DPAPI 密文。放在 InitDB 而不是某个入口里，是为了让 GUI / 托盘 / CLI 任何一条
	// 路径打开库都会执行，不会因为漏接线而一直留明文。
	// 失败只告警：读路径对明文行是兼容的，不影响启动，但明文会继续留在库里。
	if n, err := phmap.Migrate(db); err != nil {
		logging.Warn("placeholder_map 明文迁移失败（%v）；真实值将继续以明文存放，请确认 DPAPI 可用", err)
	} else if n > 0 {
		logging.Info("已把 placeholder_map 中 %d 行明文真实值改写为 DPAPI 密文", n)
	}
	return writeVersion(db, LatestSchemaVersion)
}

func writeVersion(db *sql.DB, version int) error {
	_, err := db.Exec(
		`INSERT INTO schema_meta(key, value) VALUES ('version', ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		fmt.Sprint(version))
	return err
}

func migrateV1ToV2(db *sql.DB) error {
	cols := []struct{ table, column, ddl string }{
		{"node", "summary", "TEXT NOT NULL DEFAULT ''"},
		{"node", "document_id", "INTEGER"},
		{"node", "part_index", "INTEGER"},
		{"segment", "document_id", "INTEGER"},
	}
	for _, c := range cols {
		if err := addColumnIfMissing(db, c.table, c.column, c.ddl); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		"CREATE INDEX IF NOT EXISTS idx_node_document ON node(document_id)",
		"CREATE INDEX IF NOT EXISTS idx_segment_document ON segment(document_id)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func migrateV2ToV3(db *sql.DB) error {
	if err := addColumnIfMissing(db, "document", "archived", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	_, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_document_pending ON document(status, archived, attempts)")
	return err
}

// migrateV6ToV7 增加外部信息源：订阅源、条目，以及 segment 回指列。
func migrateV6ToV7(db *sql.DB) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS source_feed (
		    id            INTEGER PRIMARY KEY AUTOINCREMENT,
		    kind          TEXT NOT NULL,
		    name          TEXT NOT NULL,
		    url           TEXT NOT NULL DEFAULT '',
		    config_json   TEXT NOT NULL DEFAULT '{}',
		    enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
		    weight        REAL NOT NULL DEFAULT 1.0,
		    min_score     REAL NOT NULL DEFAULT 0.6,
		    daily_cap     INTEGER NOT NULL DEFAULT 30,
		    etag          TEXT NOT NULL DEFAULT '',
		    last_modified TEXT NOT NULL DEFAULT '',
		    last_fetch_at TEXT,
		    last_status   TEXT NOT NULL DEFAULT '',
		    last_error    TEXT NOT NULL DEFAULT '',
		    created_at    TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS source_item (
		    id           INTEGER PRIMARY KEY AUTOINCREMENT,
		    feed_id      INTEGER NOT NULL REFERENCES source_feed(id) ON DELETE CASCADE,
		    external_id  TEXT NOT NULL,
		    url          TEXT NOT NULL DEFAULT '',
		    author       TEXT NOT NULL DEFAULT '',
		    title        TEXT NOT NULL DEFAULT '',
		    body_masked  TEXT NOT NULL DEFAULT '',
		    published_at TEXT NOT NULL,
		    fetched_at   TEXT NOT NULL,
		    status       TEXT NOT NULL DEFAULT 'raw'
		                 CHECK (status IN ('raw','skipped','scored','shown','promoted','muted')),
		    score        REAL NOT NULL DEFAULT 0,
		    reason       TEXT NOT NULL DEFAULT '',
		    tags         TEXT NOT NULL DEFAULT '[]',
		    node_ids     TEXT NOT NULL DEFAULT '[]',
		    content_hash TEXT NOT NULL DEFAULT '',
		    UNIQUE(feed_id, external_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_source_item_day ON source_item(status, published_at)`,
		`CREATE INDEX IF NOT EXISTS idx_source_item_feed ON source_item(feed_id, published_at)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("信息源表迁移失败: %w", err)
		}
	}
	return addColumnIfMissing(db, "segment", "source_item_id", "INTEGER")
}

// migrateV7ToV8 增加各平台热榜：平台配置与条目快照。
func migrateV7ToV8(db *sql.DB) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS hot_platform (
		    key          TEXT PRIMARY KEY,
		    name         TEXT NOT NULL,
		    enabled      INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
		    last_fetch_at TEXT,
		    last_status  TEXT NOT NULL DEFAULT '',
		    last_error   TEXT NOT NULL DEFAULT '',
		    item_count   INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS hot_item (
		    platform    TEXT NOT NULL,
		    rank        INTEGER NOT NULL,
		    external_id TEXT NOT NULL,
		    title       TEXT NOT NULL,
		    url         TEXT NOT NULL DEFAULT '',
		    summary     TEXT NOT NULL DEFAULT '',
		    heat        TEXT NOT NULL DEFAULT '',
		    extra       TEXT NOT NULL DEFAULT '',
		    fetched_at  TEXT NOT NULL,
		    score       REAL NOT NULL DEFAULT 0,
		    reason      TEXT NOT NULL DEFAULT '',
		    PRIMARY KEY (platform, external_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_hot_item_platform ON hot_item(platform, rank)`,
		`CREATE INDEX IF NOT EXISTS idx_hot_item_fetched ON hot_item(fetched_at)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("热榜表迁移失败: %w", err)
		}
	}
	// 早期版本的 hot_item 没有评分列，补上以便已有库平滑升级。
	for _, col := range []struct{ name, ddl string }{
		{"score", "REAL NOT NULL DEFAULT 0"},
		{"reason", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumnIfMissing(db, "hot_item", col.name, col.ddl); err != nil {
			return err
		}
	}
	return nil
}

// migrateV8ToV9 增加推荐偏好：主题级正/负反馈与热榜静音。
func migrateV8ToV9(db *sql.DB) error {
	for _, stmt := range []string{
		// token 是主题词（bigram 或关键词），weight 为正表示关心、负表示不关心。
		`CREATE TABLE IF NOT EXISTS preference (
		    token       TEXT PRIMARY KEY,
		    weight      REAL NOT NULL DEFAULT 0,
		    updated_at  TEXT NOT NULL
		)`,
		// 用户明确静音的单条内容（精选条目或热榜条目），可恢复。
		`CREATE TABLE IF NOT EXISTS muted_item (
		    kind        TEXT NOT NULL,
		    ref         TEXT NOT NULL,
		    title       TEXT NOT NULL DEFAULT '',
		    muted_at    TEXT NOT NULL,
		    PRIMARY KEY (kind, ref)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_muted_item_kind ON muted_item(kind)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("推荐偏好表迁移失败: %w", err)
		}
	}
	return nil
}

// migrateV9ToV10 增加通知中心：系统通知落库，支持未读筛选与按来源跳转。
func migrateV9ToV10(db *sql.DB) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS notification (
		    id          INTEGER PRIMARY KEY AUTOINCREMENT,
		    kind        TEXT NOT NULL DEFAULT '',
		    title       TEXT NOT NULL DEFAULT '',
		    body        TEXT NOT NULL DEFAULT '',
		    link        TEXT NOT NULL DEFAULT '',
		    created_at  TEXT NOT NULL,
		    read_at     TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_notification_created ON notification(created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_notification_unread ON notification(read_at)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("通知中心表迁移失败: %w", err)
		}
	}
	return nil
}

// migrateV10ToV11 增加节点信号表：记录同一事实重复出现与用户反馈，供重要度重算使用。
func migrateV10ToV11(db *sql.DB) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS node_signal (
		    id         INTEGER PRIMARY KEY AUTOINCREMENT,
		    node_id    INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
		    kind       TEXT NOT NULL,
		    delta      REAL NOT NULL DEFAULT 0,
		    source     TEXT NOT NULL DEFAULT '',
		    created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_node_signal_node ON node_signal(node_id, kind)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("节点信号表迁移失败: %w", err)
		}
	}
	return nil
}

func addColumnIfMissing(db *sql.DB, table, column, ddl string) error {
	exists, err := columnExists(db, table, column)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return addColumn(db, table, column, ddl)
}

func columnExists(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// addColumn 执行 ALTER TABLE … ADD COLUMN，并容忍「列已经在了」。
//
// 「查 PRAGMA → ALTER」之间存在 TOCTOU：CLI 与 GUI 同时启动、或两个进程各开一次库
// 时，两边都会看到「列不存在」然后都去 ALTER，后者必然报 "duplicate column name"。
// 那是幂等迁移里唯一会真的并发撞车的一步，把它当成成功即可（列已经在了，
// 结果与我们的意图完全一致）；其余错误照常上抛，不能一并吞掉。
func addColumn(db *sql.DB, table, column, ddl string) error {
	_, err := db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + ddl)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate column name") {
		return nil
	}
	return err
}

// QuickCheck 执行 SQLite 快速自检；损坏时返回错误。
func QuickCheck(db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("数据库未打开")
	}
	var result string
	if err := db.QueryRow("PRAGMA quick_check(1)").Scan(&result); err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(result), "ok") {
		return fmt.Errorf("数据库自检失败：%s", result)
	}
	return nil
}

// CheckFile 打开指定数据库文件并做快速自检（不执行迁移）。
func CheckFile(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		return err
	}
	return QuickCheck(db)
}
