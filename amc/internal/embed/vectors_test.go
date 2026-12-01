package embed

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestClearVectors(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE node (id INTEGER PRIMARY KEY, embedding BLOB, embedding_model TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO node (id, embedding, embedding_model) VALUES (1, x'0000803f', 'bge-small-zh-v1.5')`); err != nil {
		t.Fatal(err)
	}
	if err := ClearVectors(db); err != nil {
		t.Fatalf("clear vectors: %v", err)
	}
	var embedding []byte
	var model string
	if err := db.QueryRow(`SELECT embedding, embedding_model FROM node WHERE id=1`).Scan(&embedding, &model); err != nil {
		t.Fatal(err)
	}
	if embedding != nil {
		t.Fatalf("expected NULL embedding, got %v", embedding)
	}
	if model != "" {
		t.Fatalf("expected empty model, got %q", model)
	}
}
