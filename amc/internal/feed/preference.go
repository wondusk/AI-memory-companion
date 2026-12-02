package feed

import (
	"database/sql"
	"strings"
	"time"

	"amc/internal/textutil"
)

// PreferenceStore 管理反馈学到的主题权重与静音条目。
type PreferenceStore struct {
	DB *sql.DB
}

// TokenWeights 返回全部主题权重（token -> weight）。
func (s *PreferenceStore) TokenWeights() (map[string]float64, error) {
	rows, err := s.DB.Query(`SELECT token, weight FROM preference WHERE weight != 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var tok string
		var w float64
		if err := rows.Scan(&tok, &w); err != nil {
			return nil, err
		}
		out[tok] = w
	}
	return out, rows.Err()
}

// NudgeTokens 对一组主题词叠加一个小的权重增量（旧值 + delta，夹在 -1~1）。
// 这是「点有用/没用」时调用的：把该条目的主题标记为更/更不重要。
func (s *PreferenceStore) NudgeTokens(tokens []string, delta float64) error {
	tokens = cleanWords(tokens)
	if len(tokens) == 0 || delta == 0 {
		return nil
	}
	now := time.Now().Format("2006-01-02T15:04:05")
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if _, err := tx.Exec(`
			INSERT INTO preference(token, weight, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(token) DO UPDATE SET
			  weight = MAX(-1.0, MIN(1.0, preference.weight + excluded.weight)),
			  updated_at = excluded.updated_at`,
			t, delta, now); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// SetTokenWeight 显式设置某个主题词的权重（用于恢复/重置）。
func (s *PreferenceStore) SetTokenWeight(token string, weight float64) error {
	token = strings.ToLower(strings.TrimSpace(token))
	if token == "" {
		return nil
	}
	if weight == 0 {
		_, err := s.DB.Exec("DELETE FROM preference WHERE token=?", token)
		return err
	}
	_, err := s.DB.Exec(`
		INSERT INTO preference(token, weight, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET weight=excluded.weight, updated_at=excluded.updated_at`,
		token, weight, time.Now().Format("2006-01-02T15:04:05"))
	return err
}

// TopTokens 从一段文本里取出最具代表性的若干主题词（bigram），用于反馈时记偏好。
// 过滤掉纯数字、标点与高频虚词，避免把「的」「了」这类无意义片段写进偏好。
func TopTokens(text string, limit int) []string {
	if limit <= 0 {
		limit = 6
	}
	toks := make([]string, 0, limit)
	seen := map[string]struct{}{}
	for t := range textutil.Tokens(text) {
		if !isMeaningfulToken(t) {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		toks = append(toks, t)
		if len(toks) >= limit {
			break
		}
	}
	return toks
}

var stopBigrams = map[string]struct{}{
	"的了": {}, "我们": {}, "他们": {}, "这个": {}, "那个": {}, "一个": {},
	"可以": {}, "就是": {}, "不是": {}, "自己": {}, "什么": {}, "没有": {},
	"已经": {}, "因为": {}, "所以": {}, "但是": {}, "如果": {}, "这些": {},
}

func isMeaningfulToken(t string) bool {
	rs := []rune(t)
	if len(rs) < 2 {
		return false
	}
	hasHan := false
	for _, r := range rs {
		if r > 0x7F {
			if r >= 0x4E00 && r <= 0x9FFF {
				hasHan = true
			}
			continue
		}
		// 含 ASCII（数字、字母、标点）的 bigram 不适合当主题词
		return false
	}
	if !hasHan {
		return false
	}
	if _, ok := stopBigrams[t]; ok {
		return false
	}
	return true
}

// MutedRef 是一条被静音的内容。
type MutedRef struct {
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	MutedAt string `json:"muted_at"`
}

// Mute 记录一条被静音的内容（kind: feed / hot）。
func (s *PreferenceStore) Mute(kind, ref, title string) error {
	_, err := s.DB.Exec(`
		INSERT INTO muted_item(kind, ref, title, muted_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(kind, ref) DO UPDATE SET title=excluded.title, muted_at=excluded.muted_at`,
		kind, ref, title, time.Now().Format("2006-01-02T15:04:05"))
	return err
}

// Unmute 恢复一条被静音的内容。
func (s *PreferenceStore) Unmute(kind, ref string) error {
	_, err := s.DB.Exec("DELETE FROM muted_item WHERE kind=? AND ref=?", kind, ref)
	return err
}

// Muted 返回静音清单，按时间倒序。
func (s *PreferenceStore) Muted(kind string) ([]MutedRef, error) {
	query := "SELECT kind, ref, title, muted_at FROM muted_item"
	args := []any{}
	if kind != "" {
		query += " WHERE kind=?"
		args = append(args, kind)
	}
	query += " ORDER BY muted_at DESC LIMIT 200"
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MutedRef{}
	for rows.Next() {
		var m MutedRef
		if err := rows.Scan(&m.Kind, &m.Ref, &m.Title, &m.MutedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MutedSet 返回某类静音内容 ref 的集合，便于过滤。
func (s *PreferenceStore) MutedSet(kind string) (map[string]struct{}, error) {
	rows, err := s.DB.Query("SELECT ref FROM muted_item WHERE kind=?", kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]struct{}{}
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, err
		}
		out[ref] = struct{}{}
	}
	return out, rows.Err()
}
