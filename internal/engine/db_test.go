package engine_test

// Testes específicos do engine em disco. A suíte de contrato geral
// (storetest) fica em engine_test.go; aqui estão as coisas que só fazem
// sentido para um banco que grava em arquivo.

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/engine"
	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/record"
	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store"
)

// segmentFile devolve o caminho do arquivo de dados dentro de dir.
// (Mesmo nome da constante segmentName do pacote engine.)
func segmentFile(dir string) string { return filepath.Join(dir, "000001.seg") }

// openDB abre o banco em dir e garante que ele será fechado no fim do teste.
// Close pode ser chamado duas vezes, então fechar antes manualmente é seguro.
func openDB(t *testing.T, dir string, opts engine.Options) *engine.DB {
	t.Helper()
	db, err := engine.Open(dir, opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// mustGet falha o teste se Get der erro ou devolver valor diferente de want.
func mustGet(t *testing.T, db *engine.DB, key, want string) {
	t.Helper()
	got, err := db.Get([]byte(key))
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	if string(got) != want {
		t.Fatalf("Get(%q) = %q; quer %q", key, got, want)
	}
}

// mustBeMissing falha o teste se a chave existir.
func mustBeMissing(t *testing.T, db *engine.DB, key string) {
	t.Helper()
	if _, err := db.Get([]byte(key)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Get(%q): err = %v; quer ErrNotFound", key, err)
	}
}

// fileSize devolve o tamanho atual do arquivo de dados.
func fileSize(t *testing.T, dir string) int64 {
	t.Helper()
	st, err := os.Stat(segmentFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

// flipLastByte inverte os bits do último byte do arquivo (que pertence ao
// valor do último registro). Simula "bit rot" no disco.
func flipLastByte(t *testing.T, dir string) {
	t.Helper()
	f, err := os.OpenFile(segmentFile(dir), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	last := st.Size() - 1
	b := make([]byte, 1)
	if _, err := f.ReadAt(b, last); err != nil {
		t.Fatal(err)
	}
	b[0] ^= 0xFF
	if _, err := f.WriteAt(b, last); err != nil {
		t.Fatal(err)
	}
}

// Usa as opções padrão (SyncAlways = fsync a cada escrita) para garantir que
// o caminho "seguro" também funciona. Poucas operações, porque é mais lento.
func TestSyncAlwaysDefault(t *testing.T) {
	db := openDB(t, t.TempDir(), engine.Options{})
	for i := 0; i < 5; i++ {
		k := fmt.Sprintf("k%d", i)
		if err := db.Put([]byte(k), []byte("v"+k)); err != nil {
			t.Fatal(err)
		}
		mustGet(t, db, k, "v"+k)
	}
}

// SyncInterval ainda não existe: tem que dar erro claro, não fingir que funciona.
func TestSyncIntervalNotImplementedYet(t *testing.T) {
	_, err := engine.Open(t.TempDir(), engine.Options{SyncPolicy: engine.SyncInterval})
	if !errors.Is(err, engine.ErrNotImplemented) {
		t.Fatalf("err = %v; quer ErrNotImplemented", err)
	}
}

// Grava, apaga, sobrescreve, fecha, reabre e confere se o estado é o mesmo.
func TestPersistenceAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever}

	db := openDB(t, dir, opts)
	_ = db.Put([]byte("a"), []byte("1"))
	_ = db.Put([]byte("b"), []byte("2"))
	_ = db.Put([]byte("a"), []byte("1-novo")) // sobrescreve
	_ = db.Delete([]byte("b"))                // apaga
	_ = db.Put([]byte("c"), nil)              // valor vazio
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db = openDB(t, dir, opts)
	mustGet(t, db, "a", "1-novo")
	mustBeMissing(t, db, "b")
	mustGet(t, db, "c", "")
}

// Depois de reabrir, novas escritas precisam ir para o FIM do arquivo (e não
// por cima dos dados antigos). Testa se o offset foi reconstruído certo.
func TestAppendAfterReopen(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever}

	db := openDB(t, dir, opts)
	_ = db.Put([]byte("a"), []byte("1"))
	_ = db.Close()

	db = openDB(t, dir, opts)
	_ = db.Put([]byte("b"), []byte("2"))
	_ = db.Close()

	db = openDB(t, dir, opts)
	mustGet(t, db, "a", "1")
	mustGet(t, db, "b", "2")
}

// Apagar uma chave que não existe não pode escrever nada no arquivo.
func TestDeleteMissingWritesNothing(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, dir, engine.Options{SyncPolicy: engine.SyncNever})

	if err := db.Delete([]byte("nada")); err != nil {
		t.Fatal(err)
	}
	if got := fileSize(t, dir); got != 0 {
		t.Fatalf("arquivo tem %d bytes; quer 0", got)
	}

	// Já apagar uma chave que existe escreve o tombstone.
	_ = db.Put([]byte("k"), []byte("v"))
	before := fileSize(t, dir)
	_ = db.Delete([]byte("k"))
	if fileSize(t, dir) <= before {
		t.Fatal("Delete de chave existente deveria gravar um tombstone")
	}
}

// Depois de Close, tudo devolve ErrClosed, e Close de novo não dá erro.
func TestUseAfterClose(t *testing.T) {
	db := openDB(t, t.TempDir(), engine.Options{SyncPolicy: engine.SyncNever})
	_ = db.Put([]byte("k"), []byte("v"))
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if err := db.Put([]byte("k"), []byte("v")); !errors.Is(err, engine.ErrClosed) {
		t.Errorf("Put: err = %v; quer ErrClosed", err)
	}
	if _, err := db.Get([]byte("k")); !errors.Is(err, engine.ErrClosed) {
		t.Errorf("Get: err = %v; quer ErrClosed", err)
	}
	if err := db.Delete([]byte("k")); !errors.Is(err, engine.ErrClosed) {
		t.Errorf("Delete: err = %v; quer ErrClosed", err)
	}
	if err := db.Close(); err != nil {
		t.Errorf("segundo Close: err = %v; quer nil", err)
	}
}

// Chave/valor grandes demais são recusados SEM escrever nada e sem estragar
// o banco: o próximo Put continua funcionando e o arquivo reabre normalmente.
func TestLimitsRejectedWithoutTouchingDisk(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever}
	db := openDB(t, dir, opts)

	bigKey := make([]byte, record.MaxKeySize+1)
	bigVal := make([]byte, record.MaxValueSize+1)
	if err := db.Put(bigKey, []byte("v")); !errors.Is(err, record.ErrTooLarge) {
		t.Errorf("chave grande: err = %v; quer ErrTooLarge", err)
	}
	if err := db.Put([]byte("k"), bigVal); !errors.Is(err, record.ErrTooLarge) {
		t.Errorf("valor grande: err = %v; quer ErrTooLarge", err)
	}
	if got := fileSize(t, dir); got != 0 {
		t.Fatalf("arquivo tem %d bytes; quer 0", got)
	}

	if err := db.Put([]byte("ok"), []byte("v")); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	db = openDB(t, dir, opts)
	mustGet(t, db, "ok", "v")
}

