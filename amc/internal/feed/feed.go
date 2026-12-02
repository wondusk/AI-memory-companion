// Package feed 采集外部信息源（RSS / 本地聊天服务），脱敏后按重要性打分，
// 产出每日精选。条目默认只停留在精选层，用户认可后才进入记忆图。
package feed

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"amc/internal/textutil"
)

// 支持的订阅源类型：RSS/Atom，以及把结构化 JSON 接口转成条目的预设数据源。
// B站、知乎等封闭平台通过 RSSHub 路由变成 RSS 后同样走 rss。
const (
	KindRSS  = "rss"
	KindJSON = "json"
)

// 条目状态。
const (
	StatusRaw      = "raw"
	StatusSkipped  = "skipped"
	StatusScored   = "scored"
	StatusShown    = "shown"
	StatusPromoted = "promoted"
	StatusMuted    = "muted"
)

// 条目长度上限，防止异常源把整本书塞进库。
const (
	MaxTitleChars = 200
	MaxBodyChars  = 4000
)

// Feed 是一个订阅源。
type Feed struct {
	ID           int64     `json:"id"`
	Kind         string    `json:"kind"`
	Name         string    `json:"name"`
	URL          string    `json:"url"`
	Config       string    `json:"config_json"`
	Enabled      bool      `json:"enabled"`
	Weight       float64   `json:"weight"`
	MinScore     float64   `json:"min_score"`
	DailyCap     int       `json:"daily_cap"`
	ETag         string    `json:"-"`
	LastModified string    `json:"-"`
	LastFetchAt  string    `json:"last_fetch_at"`
	LastStatus   string    `json:"last_status"`
	LastError    string    `json:"last_error"`
	CreatedAt    string    `json:"created_at"`
}

// Item 是一条外部条目。
type Item struct {
	ID          int64    `json:"id"`
	FeedID      int64    `json:"feed_id"`
	FeedName    string   `json:"feed_name"`
	ExternalID  string   `json:"external_id"`
	URL         string   `json:"url"`
	Author      string   `json:"author"`
	Title       string   `json:"title"`
	Body        string   `json:"body_masked"`
	PublishedAt string   `json:"published_at"`
	FetchedAt   string   `json:"fetched_at"`
	Status      string   `json:"status"`
	Score       float64  `json:"score"`
	Reason      string   `json:"reason"`
	Tags        []string `json:"tags"`
	NodeIDs     []int64  `json:"node_ids"`
}

// Fetched 是抓取层返回的原始条目，尚未落库。
type Fetched struct {
	ExternalID  string
	URL         string
	Author      string
	Title       string
	Body        string
	PublishedAt time.Time
}

// ValidKind 报告类型是否受支持。
func ValidKind(kind string) bool {
	return kind == KindRSS || kind == KindJSON
}

// ProviderName 返回 JSON 数据源预设名；非 JSON 源返回空。
func (f *Feed) ProviderName() string { return f.Provider() }

// Provider 从 config_json 里读出 JSON 数据源预设名。
func (f *Feed) Provider() string {
	var cfg struct {
		Provider string `json:"provider"`
	}
	_ = json.Unmarshal([]byte(f.Config), &cfg)
	return cfg.Provider
}

// Validate 校验并规范化一个订阅源。
func (f *Feed) Validate() error {
	f.Kind = strings.TrimSpace(strings.ToLower(f.Kind))
	f.Name = strings.TrimSpace(f.Name)
	f.URL = strings.TrimSpace(f.URL)
	if !ValidKind(f.Kind) {
		return fmt.Errorf("不支持的源类型：%s", f.Kind)
	}
	if f.URL == "" {
		return fmt.Errorf("请填写源地址")
	}
	if f.Name == "" {
		f.Name = f.URL
	}
	if len([]rune(f.Name)) > 80 {
		f.Name = string([]rune(f.Name)[:80])
	}
	if f.Weight <= 0 {
		f.Weight = 1.0
	}
	if f.Weight > 1.5 {
		f.Weight = 1.5
	}
	if f.MinScore <= 0 || f.MinScore > 1 {
		f.MinScore = 0.6
	}
	if f.DailyCap <= 0 {
		f.DailyCap = 30
	}
	if f.DailyCap > 200 {
		f.DailyCap = 200
	}
	if strings.TrimSpace(f.Config) == "" {
		f.Config = "{}"
	}
	return nil
}

