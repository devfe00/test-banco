package engine_test

import (
	"errors"
	"testing"

	"github.com/devfe00/test-banco/internal/engine"
	"github.com/devfe00/test-banco/internal/store"
)

// TestPutIfAbsentPersistsAcrossReopenAndHealthyCheck verifica a criação condicional e o estado saudável do engine.
func TestPutIfAbsentPersistsAcrossReopenAndHealthyCheck(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncAlways}

	db, err := engine.Open(dir, opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	if err := db.Healthy(); err != nil {
		t.Fatalf("esperava banco saudável, obteve: %v", err)
	}

	if err := db.PutIfAbsent([]byte("link1"), []byte("https://a.dev")); err != nil {
		t.Fatalf("PutIfAbsent inicial: %v", err)
	}

	if err := db.PutIfAbsent([]byte("link1"), []byte("https://b.dev")); !errors.Is(err, store.ErrAlreadyExists) {
		t.Fatalf("esperava ErrAlreadyExists, obteve: %v", err)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if err := db.Healthy(); !errors.Is(err, engine.ErrClosed) {
		t.Fatalf("esperava ErrClosed após Close, obteve: %v", err)
	}

	reopened, err := engine.Open(dir, opts)
	if err != nil {
		t.Fatalf("Open após reabrir: %v", err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}()

	if err := reopened.PutIfAbsent([]byte("link1"), []byte("https://c.dev")); !errors.Is(err, store.ErrAlreadyExists) {
		t.Fatalf("esperava ErrAlreadyExists após reabrir, obteve: %v", err)
	}
	mustGet(t, reopened, "link1", "https://a.dev")
}
