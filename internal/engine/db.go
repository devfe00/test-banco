package engine

// Este arquivo é o M1 do engine: Put, Get e Delete sobre UM único arquivo de
// dados (segmento), mais a recuperação de crash do fim do arquivo (M2.1).
// Ainda NÃO tem: rotação de segmentos, lock do diretório e compactação.
//
// Ideia central (estilo Bitcask):
//   - o arquivo só cresce: cada Put/Delete vira um registro no FIM do arquivo;
//   - um mapa em memória (o "índice") guarda, para cada chave, ONDE no arquivo
//     está o registro mais recente dela;
//   - Get = olhar o índice + ler esse pedaço do arquivo (uma leitura em disco).

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/devfe00/test-banco/internal/record"
	"github.com/devfe00/test-banco/internal/store"
)

// segmentName é o nome do único arquivo de dados no M1.
// No M2 haverá vários (000001.seg, 000002.seg, ...).
const segmentName = "000001.seg"

// ErrClosed é devolvido por qualquer operação feita depois de Close.
var ErrClosed = errors.New("engine: banco fechado")

// entry diz onde está o registro mais recente de uma chave dentro do arquivo.
type entry struct {
	offset int64 // posição (em bytes) onde o registro começa
	size   int   // tamanho total do registro (cabeçalho + chave + valor)
}

// DB é o banco aberto sobre um diretório. É seguro para uso concorrente:
// várias leituras ao mesmo tempo, mas só uma escrita por vez.
type DB struct {
	mu     sync.RWMutex     // leitores (Get) usam RLock; escritores (Put/Delete/Close) usam Lock
	opts   Options          // configuração escolhida no Open
	file   *os.File         // o arquivo do segmento, aberto para leitura e escrita
	size   int64            // quantos bytes válidos o arquivo tem = onde o próximo registro será escrito
	index  map[string]entry // chave -> posição do registro mais recente dela
	closed bool             // true depois de Close
	broken error            // se não for nil, uma falha de disco tornou as escritas inseguras
}

// Garante em tempo de compilação que *DB cumpre o contrato store.Store.
var _ store.Store = (*DB)(nil)

// Open abre (ou cria) o banco no diretório dir e reconstrói o índice lendo o
// arquivo de dados do começo ao fim. Se o fim do arquivo estiver incompleto ou
// corrompido (típico de crash no meio de uma escrita), ele é cortado e o banco
// abre com o que veio antes; com Options.Strict, Open devolve erro em vez disso.
func Open(dir string, opts Options) (*DB, error) {
	// SyncInterval (fsync em segundo plano) só chega no M2. Recusamos em vez de
	// fingir que funciona: aceitar calado enfraqueceria a durabilidade.
	if opts.SyncPolicy == SyncInterval {
		return nil, fmt.Errorf("%w: SyncInterval", ErrNotImplemented)
	}

	// Cria o diretório se não existir.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("engine: criando diretório: %w", err)
	}

	// Abre o arquivo para ler e escrever, criando se necessário.
	// Não usamos O_APPEND: controlamos o offset nós mesmos (campo size).
	f, err := os.OpenFile(filepath.Join(dir, segmentName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("engine: abrindo segmento: %w", err)
	}

	db := &DB{opts: opts, file: f, index: make(map[string]entry)}
	if err := db.replay(); err != nil {
		f.Close()
		return nil, err
	}
	return db, nil
}

// replay lê o arquivo inteiro, registro por registro, e reconstrói o índice
// e o campo size. Registros mais novos sobrescrevem os mais antigos, e um
// registro de delete remove a chave do índice. Ao encontrar um registro
// inválido, chama recoverTail e para de ler: tudo dali em diante é descartado.
func (db *DB) replay() error {
	// SectionReader lê sem mexer na posição do arquivo; bufio evita uma
	// chamada de sistema por registro.
	rd := bufio.NewReader(io.NewSectionReader(db.file, 0, math.MaxInt64))

	var offset int64
	for {
		rec, n, err := record.Decode(rd)
		if errors.Is(err, io.EOF) {
			break // fim limpo do arquivo
		}
		if err != nil {
			if rerr := db.recoverTail(offset, err); rerr != nil {
				return rerr
			}
			break // o fim do arquivo foi cortado em offset; nada mais a ler
		}

		switch rec.Type {
		case record.TypePut:
			db.index[string(rec.Key)] = entry{offset: offset, size: n}
		case record.TypeDelete:
			delete(db.index, string(rec.Key))
		}
		offset += int64(n)
	}

	db.size = offset
	return nil
}

// recoverTail trata um registro inválido encontrado em offset durante o replay.
//   - Erro que não é de formato (ex.: falha real de leitura do disco): devolve
//     o erro, SEM mexer no arquivo, porque não dá para saber o que há ali.
//   - Modo Strict: devolve o erro, sem mexer no arquivo.
//   - Caso normal: corta o arquivo em offset (descartando o registro quebrado
//     e tudo depois dele), avisa no log quantos bytes foram descartados e
//     devolve nil.
//
// Limitação conhecida: se a corrupção estiver no MEIO do arquivo, os registros
// bons que vêm depois dela também são descartados. Use Strict para evitar isso.
func (db *DB) recoverTail(offset int64, cause error) error {
	if !errors.Is(cause, record.ErrTruncated) && !errors.Is(cause, record.ErrCorrupt) {
		return fmt.Errorf("engine: lendo %s no offset %d: %w", segmentName, offset, cause)
	}
	if db.opts.Strict {
		return fmt.Errorf("engine: %s inválido no offset %d (modo Strict): %w", segmentName, offset, cause)
	}

	// Descobre quantos bytes serão descartados (só para o aviso).
	st, err := db.file.Stat()
	if err != nil {
		return fmt.Errorf("engine: consultando tamanho de %s: %w", segmentName, err)
	}
	discarded := st.Size() - offset

	// Corta o arquivo no fim do último registro válido.
	if err := db.file.Truncate(offset); err != nil {
		return fmt.Errorf("engine: cortando %s em %d: %w", segmentName, offset, err)
	}
	// Torna o corte durável (se a política pede fsync), para o lixo não voltar
	// caso haja outra queda logo em seguida.
	if db.opts.SyncPolicy != SyncNever {
		if err := db.file.Sync(); err != nil {
			return fmt.Errorf("engine: fsync depois de cortar %s: %w", segmentName, err)
		}
	}

	db.logf("engine: %s: %d bytes inválidos descartados no fim do arquivo (a partir do offset %d): %v",
		segmentName, discarded, offset, cause)
	return nil
}

