package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestReopenKeepsDataAndSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "dudu.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNote(ctx, "oi"); err != nil {
		t.Fatal(err)
	}
	st.Close()

	st, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	notes, err := st.Notes(ctx, "", 10)
	if err != nil || len(notes) != 1 {
		t.Fatalf("notas = %v, %v", notes, err)
	}
	var v int
	st.db.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&v)
	if v != len(migrations) {
		t.Errorf("versão = %d", v)
	}
}