// Normalize 清洗抓取到的条目：折叠空白、截断、计算内容哈希。
func Normalize(raw Fetched, now time.Time) Fetched {
	raw.Title = textutil.Truncate(sanitize(raw.Title), MaxTitleChars, "…")
	raw.Body = textutil.Truncate(sanitize(raw.Body), MaxBodyChars, "…")
	// 部分源只给图片或跳转链接，去掉 HTML 后正文几乎为空；
	// 这类条目仍有价值，用标题补足，避免被长度粗筛误杀。
	if len([]rune(raw.Body)) < 12 && raw.Title != "" {
		raw.Body = strings.TrimSpace(raw.Title + "。" + raw.Body)
	}
	raw.Author = textutil.Truncate(textutil.NormalizeSpace(raw.Author), 80, "")
	raw.URL = strings.TrimSpace(raw.URL)
	raw.ExternalID = strings.TrimSpace(raw.ExternalID)
	if raw.PublishedAt.IsZero() {
		raw.PublishedAt = now
	}
	if raw.ExternalID == "" {
		raw.ExternalID = ContentHash(raw.URL + "\n" + raw.Title)
	}
	return raw
}

func sanitize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return textutil.NormalizeSpace(s)
}

// ContentHash 是条目内容的稳定指纹，用于跨源去重。
func ContentHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Store 负责 source_feed / source_item 的持久化。
type Store struct{ DB *sql.DB }

const feedColumns = `id, kind, name, url, config_json, enabled, weight, min_score, daily_cap,
	etag, last_modified, COALESCE(last_fetch_at,''), last_status, last_error, created_at`

func (s *Store) rowScan(scanner interface{ Scan(...any) error }) (Feed, error) {
	var f Feed
	var enabled int
	err := scanner.Scan(&f.ID, &f.Kind, &f.Name, &f.URL, &f.Config, &enabled, &f.Weight,
		&f.MinScore, &f.DailyCap, &f.ETag, &f.LastModified, &f.LastFetchAt,
		&f.LastStatus, &f.LastError, &f.CreatedAt)
	f.Enabled = enabled == 1
	return f, err
}

