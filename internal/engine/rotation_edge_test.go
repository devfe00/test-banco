package engine_test

// Casos de borda da rotação de segmentos e da abertura com vários arquivos.
// Completa rotation_test.go. Reaproveita os helpers de db_test.go,
// recovery_test.go e rotation_test.go (openDB, mustGet, mustBeMissing, logs,
// openWith, expectOneDiscardMessage, segmentPath).
//
// Conta usada em vários testes: o registro de uma chave "kNN" (3 bytes) com
// valor de 30 bytes ocupa 13 (cabeçalho) + 3 + 30 = 46 bytes.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/devfe00/test-banco/internal/engine"
	"github.com/devfe00/test-banco/internal/record"
)

// segNameRe reconhece nomes de segmento válidos (6 dígitos + .seg).
var segNameRe = regexp.MustCompile(`^\d{6}\.seg$`)

// listSegs devolve, em ordem, os nomes dos arquivos de segmento que existem em dir.
func listSegs(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if segNameRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// sizeOf devolve o tamanho em bytes do arquivo path.
func sizeOf(t *testing.T, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

// value30 é o valor padrão de 30 bytes usado nos testes.
var value30 = strings.Repeat("v", 30)

// fillSegments grava n registros "k00", "k01", ... (valor de 30 bytes cada) e
// fecha o banco. Com MaxSegmentSize = 100 cabem 2 registros por segmento
// (46 + 46 = 92), então n = 20 gera 10 segmentos.
func fillSegments(t *testing.T, dir string, n int, opts engine.Options) {
	t.Helper()
	db := openDB(t, dir, opts)
	for i := 0; i < n; i++ {
		if err := db.Put([]byte(fmt.Sprintf("k%02d", i)), []byte(value30)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// Nenhum segmento passa do limite, e a conta de registros por segmento bate.
func TestSegmentsStayWithinMaxSize(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever, MaxSegmentSize: 100}
	fillSegments(t, dir, 20, opts)

	segs := listSegs(t, dir)
	if len(segs) != 10 {
		t.Fatalf("segmentos = %v; quer 10 (2 registros por segmento)", segs)
	}
	for _, name := range segs {
		if got := sizeOf(t, filepath.Join(dir, name)); got > 100 {
			t.Errorf("%s tem %d bytes; o limite é 100", name, got)
		}
	}
}

// Um registro maior que o limite ganha um segmento só para ele, e o primeiro
// registro nunca deixa um segmento vazio para trás.
func TestOversizedRecordGetsItsOwnSegment(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever, MaxSegmentSize: 50}
	big := strings.Repeat("B", 200)

	db := openDB(t, dir, opts)

	// 1) Primeiro registro já é maior que o limite: vai para o 000001.seg e
	// NÃO pode sobrar um segmento vazio antes dele.
	if err := db.Put([]byte("big1"), []byte(big)); err != nil {
		t.Fatal(err)
	}
	if segs := listSegs(t, dir); len(segs) != 1 {
		t.Fatalf("segmentos = %v; quer só 000001.seg", segs)
	}

	// 2) Um registro pequeno depois dele não cabe: rotaciona.
	if err := db.Put([]byte("s"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	// 3) Outro grande: o segmento atual tem dados, então rotaciona de novo.
	if err := db.Put([]byte("big2"), []byte(big)); err != nil {
		t.Fatal(err)
	}

	if segs := listSegs(t, dir); len(segs) != 3 {
		t.Fatalf("segmentos = %v; quer 3", segs)
	}
	// O segmento do primeiro registro grande contém só ele: 13 + 4 + 200.
	if got := sizeOf(t, segmentPath(dir, 1)); got != 13+4+200 {
		t.Fatalf("000001.seg tem %d bytes; quer %d", got, 13+4+200)
	}

	_ = db.Close()
	db = openDB(t, dir, opts)
	mustGet(t, db, "big1", big)
	mustGet(t, db, "s", "1")
	mustGet(t, db, "big2", big)
}

// Rotação com a política padrão (fsync a cada escrita): exercita o fsync do
// segmento antigo e o fsync do diretório ao criar o próximo. Os outros testes
// de rotação usam SyncNever e não passam por esse caminho.
func TestRotationWithSyncAlways(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{MaxSegmentSize: 100} // SyncPolicy zero = SyncAlways
	fillSegments(t, dir, 12, opts)

	if segs := listSegs(t, dir); len(segs) != 6 {
		t.Fatalf("segmentos = %v; quer 6", segs)
	}

	db := openDB(t, dir, opts)
	for i := 0; i < 12; i++ {
		mustGet(t, db, fmt.Sprintf("k%02d", i), value30)
	}
}

// Segmento antigo cortado no meio de um registro: o banco recusa abrir (mesmo
// sem Strict), NÃO altera o arquivo, e não deixa o lock preso.
func TestOldSegmentTruncatedRefusesOpenAndIsNotModified(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever, MaxSegmentSize: 100}
	fillSegments(t, dir, 20, opts)

	seg1 := segmentPath(dir, 1)
	data, err := os.ReadFile(seg1)
	if err != nil {
		t.Fatal(err)
	}
	cut := data[:len(data)-3]
	if err := os.WriteFile(seg1, cut, 0o644); err != nil {
		t.Fatal(err)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		_, err := engine.Open(dir, opts)
		if !errors.Is(err, record.ErrTruncated) {
			t.Fatalf("tentativa %d: err = %v; quer ErrTruncated", attempt, err)
		}
		// Na 2ª tentativa, se o Open anterior deixasse o lock preso, o erro seria ErrLocked.
		if errors.Is(err, engine.ErrLocked) {
			t.Fatalf("tentativa %d: o lock ficou preso depois do Open falhar", attempt)
		}
	}

	after, err := os.ReadFile(seg1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, cut) {
		t.Fatalf("o segmento antigo foi alterado: %d bytes; quer %d", len(after), len(cut))
	}
}

// Com vários segmentos, o ÚLTIMO continua sendo recuperado como no M2.1:
// corta o registro quebrado, avisa no log e mantém todo o resto.
func TestActiveSegmentRecoveryWithManySegments(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever, MaxSegmentSize: 100}
	fillSegments(t, dir, 20, opts)

	segs := listSegs(t, dir)
	last := filepath.Join(dir, segs[len(segs)-1])
	data, err := os.ReadFile(last)
	if err != nil {
		t.Fatal(err)
	}
	// Tira os 3 últimos bytes: o registro k19 (46 bytes) fica com 43.
	if err := os.WriteFile(last, data[:len(data)-3], 0o644); err != nil {
		t.Fatal(err)
	}

	var l logs
	db := openDB(t, dir, engine.Options{
		SyncPolicy:     engine.SyncNever,
		MaxSegmentSize: 100,
		Logf:           l.Logf,
	})
	for i := 0; i < 19; i++ {
		mustGet(t, db, fmt.Sprintf("k%02d", i), value30)
	}
	mustBeMissing(t, db, "k19")
	expectOneDiscardMessage(t, &l, 43)
}

// Segmento sumiu no meio (ex.: 1, 2, 4): dados teriam sido perdidos em
// silêncio, então o banco recusa abrir.
func TestMissingMiddleSegmentRefusesOpen(t *testing.T) {
	dir := t.TempDir()
	opts := engine.Options{SyncPolicy: engine.SyncNever, MaxSegmentSize: 100}
	fillSegments(t, dir, 20, opts)

	if err := os.Remove(segmentPath(dir, 2)); err != nil {
		t.Fatal(err)
	}

	_, err := engine.Open(dir, opts)
	if !errors.Is(err, engine.ErrMissingSegment) {
		t.Fatalf("err = %v; quer ErrMissingSegment", err)
	}
	// A mensagem precisa dizer onde está o buraco.
	if !strings.Contains(err.Error(), "000001.seg") || !strings.Contains(err.Error(), "000003.seg") {
		t.Fatalf("mensagem não cita os segmentos vizinhos: %v", err)
	}
}

// Arquivos que não são segmentos (nome fora do padrão, lixo no diretório) são
// ignorados, não derrubam o Open e não são apagados.
func TestUnrelatedFilesAreIgnored(t *testing.T) {
	dir := t.TempDir()
	junk := []string{"README.txt", "1.seg", "abc.seg", "0000001.seg", "000002.seg.bak"}
	for _, name := range junk {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("nao sou segmento"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db := openDB(t, dir, engine.Options{SyncPolicy: engine.SyncNever})
	if err := db.Put([]byte("k"), []byte("v")); err != nil {
		t.Fatal(err)
	}
	mustGet(t, db, "k", "v")
	_ = db.Close()

	for _, name := range junk {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != "nao sou segmento" {
			t.Errorf("%s foi alterado ou apagado: %q, %v", name, got, err)
		}
	}
	if segs := listSegs(t, dir); len(segs) != 1 || segs[0] != "000001.seg" {
		t.Fatalf("segmentos = %v; quer só 000001.seg", segs)
	}
}