// logf envia um aviso para Options.Logf, ou para log.Printf se ela for nil.
func (db *DB) logf(format string, args ...any) {
	if db.opts.Logf != nil {
		db.opts.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// checkWritable diz se ainda é seguro escrever: o banco não pode estar
// fechado nem "quebrado" por uma falha de disco anterior.
// Quem chama precisa estar segurando o db.mu.
func (db *DB) checkWritable() error {
	if db.closed {
		return ErrClosed
	}
	return db.broken // nil quando está tudo bem
}

// appendRecord grava o registro já codificado no FIM do arquivo e, se a
// política for SyncAlways, força o fsync. Devolve o offset onde o registro
// ficou. Só avança db.size quando tudo deu certo.
// Quem chama precisa estar segurando db.mu com Lock.
func (db *DB) appendRecord(buf []byte) (int64, error) {
	offset := db.size

	if _, err := db.file.WriteAt(buf, offset); err != nil {
		// A escrita pode ter gravado só um pedaço. Esse lixo precisa sair, senão
		// a próxima escrita (que começa no mesmo offset) poderia deixar sobras
		// no fim do arquivo e quebrar a leitura. Se nem isso funcionar, o banco
		// se declara inutilizável para escrita.
		if terr := db.file.Truncate(offset); terr != nil {
			db.broken = fmt.Errorf("engine: escrita falhou (%v) e não foi possível desfazê-la (%v)", err, terr)
		}
		return 0, fmt.Errorf("engine: escrevendo registro: %w", err)
	}

	if db.opts.SyncPolicy == SyncAlways {
		if err := db.file.Sync(); err != nil {
			// Depois de uma falha de fsync não dá para saber o que chegou ao
			// disco. O jeito seguro é parar de aceitar escritas.
			db.broken = fmt.Errorf("engine: fsync falhou, banco inutilizável para escrita: %w", err)
			return 0, db.broken
		}
	}

	db.size += int64(len(buf))
	return offset, nil
}

// Put grava (ou sobrescreve) o valor de uma chave. O valor antigo continua
// no arquivo, mas o índice passa a apontar para o novo registro.
func (db *DB) Put(key, value []byte) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkWritable(); err != nil {
		return err
	}

	// Encode valida (chave vazia, limites de tamanho) ANTES de tocar no disco.
	buf, err := record.Encode(record.Record{Type: record.TypePut, Key: key, Value: value})
	if err != nil {
		return err
	}

	offset, err := db.appendRecord(buf)
	if err != nil {
		return err
	}

	// O índice só muda depois que o registro está no arquivo.
	db.index[string(key)] = entry{offset: offset, size: len(buf)}
	return nil
}

// Get devolve o valor mais recente da chave, ou store.ErrNotFound.
// Lê o registro do disco e confere o CRC: se o arquivo foi corrompido,
// devolve erro (record.ErrCorrupt) em vez de um valor errado.
func (db *DB) Get(key []byte) ([]byte, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()

	if db.closed {
		return nil, ErrClosed
	}

	e, ok := db.index[string(key)]
	if !ok {
		return nil, store.ErrNotFound
	}

	// Lê exatamente os bytes do registro, na posição que o índice indicou.
	buf := make([]byte, e.size)
	if _, err := db.file.ReadAt(buf, e.offset); err != nil {
		return nil, fmt.Errorf("engine: lendo registro no offset %d: %w", e.offset, err)
	}

	// Decode confere o checksum.
	rec, _, err := record.Decode(bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("engine: registro no offset %d: %w", e.offset, err)
	}

	// Defesa extra: o registro lido precisa ser da chave pedida.
	if !bytes.Equal(rec.Key, key) {
		return nil, fmt.Errorf("engine: registro no offset %d é de outra chave: %w", e.offset, record.ErrCorrupt)
	}

	// rec.Value já é uma cópia só nossa (veio de um buffer recém-alocado).
	return rec.Value, nil
}

// Delete remove a chave gravando um "tombstone" (registro de morte) no
// arquivo. Apagar uma chave que não existe não é erro e não escreve nada.
func (db *DB) Delete(key []byte) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkWritable(); err != nil {
		return err
	}

	// Chave inexistente: nada a fazer (e não poluímos o arquivo com tombstone).
	if _, ok := db.index[string(key)]; !ok {
		return nil
	}

	buf, err := record.Encode(record.Record{Type: record.TypeDelete, Key: key})
	if err != nil {
		return err
	}
	if _, err := db.appendRecord(buf); err != nil {
		return err
	}

	delete(db.index, string(key))
	return nil
}

// Close fecha o arquivo. Pode ser chamado mais de uma vez (as seguintes não
// fazem nada). Depois dele, todas as operações devolvem ErrClosed.
func (db *DB) Close() error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.closed {
		return nil
	}
	db.closed = true
	return db.file.Close()
}