// ListFeeds 返回全部订阅源。
func (s *Store) ListFeeds() ([]Feed, error) {
	rows, err := s.DB.Query("SELECT " + feedColumns + " FROM source_feed ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Feed{}
	for rows.Next() {
		f, err := s.rowScan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFeed 读取单个订阅源。
func (s *Store) GetFeed(id int64) (*Feed, error) {
	f, err := s.rowScan(s.DB.QueryRow("SELECT "+feedColumns+" FROM source_feed WHERE id=?", id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// CreateFeed 新建订阅源。
func (s *Store) CreateFeed(f *Feed) error {
	if err := f.Validate(); err != nil {
		return err
	}
	f.CreatedAt = time.Now().Format("2006-01-02T15:04:05")
	res, err := s.DB.Exec(`INSERT INTO source_feed
		(kind, name, url, config_json, enabled, weight, min_score, daily_cap, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.Kind, f.Name, f.URL, f.Config, boolInt(f.Enabled), f.Weight, f.MinScore, f.DailyCap, f.CreatedAt)
	if err != nil {
		return err
	}
	f.ID, err = res.LastInsertId()
	return err
}

// UpdateFeed 更新订阅源的名称、地址、配置与策略。
func (s *Store) UpdateFeed(f *Feed) error {
	if err := f.Validate(); err != nil {
		return err
	}
	_, err := s.DB.Exec(`UPDATE source_feed SET kind=?, name=?, url=?, config_json=?,
		enabled=?, weight=?, min_score=?, daily_cap=? WHERE id=?`,
		f.Kind, f.Name, f.URL, f.Config, boolInt(f.Enabled), f.Weight, f.MinScore, f.DailyCap, f.ID)
	return err
}

// DeleteFeed 删除订阅源及其条目。
func (s *Store) DeleteFeed(id int64) error {
	_, err := s.DB.Exec("DELETE FROM source_feed WHERE id=?", id)
	return err
}

// MarkFetch 记录一次抓取结果（成功或失败）。
func (s *Store) MarkFetch(id int64, ok bool, etag, lastModified, errMsg string) error {
	status := "ok"
	if !ok {
		status = "error"
	}
	_, err := s.DB.Exec(`UPDATE source_feed SET last_fetch_at=?, last_status=?, last_error=?,
		etag=?, last_modified=? WHERE id=?`,
		time.Now().Format("2006-01-02T15:04:05"), status, truncateErr(errMsg), etag, lastModified, id)
	return err
}

func truncateErr(s string) string {
	return textutil.Truncate(s, 300, "…")
}

// InsertRaw 落库一条原始条目；重复（同源同 external_id）返回 0,false。
func (s *Store) InsertRaw(feedID int64, f Fetched) (int64, bool, error) {
	now := time.Now().Format("2006-01-02T15:04:05")
	res, err := s.DB.Exec(`INSERT OR IGNORE INTO source_item
		(feed_id, external_id, url, author, title, body_masked, published_at, fetched_at,
		 status, content_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		feedID, f.ExternalID, f.URL, f.Author, f.Title, f.Body,
		f.PublishedAt.Format("2006-01-02T15:04:05"), now, StatusRaw, ContentHash(f.Title+"\n"+f.Body))
	if err != nil {
		return 0, false, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		return 0, false, nil
	}
	return id, true, nil
}

// CountToday 返回某源今天的抓取条数，用于日上限。
func (s *Store) CountToday(feedID int64, day string) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM source_item
		WHERE feed_id=? AND substr(fetched_at,1,10)=? AND status!=?`,
		feedID, day, StatusSkipped).Scan(&n)
	return n, err
}

// SetStatus 更新条目状态。
func (s *Store) SetStatus(id int64, status string) error {
	_, err := s.DB.Exec("UPDATE source_item SET status=? WHERE id=?", status, id)
	return err
}

// SkipPending 把某源尚未处理的条目标记为已跳过。
func (s *Store) SkipPending(feedID int64) error {
	_, err := s.DB.Exec("UPDATE source_item SET status=? WHERE feed_id=? AND status=?",
		StatusSkipped, feedID, StatusRaw)
	return err
}

// RescorePending 返回某源已打分但未达阈值的条目（改了阈值后可重新判定）。
func (s *Store) RescorePending(feedID int64, limit int) ([]Item, error) {
	rows, err := s.DB.Query(`
		SELECT i.id, i.feed_id, f.name, i.external_id, i.url, i.author, i.title,
		       i.body_masked, i.published_at, i.fetched_at, i.status, i.score,
		       i.reason, i.tags, i.node_ids
		FROM source_item i JOIN source_feed f ON f.id=i.feed_id
		WHERE i.feed_id=? AND i.status=? ORDER BY i.id LIMIT ?`,
		feedID, StatusScored, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItems(rows)
}

// RecheckThresholds 按当前阈值重新判定已打分条目是否应当进入精选。
// 返回状态发生变化的条数。
func (s *Store) RecheckThresholds(feedID int64, minScore float64) (int, error) {
	res, err := s.DB.Exec(`UPDATE source_item SET status=?
		WHERE feed_id=? AND status=? AND score>=?`,
		StatusShown, feedID, StatusScored, minScore)
	if err != nil {
		return 0, err
	}
	up, _ := res.RowsAffected()
	// 阈值调高后，原来达标的应退回候选
	if _, err := s.DB.Exec(`UPDATE source_item SET status=?
		WHERE feed_id=? AND status=? AND score<?`,
		StatusScored, feedID, StatusShown, minScore); err != nil {
		return int(up), err
	}
	return int(up), nil
}

// RawPending 返回某源待打分的条目。
func (s *Store) RawPending(feedID int64, limit int) ([]Item, error) {
	if limit <= 0 {
		limit = 40
	}
	rows, err := s.DB.Query(`
		SELECT i.id, i.feed_id, f.name, i.external_id, i.url, i.author, i.title,
		       i.body_masked, i.published_at, i.fetched_at, i.status, i.score,
		       i.reason, i.tags, i.node_ids
		FROM source_item i JOIN source_feed f ON f.id=i.feed_id
		WHERE i.feed_id=? AND i.status=? ORDER BY i.id LIMIT ?`,
		feedID, StatusRaw, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItems(rows)
}

// SetScore 写入打分结果。
func (s *Store) SetScore(id int64, score float64, reason string, tags []string, status string) error {
	if tags == nil {
		tags = []string{}
	}
	payload, _ := json.Marshal(tags)
	_, err := s.DB.Exec(`UPDATE source_item SET score=?, reason=?, tags=?, status=? WHERE id=?`,
		score, truncateReason(reason), string(payload), status, id)
	return err
}

func truncateReason(s string) string {
	return textutil.Truncate(textutil.NormalizeSpace(s), 60, "…")
}

// ListItems 返回某天抓取到的精选条目；feedID > 0 时只取该源。
// 按 fetched_at 归档，保证「今日精选」= 今天抓到的内容。
func (s *Store) ListItems(day string, minScore float64, feedID int64, limit int) ([]Item, error) {
	if limit <= 0 {
		limit = 100
	}
	query := `
		SELECT i.id, i.feed_id, f.name, i.external_id, i.url, i.author, i.title,
		       i.body_masked, i.published_at, i.fetched_at, i.status, i.score,
		       i.reason, i.tags, i.node_ids
		FROM source_item i JOIN source_feed f ON f.id=i.feed_id
		WHERE substr(i.fetched_at,1,10)=? AND i.score>=?
		  AND i.status IN (?, ?)`
	args := []any{day, minScore, StatusShown, StatusPromoted}
	if feedID > 0 {
		query += " AND i.feed_id=?"
		args = append(args, feedID)
	}
	query += " ORDER BY i.score DESC, i.published_at DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItems(rows)
}

// GetItem 读取单条。
func (s *Store) GetItem(id int64) (*Item, error) {
	rows, err := s.DB.Query(`
		SELECT i.id, i.feed_id, f.name, i.external_id, i.url, i.author, i.title,
		       i.body_masked, i.published_at, i.fetched_at, i.status, i.score,
		       i.reason, i.tags, i.node_ids
		FROM source_item i JOIN source_feed f ON f.id=i.feed_id
		WHERE i.id=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, err := scanItems(rows)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return &items[0], nil
}

// SetItemNodeIDs 在条目上回指已写入记忆图的节点。
func (s *Store) SetItemNodeIDs(id int64, nodeIDs []int64) error {
	if nodeIDs == nil {
		nodeIDs = []int64{}
	}
	payload, _ := json.Marshal(nodeIDs)
	_, err := s.DB.Exec("UPDATE source_item SET node_ids=?, status=? WHERE id=?",
		string(payload), StatusPromoted, id)
	return err
}

// DaySummary 返回某天各源条数，供状态面板展示。
func (s *Store) DaySummary(day string) (map[int64]int, error) {
	rows, err := s.DB.Query(`SELECT feed_id, COUNT(*) FROM source_item
		WHERE substr(fetched_at,1,10)=? AND status NOT IN (?, ?) GROUP BY feed_id`,
		day, StatusRaw, StatusSkipped)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// AdjustWeight 根据用户反馈微调源权重，夹在 0.5~1.5。
func (s *Store) AdjustWeight(feedID int64, useful bool) error {
	delta := 0.05
	if !useful {
		delta = -0.05
	}
	_, err := s.DB.Exec(`UPDATE source_feed
		SET weight = MIN(1.5, MAX(0.5, weight + ?)) WHERE id=?`, delta, feedID)
	return err
}

// Search 在精选条目里按关键词过滤，取不到时返回空表而不是报错。
func (s *Store) Search(query string, limit int) ([]Item, error) {
	if limit <= 0 {
		limit = 50
	}
	like := "%" + strings.TrimSpace(query) + "%"
	rows, err := s.DB.Query(`
		SELECT i.id, i.feed_id, f.name, i.external_id, i.url, i.author, i.title,
		       i.body_masked, i.published_at, i.fetched_at, i.status, i.score,
		       i.reason, i.tags, i.node_ids
		FROM source_item i JOIN source_feed f ON f.id=i.feed_id
		WHERE (i.title LIKE ? OR i.body_masked LIKE ?)
		  AND i.status IN (?, ?)
		ORDER BY i.published_at DESC LIMIT ?`,
		like, like, StatusShown, StatusPromoted, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItems(rows)
}

func scanItems(rows *sql.Rows) ([]Item, error) {
	out := []Item{}
	for rows.Next() {
		var it Item
		var tags, nodes string
		if err := rows.Scan(&it.ID, &it.FeedID, &it.FeedName, &it.ExternalID, &it.URL,
			&it.Author, &it.Title, &it.Body, &it.PublishedAt, &it.FetchedAt,
			&it.Status, &it.Score, &it.Reason, &tags, &nodes); err != nil {
			return nil, err
		}
		it.Tags = decodeStrings(tags)
		it.NodeIDs = decodeInt64s(nodes)
		out = append(out, it)
	}
	return out, rows.Err()
}

func decodeStrings(raw string) []string {
	var v []string
	if err := json.Unmarshal([]byte(raw), &v); err != nil || v == nil {
		return []string{}
	}
	return v
}

func decodeInt64s(raw string) []int64 {
	var v []int64
	if err := json.Unmarshal([]byte(raw), &v); err != nil || v == nil {
		return []int64{}
	}
	return v
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SetStatusBatch 批量更新条目状态。
func (s *Store) SetStatusBatch(items []Item, status string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, it := range items {
		if _, err := tx.Exec("UPDATE source_item SET status=? WHERE id=?", status, it.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
