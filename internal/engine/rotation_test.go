package engine_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devfe00/test-banco/internal/engine"
	"github.com/devfe00/test-banco/internal/record"
	"github.com/devfe00/test-banco/internal/store"
)

func segmentPath(dir string, id int) string {
	return filepath.Join(dir, fmt.Sprintf("%06d.seg", id))
}

func TestRotationCreatesSegmentsAndPreservesData(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{
		SyncPolicy:     engine.SyncNever,
		MaxSegmentSize: 120,
	}

	db := openDB(t, dir, opts)
	for i := 0; i < 25; i++ {
		k := fmt.Sprintf("chave-%02d", i)
		v := fmt.Sprintf("valor-%02d-%s", i, strings.Repeat("a", 20))
		if err := db.Put([]byte(k), []byte(v)); err != nil {
			t.Fatalf("Put(%s): %v", k, err)
		}
	}

	// Sobrescreve e apaga chaves que já estavam em segmentos anteriores.
	if err := db.Put([]byte("chave-01"), []byte("atualizado-01")); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete([]byte("chave-02")); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(segmentPath(dir, 2)); err != nil {
		t.Fatalf("esperava ao menos o segmento 000002.seg criado: %v", err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reabre e confere tudo após reconstruir o índice de múltiplos segmentos.
	db = openDB(t, dir, opts)
	mustGet(t, db, "chave-01", "atualizado-01")
	mustBeMissing(t, db, "chave-02")
	for i := 3; i < 25; i++ {
		k := fmt.Sprintf("chave-%02d", i)
		v := fmt.Sprintf("valor-%02d-%s", i, strings.Repeat("a", 20))
		mustGet(t, db, k, v)
	}
}

func TestOldSegmentCorruptionRefusesOpenEvenWithoutStrict(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{
		SyncPolicy:     engine.SyncNever,
		MaxSegmentSize: 90,
	}

	db := openDB(t, dir, opts)
	for i := 0; i < 15; i++ {
		k := fmt.Sprintf("k-%d", i)
		v := strings.Repeat("v", 25)
		if err := db.Put([]byte(k), []byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Estraga o último byte do primeiro segmento (imutável).
	seg1 := segmentPath(dir, 1)
	b, err := os.ReadFile(seg1)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 {
		t.Fatal("000001.seg está vazio; aumente os registros do teste")
	}
	b[len(b)-1] ^= 0xFF
	if err := os.WriteFile(seg1, b, 0o644); err != nil {
		t.Fatal(err)
	}

	var l logs
	_, err = engine.Open(dir, engine.Options{
		SyncPolicy:     engine.SyncNever,
		MaxSegmentSize: 90,
		Strict:         false,
		Logf:           l.Logf,
	})
	if err == nil {
		t.Fatal("esperava erro ao abrir com segmento antigo corrompido")
	}
	if !errors.Is(err, record.ErrCorrupt) && !errors.Is(err, record.ErrTruncated) {
		t.Fatalf("err = %v; esperava ErrCorrupt ou ErrTruncated", err)
	}
}

func TestRotationRandomMatchesModel(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{
		SyncPolicy:     engine.SyncNever,
		MaxSegmentSize: 150,
	}

	db := openDB(t, dir, opts)
	model := map[string]string{}
	rng := rand.New(rand.NewSource(42))

	keys := make([]string, 25)
	for i := range keys {
		keys[i] = fmt.Sprintf("item-%d", i)
	}

	check := func(step int, k string) {
		t.Helper()
		got, err := db.Get([]byte(k))
		want, ok := model[k]
		switch {
		case !ok && !errors.Is(err, store.ErrNotFound):
			t.Fatalf("passo %d: Get(%q) = %q, %v; quer ErrNotFound", step, k, got, err)
		case ok && (err != nil || !bytes.Equal(got, []byte(want))):
			t.Fatalf("passo %d: Get(%q) = %q, %v; quer %q", step, k, got, err, want)
		}
	}

	for step := 0; step < 1500; step++ {
		k := keys[rng.Intn(len(keys))]
		switch n := rng.Intn(10); {
		case n < 2:
			if err := db.Delete([]byte(k)); err != nil {
				t.Fatal(err)
			}
			delete(model, k)
		case n == 2:
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db = openDB(t, dir, opts)
		default:
			v := fmt.Sprintf("v-%d-%s", step, strings.Repeat("z", rng.Intn(40)))
			if err := db.Put([]byte(k), []byte(v)); err != nil {
				t.Fatal(err)
			}
			model[k] = v
		}
		check(step, k)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openDB(t, dir, opts)
	for _, k := range keys {
		check(-1, k)
	}
}
