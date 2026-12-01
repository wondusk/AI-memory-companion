package memory

import (
	"database/sql"
	"sync"
	"time"

	"amc/internal/agent"
	"amc/internal/retrieval"
)

const (
	searchCacheTTL = 30 * time.Second
	maxIndexDocs   = 50000
)

var searchCache struct {
	mu    sync.Mutex
	at    time.Time
	valid bool
	docs  []retrieval.Doc
	index *retrieval.Index
	views map[int64]NodeView
}

// InvalidateSearchCache 在节点写入后清空检索缓存。
func InvalidateSearchCache() {
	agent.InvalidateBriefCache()
	searchCache.mu.Lock()
	searchCache.valid = false
	searchCache.docs = nil
	searchCache.index = nil
	searchCache.views = nil
	searchCache.mu.Unlock()
}

func loadSearchData(db *sql.DB) (*retrieval.Index, []retrieval.Doc, map[int64]NodeView, error) {
	searchCache.mu.Lock()
	defer searchCache.mu.Unlock()
	if searchCache.valid && time.Since(searchCache.at) < searchCacheTTL {
		return searchCache.index, searchCache.docs, searchCache.views, nil
	}
	rows, err := db.Query(`
		SELECT id, type, title, summary, content, importance, status, due_at, updated_at
		FROM node WHERE status='active' AND type!='day'`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	views := make(map[int64]NodeView)
	docs := make([]retrieval.Doc, 0, 256)
	for rows.Next() {
		var n NodeView
		var content string
		var due sql.NullString
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Summary, &content,
			&n.Importance, &n.Status, &due, &n.UpdatedAt); err != nil {
			return nil, nil, nil, err
		}
		n.DueAt = due.String
		views[n.ID] = n
		docs = append(docs, retrieval.Doc{
			ID: n.ID, Title: n.Title, Summary: n.Summary, Content: content,
			Importance: n.Importance, UpdatedAt: n.UpdatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	var index *retrieval.Index
	if len(docs) <= maxIndexDocs {
		index = retrieval.BuildIndex(docs)
	}
	searchCache.at = time.Now()
	searchCache.valid = true
	searchCache.docs = docs
	searchCache.index = index
	searchCache.views = views
	return index, docs, views, nil
}
