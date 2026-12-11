package engine_test

// Testes da recuperação de crash (M2.1): o que acontece quando o banco é
// aberto e o FIM do arquivo está incompleto ou estragado.
//
// Cenário real que isso simula: o processo (ou a máquina) caiu NO MEIO de uma
// escrita, deixando o último registro pela metade. O banco precisa reabrir
// sozinho, sem perder nada do que foi gravado antes e sem aceitar lixo.
//
// Os helpers openDB, mustGet, mustBeMissing, fileSize, flipLastByte e
// segmentFile estão em db_test.go (mesmo pacote de teste).

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/devfe00/test-banco/internal/engine"
	"github.com/devfe00/test-banco/internal/record"
)

// logs guarda as mensagens que o engine mandaria para o log, para os testes
// poderem conferir QUANDO e O QUE foi avisado (e evitar barulho na tela).
type logs struct{ msgs []string }

// Logf tem a assinatura de engine.Options.Logf: formata e guarda a mensagem.
func (l *logs) Logf(format string, args ...any) {
	l.msgs = append(l.msgs, fmt.Sprintf(format, args...))
}

// openWith abre o banco em dir capturando o log em l. strict liga o modo Strict.
func openWith(t *testing.T, dir string, l *logs, strict bool) *engine.DB {
	t.Helper()
	return openDB(t, dir, engine.Options{
		SyncPolicy: engine.SyncNever,
		Strict:     strict,
		Logf:       l.Logf,
	})
}