// Se o arquivo for corrompido com o banco aberto, Get detecta pelo CRC e
// devolve erro, nunca um valor errado.
func TestGetDetectsCorruption(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, dir, engine.Options{SyncPolicy: engine.SyncNever})
	_ = db.Put([]byte("chave"), []byte("valor"))

	flipLastByte(t, dir)

	_, err := db.Get([]byte("chave"))
	if !errors.Is(err, record.ErrCorrupt) {
		t.Fatalf("err = %v; quer ErrCorrupt", err)
	}
}

// No M1, Open recusa um arquivo corrompido em vez de ignorar em silêncio.
// ATENÇÃO (M2): quando a recuperação de crash for implementada, a CAUDA
// truncada do segmento ativo passará a ser cortada automaticamente; este
// teste de corrupção deve continuar valendo para corrupção no meio do arquivo.
func TestOpenRejectsCorruptSegment(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever}
	db := openDB(t, dir, opts)
	_ = db.Put([]byte("chave"), []byte("valor"))
	_ = db.Close()

	flipLastByte(t, dir)

	_, err := engine.Open(dir, opts)
	if !errors.Is(err, record.ErrCorrupt) {
		t.Fatalf("err = %v; quer ErrCorrupt", err)
	}
}

// Teste "contra um modelo": faz milhares de operações aleatórias ao mesmo
// tempo no engine e num map simples do Go, reabrindo o banco de vez em
// quando, e confere que os dois sempre concordam. Acha bugs que testes
// escritos à mão não pensam em procurar.
func TestRandomOperationsMatchModel(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever}
	db := openDB(t, dir, opts)

	model := map[string]string{} // o "gabarito"
	rng := rand.New(rand.NewSource(1))

	// Poucas chaves, de propósito: força muitas sobrescritas e deletes.
	keys := make([]string, 20)
	for i := range keys {
		keys[i] = fmt.Sprintf("chave-%d", i)
	}

	// check compara a resposta do engine com o gabarito para uma chave.
	check := func(step int, k string) {
		t.Helper()
		got, err := db.Get([]byte(k))
		want, exists := model[k]
		switch {
		case !exists && !errors.Is(err, store.ErrNotFound):
			t.Fatalf("passo %d: Get(%q) = %q, %v; quer ErrNotFound", step, k, got, err)
		case exists && (err != nil || !bytes.Equal(got, []byte(want))):
			t.Fatalf("passo %d: Get(%q) = %q, %v; quer %q", step, k, got, err, want)
		}
	}

	for step := 0; step < 3000; step++ {
		k := keys[rng.Intn(len(keys))]

		switch n := rng.Intn(10); {
		case n < 3: // 30%: apagar
			if err := db.Delete([]byte(k)); err != nil {
				t.Fatal(err)
			}
			delete(model, k)
		case n == 3: // 10%: fechar e reabrir (testa o replay)
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db = openDB(t, dir, opts)
		default: // 60%: gravar um valor de tamanho variável
			v := fmt.Sprintf("v%d-%s", step, strings.Repeat("x", rng.Intn(50)))
			if err := db.Put([]byte(k), []byte(v)); err != nil {
				t.Fatal(err)
			}
			model[k] = v
		}
		check(step, k)
	}

	// No fim, reabre uma última vez e confere TODAS as chaves.
	_ = db.Close()
	db = openDB(t, dir, opts)
	for _, k := range keys {
		check(-1, k)
	}
}
