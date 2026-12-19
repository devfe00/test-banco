package engine_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/devfe00/test-banco/internal/engine"
	"github.com/devfe00/test-banco/internal/store"
)

// fuzzNumKeys é o tamanho do conjunto de chaves usado pelo fuzz. Poucas chaves
// fazem as mesmas chaves serem sobrescritas, apagadas e recriadas várias vezes,
// que é onde os bugs de índice e de rotação aparecem.
const fuzzNumKeys = 8

// fuzzOptions devolve as opções do engine para o fuzz: sem fsync (rápido) e
// segmento minúsculo, para que poucas operações já forcem rotação de segmentos.
func fuzzOptions() engine.Options {
	return engine.Options{
		SyncPolicy:     engine.SyncNever,
		MaxSegmentSize: 200,
		Logf:           func(format string, args ...any) {},
	}
}

// FuzzEngineModel interpreta os bytes de entrada como uma sequência de
// operações (Put, Delete, Get, PutIfAbsent e fechar/reabrir o banco) e executa
// cada uma no engine e num map simples usado como modelo. Depois de cada
// operação confere a chave tocada; no fim, reabre o banco e confere todas as
// chaves. Qualquer diferença entre o engine e o modelo é um bug.
func FuzzEngineModel(f *testing.F) {
	// Sementes: cada operação ocupa 3 bytes (opcode, chave, tamanho do valor).
	f.Add([]byte{0, 0, 5, 2, 0, 0, 1, 0, 0, 2, 0, 0})             // put, get, delete, get
	f.Add([]byte{0, 1, 30, 0, 1, 30, 0, 1, 30, 4, 0, 0, 2, 1, 0}) // rotação, reabre, get
	f.Add([]byte{3, 2, 4, 3, 2, 9, 1, 2, 0, 3, 2, 7, 2, 2, 0})    // putIfAbsent, delete, recria

	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		opts := fuzzOptions()

		db, err := engine.Open(dir, opts)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		// Fecha o banco que estiver aberto no fim (inclusive se o teste falhar no meio).
		t.Cleanup(func() { _ = db.Close() })

		model := map[string][]byte{}

		// check confere que o engine e o modelo concordam sobre a chave k.
		check := func(step int, k string) {
			t.Helper()
			got, err := db.Get([]byte(k))
			want, ok := model[k]
			switch {
			case !ok && !errors.Is(err, store.ErrNotFound):
				t.Fatalf("passo %d: Get(%q) = %q, %v; quer ErrNotFound", step, k, got, err)
			case ok && (err != nil || !bytes.Equal(got, want)):
				t.Fatalf("passo %d: Get(%q) = %q, %v; quer %q", step, k, got, err, want)
			}
		}

		// reopen fecha e reabre o banco, simulando um reinício limpo do processo.
		reopen := func(step int) {
			t.Helper()
			if err := db.Close(); err != nil {
				t.Fatalf("passo %d: Close: %v", step, err)
			}
			db, err = engine.Open(dir, opts)
			if err != nil {
				t.Fatalf("passo %d: Open após reabrir: %v", step, err)
			}
		}

		for i := 0; i+2 < len(data); i += 3 {
			step := i / 3
			op := data[i] % 5
			k := fmt.Sprintf("k%d", data[i+1]%fuzzNumKeys)
			// O valor carrega o número do passo para que toda escrita seja
			// única: assim uma leitura que devolva uma versão antiga é detectada.
			val := []byte(fmt.Sprintf("%d:", step))
			val = append(val, bytes.Repeat([]byte{'x'}, int(data[i+2]%41))...)

			switch op {
			case 0: // Put
				if err := db.Put([]byte(k), val); err != nil {
					t.Fatalf("passo %d: Put(%q): %v", step, k, err)
				}
				model[k] = val
			case 1: // Delete
				if err := db.Delete([]byte(k)); err != nil {
					t.Fatalf("passo %d: Delete(%q): %v", step, k, err)
				}
				delete(model, k)
			case 2: // Get (só confere, abaixo)
			case 3: // PutIfAbsent
				err := db.PutIfAbsent([]byte(k), val)
				if _, exists := model[k]; exists {
					if !errors.Is(err, store.ErrAlreadyExists) {
						t.Fatalf("passo %d: PutIfAbsent(%q) = %v; quer ErrAlreadyExists", step, k, err)
					}
				} else {
					if err != nil {
						t.Fatalf("passo %d: PutIfAbsent(%q): %v", step, k, err)
					}
					model[k] = val
				}
			case 4: // fechar e reabrir
				reopen(step)
			}
			check(step, k)
		}

		// No fim, reabre e confere TODAS as chaves, não só a última tocada.
		reopen(-1)
		for i := 0; i < fuzzNumKeys; i++ {
			check(-1, fmt.Sprintf("k%d", i))
		}
		if err := db.Healthy(); err != nil {
			t.Fatalf("banco ficou quebrado: %v", err)
		}
	})
}
