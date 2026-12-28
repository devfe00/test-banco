package engine_test

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devfe00/test-banco/internal/engine"
	"github.com/devfe00/test-banco/internal/store"
)

// Variáveis de ambiente que o teste pai usa para configurar o processo filho.
const (
	killHelperDirEnv   = "KVDB_KILL_HELPER_DIR"   // diretório do banco
	killHelperStartEnv = "KVDB_KILL_HELPER_START" // índice da primeira chave a gravar
)

// killOptions devolve as opções usadas pelo pai e pelo filho: fsync a cada
// escrita (como em produção) e segmentos pequenos, para que a rotação de
// segmentos aconteça com frequência e também possa ser interrompida pelo kill.
func killOptions() engine.Options {
	return engine.Options{
		SyncPolicy:     engine.SyncAlways,
		MaxSegmentSize: 64 << 10,
	}
}

// killKey devolve a chave de número i ("k000042").
func killKey(i int) []byte { return []byte(fmt.Sprintf("k%06d", i)) }

// killValue devolve o valor de número i. É determinístico (depende só de i),
// então o pai consegue conferir qualquer valor sem que o filho precise
// contá-lo. Os tamanhos variam, e um a cada sete valores tem 30 KB, para que o
// kill às vezes pegue uma escrita grande pela metade.
func killValue(i int) []byte {
	size := 1 + (i*37)%2000
	if i%7 == 0 {
		size = 30000
	}
	prefix := []byte(fmt.Sprintf("valor-%06d-", i))
	return bytes.Repeat(prefix, size/len(prefix)+1)[:size]
}

// TestKillHelperProcess NÃO é um teste de verdade: é o programa do processo
// filho. Só faz algo quando o pai define KVDB_KILL_HELPER_DIR. Ele abre o
// banco e grava chaves em sequência sem parar; depois de cada Put que
// retornou sucesso imprime "ack N" na saída. Nunca termina sozinho: o pai o mata.
func TestKillHelperProcess(t *testing.T) {
	dir := os.Getenv(killHelperDirEnv)
	if dir == "" {
		t.Skip("processo auxiliar: só roda quando chamado por TestKillNoMeioDaEscrita")
	}
	start, err := strconv.Atoi(os.Getenv(killHelperStartEnv))
	if err != nil {
		fmt.Fprintf(os.Stderr, "índice inicial inválido: %v\n", err)
		os.Exit(2)
	}
	db, err := engine.Open(dir, killOptions())
	if err != nil {
		fmt.Fprintf(os.Stderr, "Open: %v\n", err)
		os.Exit(2)
	}
	for i := start; ; i++ {
		if err := db.Put(killKey(i), killValue(i)); err != nil {
			fmt.Fprintf(os.Stderr, "Put(%d): %v\n", i, err)
			os.Exit(3)
		}
		// O ack só sai depois que o Put retornou: é a promessa feita ao "cliente".
		fmt.Printf("ack %d\n", i)
	}
}

// killChild sobe o processo filho gravando a partir da chave start, espera ele
// confirmar pelo menos target escritas, e então o mata de forma abrupta
// (SIGKILL no Unix, TerminateProcess no Windows) depois de um atraso aleatório,
// para que o kill caia no meio de uma escrita. Devolve o índice da última
// chave que o filho confirmou (ack) antes de morrer.
func killChild(t *testing.T, exe, dir string, start, target int, delay time.Duration) int {
	t.Helper()

	cmd := exec.Command(exe, "-test.run=^TestKillHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(),
		killHelperDirEnv+"="+dir,
		killHelperStartEnv+"="+strconv.Itoa(start),
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Garante que o filho não sobra vivo se o teste falhar no meio, e que um
	// filho travado não prende o teste para sempre.
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	watchdog := time.AfterFunc(60*time.Second, func() { _ = cmd.Process.Kill() })
	defer watchdog.Stop()

	lastAck := start - 1
	acked := 0
	killScheduled := false

	rd := bufio.NewReader(out)
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			break // fim da saída: o filho morreu. Uma linha cortada sem \n é descartada.
		}
		if !strings.HasPrefix(line, "ack ") {
			continue
		}
		idx, convErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "ack ")))
		if convErr != nil {
			continue
		}
		if idx != lastAck+1 {
			t.Fatalf("ack fora de ordem: veio %d, esperava %d", idx, lastAck+1)
		}
		lastAck = idx
		acked++

		if acked >= target && !killScheduled {
			killScheduled = true
			time.AfterFunc(delay, func() { _ = cmd.Process.Kill() })
		}
	}
	_ = cmd.Wait() // o erro "signal: killed" é o esperado

	if acked < target {
		t.Fatalf("o filho morreu antes de confirmar %d escritas (confirmou %d). stderr do filho:\n%s",
			target, acked, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Logf("stderr do filho:\n%s", stderr.String())
	}
	return lastAck
}

