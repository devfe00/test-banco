package engine_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/devfe00/test-banco/internal/engine"
)

func TestDirectoryLockPreventsConcurrentOpenAndReleasesOnClose(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever}

	db1, err := engine.Open(dir, opts)
	if err != nil {
		t.Fatalf("abrindo db1: %v", err)
	}

	if err := db1.Put([]byte("k1"), []byte("v1")); err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Segunda abertura no mesmo diretório deve falhar com ErrLocked.
	if _, err := engine.Open(dir, opts); !errors.Is(err, engine.ErrLocked) {
		t.Fatalf("esperava ErrLocked ao abrir diretório já travado, obteve: %v", err)
	}

	// Após fechar db1, o lock deve ser liberado e permitir nova abertura.
	if err := db1.Close(); err != nil {
		t.Fatalf("fechando db1: %v", err)
	}

	db2, err := engine.Open(dir, opts)
	if err != nil {
		t.Fatalf("abrindo db2 após Close: %v", err)
	}
	defer func() {
		if err := db2.Close(); err != nil {
			t.Fatal(err)
		}
	}()

	mustGet(t, db2, "k1", "v1")
}

func TestOpenCleansOrphanTempFiles(t *testing.T) {
	dir := t.TempDir()
	tmpPath := filepath.Join(dir, "000001.seg.tmp")
	if err := os.WriteFile(tmpPath, []byte("lixo-temporario"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := engine.Open(dir, engine.Options{SyncPolicy: engine.SyncNever})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}()

	if _, err := os.Stat(tmpPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("esperava remoção de %s, stat err = %v", tmpPath, err)
	}
}
