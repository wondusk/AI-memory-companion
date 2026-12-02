// Package document 负责 document 表与文档片段存储。
package document

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"amc/internal/agent"
	"amc/internal/textutil"
)

// Row 是 document 表的完整行。
type Row struct {
	ID           int64
	SHA256       string
	Path         string
	Title        string
	Date         string
	Chars        int
	Overview     string
	PartCount    int
	SectionsJSON string
	PartsJSON    string
	Status       string
	Attempts     int
	LastError    string
	ReportJSON   string
	CreatedAt    string
	ProcessedAt  sql.NullString
}

const rowColumns = `id, sha256, path, title, date, chars, overview, part_count,
	sections_json, parts_json, status, attempts, last_error, report_json,
	created_at, processed_at`

func scanRow(scanner interface{ Scan(...any) error }) (*Row, error) {
	r := &Row{}
	err := scanner.Scan(
		&r.ID, &r.SHA256, &r.Path, &r.Title, &r.Date, &r.Chars,
		&r.Overview, &r.PartCount, &r.SectionsJSON, &r.PartsJSON,
		&r.Status, &r.Attempts, &r.LastError, &r.ReportJSON,
		&r.CreatedAt, &r.ProcessedAt,
	)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// NormalizedSHA256 计算脱敏文本归一化后的 sha256。
func NormalizedSHA256(text string) string {
	sum := sha256.Sum256([]byte(textutil.NormalizeSpace(text)))
	return hex.EncodeToString(sum[:])
}

// FindDocument 按 sha256 查找。
func FindDocument(db *sql.DB, sha string) (*Row, error) {
	row, err := scanRow(db.QueryRow("SELECT "+rowColumns+" FROM document WHERE sha256=?", sha))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return row, err
}

// GetDocument 按 id 查找。
func GetDocument(db *sql.DB, id int64) (*Row, error) {
	row, err := scanRow(db.QueryRow("SELECT "+rowColumns+" FROM document WHERE id=?", id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return row, err
}

// SectionInput 是待写入的文档段。
type SectionInput struct {
	Label string
	Text  string
}

// StoreDocument 在一个事务里创建 document + 文档 segment，返回 id 和 sections_json。
func StoreDocument(db *sql.DB, sha, path, title, dateStr string, sections []SectionInput, createdAt string) (int64, string, error) {
	if createdAt == "" {
		createdAt = time.Now().Format("2006-01-02T15:04:05")
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		"INSERT INTO document(sha256, path, title, date, created_at) VALUES (?, ?, ?, ?, ?)",
		sha, path, title, dateStr, createdAt)
	if err != nil {
		return 0, "", err
	}
	documentID, err := res.LastInsertId()
	if err != nil {
		return 0, "", err
	}

	timestamp := dateStr + "T" + createdAt[11:19]
	if len(createdAt) < 19 {
		timestamp = dateStr + "T00:00:00"
	}
	payload := make([]map[string]any, 0, len(sections))
	totalChars := 0
	for index, section := range sections {
		label := section.Label
		if label == "" {
			label = fmt.Sprintf("第%d段", index+1)
		}
		text := ""
		if len([]rune(section.Text)) > 0 {
			text = trimSpace(section.Text)
		}
		if text == "" {
			continue
		}
		seg, err := tx.Exec(
			"INSERT INTO segment(ts_start, ts_end, text_masked, source, processed, document_id) "+
				"VALUES (?, ?, ?, 'import', 0, ?)",
			timestamp, timestamp, text, documentID)
		if err != nil {
			return 0, "", err
		}
		segID, _ := seg.LastInsertId()
		payload = append(payload, map[string]any{
			"label":       label,
			"segment_ids": []int64{segID},
		})
		totalChars += len([]rune(text))
	}
	payloadJSON, _ := json.Marshal(payload)
	if _, err := tx.Exec(
		"UPDATE document SET sections_json=?, chars=? WHERE id=?",
		string(payloadJSON), totalChars, documentID); err != nil {
		return 0, "", err
	}
	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return documentID, string(payloadJSON), nil
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

// LoadDocumentSections 从 sections_json + segment 文本恢复阅读 agent 输入。
func LoadDocumentSections(db *sql.DB, doc *Row) ([]agent.DocumentSection, error) {
	var raw []struct {
		Label      string  `json:"label"`
		SegmentIDs []int64 `json:"segment_ids"`
	}
	_ = json.Unmarshal([]byte(doc.SectionsJSON), &raw)

	var sections []agent.DocumentSection
	for _, item := range raw {
		var texts []string
		for _, segID := range item.SegmentIDs {
			var text string
			err := db.QueryRow(
				"SELECT text_masked FROM segment WHERE id=? AND document_id=?",
				segID, doc.ID).Scan(&text)
			if err == nil {
				texts = append(texts, text)
			}
		}
		if len(texts) == 0 {
			continue
		}
		label := item.Label
		if label == "" {
			label = fmt.Sprintf("第%d段", len(sections)+1)
		}
		sections = append(sections, agent.DocumentSection{
			Index:      len(sections),
			Label:      label,
			Text:       joinTexts(texts),
			SegmentIDs: item.SegmentIDs,
		})
	}
	if len(sections) == 0 {
		rows, err := db.Query(
			"SELECT id, text_masked FROM segment WHERE document_id=? ORDER BY id", doc.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []int64
		var texts []string
		for rows.Next() {
			var id int64
			var text string
			if err := rows.Scan(&id, &text); err != nil {
				return nil, err
			}
			ids = append(ids, id)
			texts = append(texts, text)
		}
		if len(ids) > 0 {
			sections = append(sections, agent.DocumentSection{
				Index: 0, Label: "全文", Text: joinTexts(texts), SegmentIDs: ids,
			})
		}
	}
	return sections, nil
}

func joinTexts(texts []string) string {
	out := ""
	for i, t := range texts {
		if i > 0 {
			out += "\n\n"
		}
		out += t
	}
	return out
}

// DocumentSegmentIDs 返回文档的全部 segment id。
func DocumentSegmentIDs(db *sql.DB, documentID int64) ([]int64, error) {
	rows, err := db.Query("SELECT id FROM segment WHERE document_id=? ORDER BY id", documentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// PendingDocumentIDs 返回可重试的待处理文档。
func PendingDocumentIDs(db *sql.DB, maxAttempts int) ([]int64, error) {
	rows, err := db.Query(
		"SELECT id FROM document WHERE status='pending' AND archived=0 AND attempts < ? ORDER BY id", maxAttempts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// BeginDocumentAttempt 增加尝试次数并清空错误。
func BeginDocumentAttempt(db *sql.DB, documentID int64) error {
	_, err := db.Exec(
		"UPDATE document SET attempts=attempts+1, last_error='' WHERE id=?", documentID)
	return err
}

// RecordDocumentError 记录错误并保持 pending。
func RecordDocumentError(db *sql.DB, documentID int64, msg string) error {
	if len([]rune(msg)) > 2000 {
		msg = string([]rune(msg)[:2000])
	}
	_, err := db.Exec(
		"UPDATE document SET status='pending', last_error=? WHERE id=?", msg, documentID)
	return err
}

// ResetDocumentForForce 重置文档状态与片段标记。
func ResetDocumentForForce(db *sql.DB, documentID int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		UPDATE document SET status='pending', archived=0, attempts=0, last_error='',
			processed_at=NULL, report_json='', overview='', part_count=0, parts_json='[]'
		WHERE id=?`, documentID); err != nil {
		return err
	}
	if err := deleteDocumentNodes(tx, documentID); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE segment SET processed=0 WHERE document_id=?", documentID); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteDocumentNodes 删除文档生成的旧节点，并从 daily_summary 里摘掉它们的 id。
// 边的级联删除依赖 PRAGMA foreign_keys=ON（store.Connect 已开启）。
func deleteDocumentNodes(tx *sql.Tx, documentID int64) error {
	rows, err := tx.Query("SELECT id FROM node WHERE document_id=?", documentID)
	if err != nil {
		return err
	}
	ids := map[int64]struct{}{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids[id] = struct{}{}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.Exec("DELETE FROM node WHERE document_id=?", documentID); err != nil {
		return err
	}

	sumRows, err := tx.Query("SELECT date, node_ids FROM daily_summary")
	if err != nil {
		return err
	}
	type summaryRow struct{ date, ids string }
	var summaries []summaryRow
	for sumRows.Next() {
		var s summaryRow
		if err := sumRows.Scan(&s.date, &s.ids); err != nil {
			sumRows.Close()
			return err
		}
		summaries = append(summaries, s)
	}
	sumRows.Close()
	if err := sumRows.Err(); err != nil {
		return err
	}
	for _, s := range summaries {
		var nodeIDs []int64
		if err := json.Unmarshal([]byte(s.ids), &nodeIDs); err != nil {
			continue
		}
		kept := make([]int64, 0, len(nodeIDs))
		changed := false
		for _, id := range nodeIDs {
			if _, removed := ids[id]; removed {
				changed = true
				continue
			}
			kept = append(kept, id)
		}
		if !changed {
			continue
		}
		payload, _ := json.Marshal(kept)
		if _, err := tx.Exec("UPDATE daily_summary SET node_ids=? WHERE date=?", string(payload), s.date); err != nil {
			return err
		}
	}
	return nil
}

// SetArchived 归档或恢复文档；归档后不再参与夜间重试。
func SetArchived(db *sql.DB, documentID int64, archived bool) (bool, error) {
	flag := 0
	if archived {
		flag = 1
	}
	res, err := db.Exec("UPDATE document SET archived=? WHERE id=?", flag, documentID)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// ExhaustedPendingCount 返回失败次数达到上限的文档数。
func ExhaustedPendingCount(db *sql.DB, maxAttempts int) (int, error) {
	var count int
	err := db.QueryRow(
		"SELECT COUNT(*) FROM document WHERE status='pending' AND archived=0 AND attempts >= ?", maxAttempts).Scan(&count)
	return count, err
}
