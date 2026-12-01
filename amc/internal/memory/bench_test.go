package memory

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"amc/internal/retrieval"
	"amc/internal/store"
)

func benchDB(b *testing.B, n int) *sql.DB {
	b.Helper()
	db, err := store.Connect(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < n; i++ {
		_, err := tx.Exec(`INSERT INTO node(type, title, content, summary, importance, status,
			source_segment_ids, created_at, updated_at)
			VALUES ('concept', ?, ?, ?, 0.5, 'active', '[]', '2026-11-01T00:00:00', '2026-11-01T00:00:00')`,
			fmt.Sprintf("洛必达法则与极限应用 %d", i),
			fmt.Sprintf("0/0 型极限可以分别求导，泰勒展开与等价无穷小在近似计算中也很常用。编号 %d", i),
			fmt.Sprintf("极限与导数总结 %d", i))
		if err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	return db
}

func BenchmarkSearchNodes5k(b *testing.B) {
	db := benchDB(b, 5000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := SearchNodesWithVectors(db, "洛必达 极限 导数", 20, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func loadBenchDocs(b *testing.B, db *sql.DB) []retrieval.Doc {
	b.Helper()
	rows, err := db.Query("SELECT id, type, title, summary, content, importance, status, due_at, updated_at FROM node WHERE status='active' AND type!='day'")
	if err != nil {
		b.Fatal(err)
	}
	defer rows.Close()
	var docs []retrieval.Doc
	for rows.Next() {
		var n NodeView
		var content string
		var due sql.NullString
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Summary, &content, &n.Importance, &n.Status, &due, &n.UpdatedAt); err != nil {
			b.Fatal(err)
		}
		docs = append(docs, retrieval.Doc{ID: n.ID, Title: n.Title, Summary: n.Summary, Content: content, Importance: n.Importance, UpdatedAt: n.UpdatedAt})
	}
	return docs
}

func BenchmarkScanDocs5k(b *testing.B) {
	db := benchDB(b, 5000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = loadBenchDocs(b, db)
	}
}

func BenchmarkRank5k(b *testing.B) {
	db := benchDB(b, 5000)
	docs := loadBenchDocs(b, db)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = retrieval.RankHybrid("洛必达 极限 导数", docs, nil, nil, 20)
	}
}

func BenchmarkIndexBuild5k(b *testing.B) {
	db := benchDB(b, 5000)
	docs := loadBenchDocs(b, db)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = retrieval.BuildIndex(docs)
	}
}

func BenchmarkIndexRank5k(b *testing.B) {
	db := benchDB(b, 5000)
	docs := loadBenchDocs(b, db)
	idx := retrieval.BuildIndex(docs)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = idx.RankHybrid("洛必达 极限 导数", nil, nil, 20)
	}
}

func BenchmarkIndexRetained5k(b *testing.B) {
	db := benchDB(b, 5000)
	docs := loadBenchDocs(b, db)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	idx := retrieval.BuildIndex(docs)
	runtime.GC()
	runtime.ReadMemStats(&after)
	b.ReportMetric(float64(after.HeapAlloc-before.HeapAlloc)/1e6, "MB_index")
	runtime.KeepAlive(idx)
}

func BenchmarkSearchNodes20k(b *testing.B) {
	db := benchDB(b, 20000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := SearchNodesWithVectors(db, "洛必达 极限 导数", 20, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkIndexBuild20k(b *testing.B) {
	db := benchDB(b, 20000)
	docs := loadBenchDocs(b, db)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = retrieval.BuildIndex(docs)
	}
}

func BenchmarkIndexRank20k(b *testing.B) {
	db := benchDB(b, 20000)
	docs := loadBenchDocs(b, db)
	idx := retrieval.BuildIndex(docs)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = idx.RankHybrid("洛必达 极限 导数", nil, nil, 20)
	}
}