// writeSegment cria um diretório novo contendo um arquivo de dados com
// exatamente o conteúdo dado, e devolve o diretório. Serve para fabricar
// "arquivos que sobraram depois de um crash".
func writeSegment(t *testing.T, content []byte) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(segmentFile(dir), content, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// expectOneDiscardMessage confere que o log tem UMA mensagem dizendo que
// foram descartados exatamente n bytes.
func expectOneDiscardMessage(t *testing.T, l *logs, n int64) {
	t.Helper()
	want := fmt.Sprintf(" %d bytes inválidos", n)
	if len(l.msgs) != 1 || !strings.Contains(l.msgs[0], want) {
		t.Fatalf("log = %q; quer 1 mensagem contendo %q", l.msgs, want)
	}
}

// Corta o arquivo em CADA byte do último registro (como se o crash tivesse
// acontecido em qualquer ponto da escrita) e confere que o banco reabre,
// mantém os registros anteriores, descarta o pedaço e continua utilizável.
func TestRecoverTruncatedTailAtEveryByte(t *testing.T) {
	// Monta o arquivo "de referência" com 3 registros e anota os tamanhos.
	refDir := t.TempDir()
	db := openDB(t, refDir, engine.Options{SyncPolicy: engine.SyncNever})
	_ = db.Put([]byte("a"), []byte("1"))
	_ = db.Put([]byte("b"), []byte("22"))
	goodSize := fileSize(t, refDir) // fim do último registro que deve sobreviver
	_ = db.Put([]byte("c"), []byte("333"))
	fullSize := fileSize(t, refDir)
	_ = db.Close()

	data, err := os.ReadFile(segmentFile(refDir))
	if err != nil {
		t.Fatal(err)
	}

	// cut = quantos bytes do arquivo "sobraram" depois do crash.
	// cut == goodSize significa que o registro c nem começou a ser gravado.
	for cut := goodSize; cut < fullSize; cut++ {
		dir := writeSegment(t, data[:cut])

		var l logs
		db := openWith(t, dir, &l, false)
		mustGet(t, db, "a", "1")
		mustGet(t, db, "b", "22")
		mustBeMissing(t, db, "c")

		// O arquivo foi cortado de volta para o fim do último registro bom.
		if got := fileSize(t, dir); got != goodSize {
			t.Fatalf("corte %d: arquivo ficou com %d bytes; quer %d", cut, got, goodSize)
		}

		// Avisou no log só se realmente havia algo para descartar.
		if discarded := cut - goodSize; discarded == 0 {
			if len(l.msgs) != 0 {
				t.Fatalf("corte %d: não devia avisar nada, log = %q", cut, l.msgs)
			}
		} else {
			expectOneDiscardMessage(t, &l, discarded)
		}

		// O banco continua utilizável e o que grava depois sobrevive a reabrir.
		if err := db.Put([]byte("d"), []byte("4444")); err != nil {
			t.Fatalf("corte %d: Put depois de recuperar: %v", cut, err)
		}
		_ = db.Close()

		var l2 logs
		db = openWith(t, dir, &l2, false)
		mustGet(t, db, "a", "1")
		mustGet(t, db, "b", "22")
		mustGet(t, db, "d", "4444")
		mustBeMissing(t, db, "c")
		// Recuperar é uma vez só: a segunda abertura já encontra tudo limpo.
		if len(l2.msgs) != 0 {
			t.Fatalf("corte %d: reabertura não devia avisar nada, log = %q", cut, l2.msgs)
		}
		_ = db.Close()
	}
}

// Lixo no fim do arquivo (bytes aleatórios, zeros, meio cabeçalho) também é
// cortado. Zeros são comuns quando o sistema de arquivos aumentou o arquivo
// mas o conteúdo não chegou a ser gravado.
func TestRecoverGarbageTail(t *testing.T) {
	refDir := t.TempDir()
	db := openDB(t, refDir, engine.Options{SyncPolicy: engine.SyncNever})
	_ = db.Put([]byte("a"), []byte("1"))
	_ = db.Put([]byte("b"), []byte("22"))
	_ = db.Close()

	data, err := os.ReadFile(segmentFile(refDir))
	if err != nil {
		t.Fatal(err)
	}
	goodSize := int64(len(data))

	garbages := map[string][]byte{
		"bytes-aleatorios": bytes.Repeat([]byte{0xAB}, 37),
		"zeros":            make([]byte, 100),
		"meio-cabecalho":   {0x01},
	}
	for name, garbage := range garbages {
		t.Run(name, func(t *testing.T) {
			content := append(append([]byte(nil), data...), garbage...)
			dir := writeSegment(t, content)

			var l logs
			db := openWith(t, dir, &l, false)
			mustGet(t, db, "a", "1")
			mustGet(t, db, "b", "22")

			if got := fileSize(t, dir); got != goodSize {
				t.Fatalf("arquivo ficou com %d bytes; quer %d", got, goodSize)
			}
			expectOneDiscardMessage(t, &l, int64(len(garbage)))
		})
	}
}

// Último registro inteiro, mas com um byte estragado (CRC não bate): também é
// descartado, e os anteriores ficam.
func TestRecoverCorruptLastRecord(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, dir, engine.Options{SyncPolicy: engine.SyncNever})
	_ = db.Put([]byte("a"), []byte("1"))
	goodSize := fileSize(t, dir)
	_ = db.Put([]byte("b"), []byte("22"))
	badSize := fileSize(t, dir)
	_ = db.Close()

	flipLastByte(t, dir)

	var l logs
	db = openWith(t, dir, &l, false)
	mustGet(t, db, "a", "1")
	mustBeMissing(t, db, "b")
	if got := fileSize(t, dir); got != goodSize {
		t.Fatalf("arquivo ficou com %d bytes; quer %d", got, goodSize)
	}
	expectOneDiscardMessage(t, &l, badSize-goodSize)
}

// No modo Strict o banco recusa abrir com o fim estragado E NÃO MEXE no
// arquivo (quem opera pode querer inspecionar ou restaurar um backup antes).
func TestStrictRefusesBadTailAndNeverTouchesFile(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, dir, engine.Options{SyncPolicy: engine.SyncNever})
	_ = db.Put([]byte("a"), []byte("1"))
	_ = db.Put([]byte("b"), []byte("22"))
	_ = db.Close()

	data, err := os.ReadFile(segmentFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	cut := data[:len(data)-3] // corta os 3 últimos bytes do registro b
	strictDir := writeSegment(t, cut)

	var l logs
	_, err = engine.Open(strictDir, engine.Options{
		SyncPolicy: engine.SyncNever,
		Strict:     true,
		Logf:       l.Logf,
	})
	if !errors.Is(err, record.ErrTruncated) {
		t.Fatalf("err = %v; quer ErrTruncated", err)
	}
	if got := fileSize(t, strictDir); got != int64(len(cut)) {
		t.Fatalf("Strict alterou o arquivo: %d bytes; quer %d", got, len(cut))
	}
	if len(l.msgs) != 0 {
		t.Fatalf("Strict não devia descartar nada, log = %q", l.msgs)
	}
}