// killVerifyPrefix confere o estado do banco depois do kill. Como o filho grava
// em ordem, as chaves que existem têm que ser exatamente k0, k1, ..., k(m-1),
// sem buracos, todas com o valor correto, e m não pode ser menor que minKeys
// (tudo que o filho confirmou com ack tem que ter sobrevivido). Devolve m.
func killVerifyPrefix(t *testing.T, db *engine.DB, minKeys int) int {
	t.Helper()

	m := 0
	for {
		got, err := db.Get(killKey(m))
		if errors.Is(err, store.ErrNotFound) {
			break
		}
		if err != nil {
			t.Fatalf("Get(%s): %v", killKey(m), err)
		}
		if want := killValue(m); !bytes.Equal(got, want) {
			t.Fatalf("Get(%s) devolveu um valor errado (%d bytes; esperava %d)", killKey(m), len(got), len(want))
		}
		m++
	}
	if m < minKeys {
		t.Fatalf("PERDEU DADOS: só %d chaves legíveis em sequência, mas %d tinham sido confirmadas (ack)", m, minKeys)
	}
	// Nada pode existir depois do primeiro buraco.
	for j := m + 1; j <= m+20; j++ {
		if _, err := db.Get(killKey(j)); err == nil {
			t.Fatalf("a chave %s existe, mas a %s (anterior) não: buraco no log", killKey(j), killKey(m))
		}
	}
	return m
}

// TestKillNoMeioDaEscrita mata um processo de verdade no meio de gravações,
// várias vezes seguidas no mesmo diretório, e confere que o banco: (1) reabre
// sozinho; (2) não perdeu nenhuma escrita que já tinha sido confirmada; (3) não
// devolve nenhum valor errado; (4) aceita novas escritas depois da recuperação.
func TestKillNoMeioDaEscrita(t *testing.T) {
	if testing.Short() {
		t.Skip("teste lento (sobe processos filhos); pulado com -short")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	seed := time.Now().UnixNano()
	t.Logf("seed: %d", seed)
	rng := rand.New(rand.NewSource(seed))

	// Conta quantas rodadas precisaram cortar um pedaço de registro incompleto
	// no fim do arquivo (aviso "bytes inválidos descartados" do engine).
	recoveries := 0
	opts := killOptions()
	opts.Logf = func(format string, args ...any) {
		t.Logf(format, args...)
		if strings.Contains(format, "descartados") {
			recoveries++
		}
	}

	const rounds = 5
	next := 0 // primeira chave que o próximo filho vai gravar
	for round := 0; round < rounds; round++ {
		target := 20 + rng.Intn(40)
		delay := time.Duration(rng.Intn(3000)) * time.Microsecond

		lastAck := killChild(t, exe, dir, next, target, delay)

		db, err := engine.Open(dir, opts)
		if err != nil {
			t.Fatalf("rodada %d: Open depois do kill falhou: %v", round, err)
		}
		t.Cleanup(func() { _ = db.Close() })

		m := killVerifyPrefix(t, db, lastAck+1)
		t.Logf("rodada %d: %d confirmadas, %d chaves legíveis (%d a mais que as confirmadas)",
			round, lastAck+1, m, m-(lastAck+1))

		// Depois da recuperação o banco tem que continuar aceitando escrita.
		if err := db.Put([]byte(fmt.Sprintf("apos-crash-%d", round)), []byte("ok")); err != nil {
			t.Fatalf("rodada %d: Put depois da recuperação: %v", round, err)
		}
		if err := db.Healthy(); err != nil {
			t.Fatalf("rodada %d: banco ficou quebrado: %v", round, err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("rodada %d: Close: %v", round, err)
		}
		next = m
	}
	t.Logf("recuperação de fim de arquivo em %d de %d rodadas", recoveries, rounds)
}
