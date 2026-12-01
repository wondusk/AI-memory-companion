package embed

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"amc/internal/textutil"
)

// NodeText 是待生成向量的节点文本。
type NodeText struct {
	ID      int64
	Title   string
	Summary string
	Content string
}

// DocumentText 拼出用于嵌入的文本，正文截断避免超出上下文。
func DocumentText(n NodeText) string {
	body := textutil.Truncate(n.Content, 1200, "…")
	parts := make([]string, 0, 3)
	if n.Title != "" {
		parts = append(parts, n.Title)
	}
	if n.Summary != "" {
		parts = append(parts, n.Summary)
	}
	if body != "" {
		parts = append(parts, body)
	}
	if len(parts) == 0 {
		return n.Title
	}
	return joinLines(parts)
}

func joinLines(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "\n"
		}
		out += p
	}
	return out
}

// EncodeVector 把向量编码为 float32 小端字节。
func EncodeVector(v []float32) []byte {
	buf := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

// DecodeVector 解析存储的向量；长度不是 4 的倍数时返回错误。
func DecodeVector(b []byte) ([]float32, error) {
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("向量字节长度异常: %d", len(b))
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out, nil
}

// Pending 返回还没用当前模型生成向量的活跃节点。
func Pending(db *sql.DB, model string, limit int) ([]NodeText, error) {
	if limit <= 0 {
		limit = 32
	}
	// 先只取 id，避免每次轮询都把全库正文读出来；再按 id 取有限的正文。
	rows, err := db.Query(`SELECT id FROM node
		WHERE status='active' AND type!='day'
		  AND (embedding IS NULL OR embedding_model <> ?)
		ORDER BY updated_at DESC, id DESC LIMIT ?`, model, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, limit)
	order := make(map[int64]int, limit)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		order[id] = len(ids)
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	textRows, err := db.Query(`SELECT id, title, summary, content FROM node WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer textRows.Close()
	out := make([]NodeText, len(ids))
	for textRows.Next() {
		var n NodeText
		if err := textRows.Scan(&n.ID, &n.Title, &n.Summary, &n.Content); err != nil {
			return nil, err
		}
		if idx, ok := order[n.ID]; ok {
			out[idx] = n
		}
	}
	if err := textRows.Err(); err != nil {
		return nil, err
	}
	filtered := out[:0]
	for _, n := range out {
		if n.ID != 0 {
			filtered = append(filtered, n)
		}
	}
	return filtered, nil
}

// SaveVectors 写入向量并标记模型。
func SaveVectors(db *sql.DB, model string, vectors map[int64][]float32) error {
	if len(vectors) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, vec := range vectors {
		if _, err := tx.Exec(
			"UPDATE node SET embedding=?, embedding_model=? WHERE id=?",
			EncodeVector(vec), model, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoadVectors 读取当前模型的全部活跃向量。
func LoadVectors(db *sql.DB, model string) (map[int64][]float32, error) {
	rows, err := db.Query(`SELECT id, embedding FROM node
		WHERE status='active' AND type!='day'
		  AND embedding_model=? AND embedding IS NOT NULL`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]float32)
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		vec, err := DecodeVector(raw)
		if err != nil || len(vec) != Dim {
			continue
		}
		out[id] = vec
	}
	return out, rows.Err()
}

// LoadVectorsFor 只加载指定节点的向量，供图谱等只需少量节点的场景使用。
func LoadVectorsFor(db *sql.DB, model string, ids []int64) (map[int64][]float32, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+1)
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, model)
	rows, err := db.Query(`SELECT id, embedding FROM node
		WHERE id IN (`+placeholders+`) AND status='active' AND type!='day'
		  AND embedding_model=? AND embedding IS NOT NULL`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]float32, len(ids))
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		vec, err := DecodeVector(raw)
		if err != nil || len(vec) != Dim {
			continue
		}
		out[id] = vec
	}
	return out, rows.Err()
}

// Counts 返回当前模型已生成与待生成的节点数。
func Counts(db *sql.DB, model string) (embedded int, pending int, err error) {
	if err := db.QueryRow(`SELECT COUNT(*) FROM node
		WHERE status='active' AND type!='day' AND embedding_model=?`, model).Scan(&embedded); err != nil {
		return 0, 0, err
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM node
		WHERE status='active' AND type!='day'
		  AND (embedding IS NULL OR embedding_model <> ?)`, model).Scan(&pending); err != nil {
		return 0, 0, err
	}
	return embedded, pending, nil
}

// ClearVectors 清空全部向量；卸载模型后这些向量不再可用。
func ClearVectors(db *sql.DB) error {
	_, err := db.Exec(`UPDATE node SET embedding=NULL, embedding_model=''`)
	return err
}
