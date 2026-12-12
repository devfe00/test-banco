package engine

// Este arquivo implementa Put, Get e Delete sobre segmentos rotacionados
// (000001.seg, 000002.seg, ...), recuperação de crash no segmento ativo,
// recusa de corrupção em segmentos antigos, lock de diretório (flock),
// limpeza de *.tmp e fsync de diretório (M2.1 + M2.2 + M2 lock/syncdir).
// Ainda NÃO tem: SyncInterval em segundo plano e compactação.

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
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/devfe00/test-banco/internal/record"
	"github.com/devfe00/test-banco/internal/store"
	"github.com/gofrs/flock"
)

const (
	defaultMaxSegmentSize int64 = 64 << 20 // 64 MiB
	segmentExt                  = ".seg"
	tempExt                     = ".tmp"
	lockFileName                = "LOCK"
)

// ErrClosed é devolvido por qualquer operação feita depois de Close.
var ErrClosed = errors.New("engine: banco fechado")

// ErrLocked é devolvido quando outro processo ou instância já detém o lock do diretório.
var ErrLocked = errors.New("engine: diretório já em uso por outro processo")

// ErrMissingSegment é devolvido quando falta um segmento no MEIO da sequência
// (ex.: existem 000001.seg, 000002.seg e 000004.seg): os dados dele se perderiam
// em silêncio, então o banco recusa abrir.
var ErrMissingSegment = errors.New("engine: segmento faltando")

// entry diz onde está o registro mais recente de uma chave.
type entry struct {
	segID  uint64
	offset int64
	size   int
}

// DB é o banco aberto sobre um diretório. É seguro para uso concorrente:
// várias leituras ao mesmo tempo, mas só uma escrita por vez.
type DB struct {
	mu             sync.RWMutex
	dir            string
	opts           Options
	maxSegmentSize int64
	dirLock        *flock.Flock

	segments   map[uint64]*os.File // todos os segmentos abertos (inclusive o ativo)
	activeID   uint64              // ID do segmento atual de escrita
	activeFile *os.File            // arquivo do segmento ativo
	activeSize int64               // bytes válidos escritos no segmento ativo

	index  map[string]entry
	closed bool
	broken error
}

// Garante em tempo de compilação que *DB cumpre o contrato store.Store.
var _ store.Store = (*DB)(nil)

func segmentFileName(id uint64) string {
	return fmt.Sprintf("%06d%s", id, segmentExt)
}

func parseSegmentID(name string) (uint64, bool) {
	if !strings.HasSuffix(name, segmentExt) {
		return 0, false
	}
	base := strings.TrimSuffix(name, segmentExt)
	if len(base) != 6 {
		return 0, false
	}
	for i := 0; i < len(base); i++ {
		if base[i] < '0' || base[i] > '9' {
			return 0, false
		}
	}
	id, err := strconv.ParseUint(base, 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

func listSegmentIDs(dir string) ([]uint64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("engine: listando diretório: %w", err)
	}
	var ids []uint64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if id, ok := parseSegmentID(e.Name()); ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// checkContiguous confere que os ids dos segmentos não têm buraco no meio
// (ex.: 1, 2, 4). Faltar segmentos no COMEÇO (ex.: 3, 4, 5) é normal, porque a
// compactação apaga os mais antigos. ids precisa estar em ordem crescente.
func checkContiguous(ids []uint64) error {
	for i := 1; i < len(ids); i++ {
		if ids[i] != ids[i-1]+1 {
			return fmt.Errorf("%w: entre %s e %s", ErrMissingSegment,
				segmentFileName(ids[i-1]), segmentFileName(ids[i]))
		}
	}
	return nil
}

func cleanTempFiles(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("engine: listando diretório para limpar temporários: %w", err)
	}

	removedAny := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), tempExt) {
			continue
		}
		tmpPath := filepath.Join(dir, e.Name())
		if err := os.Remove(tmpPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("engine: removendo arquivo temporário %s: %w", e.Name(), err)
		}
		removedAny = true
	}

	if removedAny {
		if err := syncDir(dir); err != nil {
			return err
		}
	}
	return nil
}

// Open abre (ou cria) o banco no diretório dir, adquire lock exclusivo no
// diretório, limpa arquivos *.tmp residuais e reconstrói o índice.
func Open(dir string, opts Options) (*DB, error) {
	if opts.SyncPolicy == SyncInterval {
		return nil, fmt.Errorf("%w: SyncInterval", ErrNotImplemented)
	}

	maxSeg := opts.MaxSegmentSize
	if maxSeg <= 0 {
		maxSeg = defaultMaxSegmentSize
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("engine: criando diretório: %w", err)
	}

	lk := flock.New(filepath.Join(dir, lockFileName))
	locked, err := lk.TryLock()
	if err != nil {
		return nil, fmt.Errorf("engine: adquirindo lock do diretório: %w", err)
	}
	if !locked {
		return nil, fmt.Errorf("%w: %s", ErrLocked, dir)
	}

	if err := cleanTempFiles(dir); err != nil {
		_ = lk.Unlock()
		return nil, err
	}

	ids, err := listSegmentIDs(dir)
	if err != nil {
		_ = lk.Unlock()
		return nil, err
	}

	if err := checkContiguous(ids); err != nil {
		_ = lk.Unlock()
		return nil, err
	}

	createdInitial := false
	if len(ids) == 0 {
		ids = []uint64{1}
		createdInitial = true
	}

	db := &DB{
		dir:            dir,
		opts:           opts,
		maxSegmentSize: maxSeg,
		dirLock:        lk,
		segments:       make(map[uint64]*os.File, len(ids)),
		index:          make(map[string]entry),
	}

	if err := db.openAndReplay(ids); err != nil {
		_ = db.closeResources()
		return nil, err
	}

	if createdInitial && db.opts.SyncPolicy != SyncNever {
		if err := syncDir(dir); err != nil {
			_ = db.closeResources()
			return nil, err
		}
	}

	return db, nil
}

func (db *DB) openAndReplay(ids []uint64) error {
	lastIdx := len(ids) - 1

	for i, id := range ids {
		isLast := i == lastIdx
		name := segmentFileName(id)
		path := filepath.Join(db.dir, name)

		flag := os.O_RDONLY
		if isLast {
			flag = os.O_RDWR | os.O_CREATE
		}

		f, err := os.OpenFile(path, flag, 0o644)
		if err != nil {
			return fmt.Errorf("engine: abrindo segmento %s: %w", name, err)
		}
		db.segments[id] = f

		size, err := db.replaySegment(id, name, f, isLast)
		if err != nil {
			return err
		}

		if isLast {
			db.activeID = id
			db.activeFile = f
			db.activeSize = size
		}
	}
	return nil
}

func (db *DB) replaySegment(id uint64, name string, f *os.File, isLast bool) (int64, error) {
	rd := bufio.NewReader(io.NewSectionReader(f, 0, math.MaxInt64))

	var offset int64
	for {
		rec, n, err := record.Decode(rd)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if !isLast {
				return 0, fmt.Errorf("engine: segmento antigo %s inválido no offset %d: %w", name, offset, err)
			}
			if rerr := db.recoverActiveTail(name, f, offset, err); rerr != nil {
				return 0, rerr
			}
			break
		}

		switch rec.Type {
		case record.TypePut:
			db.index[string(rec.Key)] = entry{segID: id, offset: offset, size: n}
		case record.TypeDelete:
			delete(db.index, string(rec.Key))
		}
		offset += int64(n)
	}

	return offset, nil
}

func (db *DB) recoverActiveTail(name string, f *os.File, offset int64, cause error) error {
	if !errors.Is(cause, record.ErrTruncated) && !errors.Is(cause, record.ErrCorrupt) {
		return fmt.Errorf("engine: lendo %s no offset %d: %w", name, offset, cause)
	}
	if db.opts.Strict {
		return fmt.Errorf("engine: %s inválido no offset %d (modo Strict): %w", name, offset, cause)
	}

	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("engine: consultando tamanho de %s: %w", name, err)
	}
	discarded := st.Size() - offset

	if err := f.Truncate(offset); err != nil {
		return fmt.Errorf("engine: cortando %s em %d: %w", name, offset, err)
	}
	if db.opts.SyncPolicy != SyncNever {
		if err := f.Sync(); err != nil {
			return fmt.Errorf("engine: fsync depois de cortar %s: %w", name, err)
		}
	}

	db.logf("engine: %s: %d bytes inválidos descartados no fim do arquivo (a partir do offset %d): %v",
		name, discarded, offset, cause)
	return nil
}

func (db *DB) logf(format string, args ...any) {
	if db.opts.Logf != nil {
		db.opts.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (db *DB) checkWritable() error {
	if db.closed {
		return ErrClosed
	}
	return db.broken
}

func (db *DB) rotateIfNeeded(incomingBytes int64) error {
	if db.activeSize == 0 || db.activeSize+incomingBytes <= db.maxSegmentSize {
		return nil
	}

	if db.opts.SyncPolicy != SyncNever {
		if err := db.activeFile.Sync(); err != nil {
			db.broken = fmt.Errorf("engine: fsync antes de rotacionar segmento: %w", err)
			return db.broken
		}
	}

	nextID := db.activeID + 1
	nextName := segmentFileName(nextID)
	nextPath := filepath.Join(db.dir, nextName)

	f, err := os.OpenFile(nextPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("engine: criando segmento %s: %w", nextName, err)
	}

	if db.opts.SyncPolicy != SyncNever {
		if err := syncDir(db.dir); err != nil {
			_ = f.Close()
			_ = os.Remove(nextPath)
			db.broken = err
			return db.broken
		}
	}

	db.segments[nextID] = f
	db.activeID = nextID
	db.activeFile = f
	db.activeSize = 0
	return nil
}

func (db *DB) appendRecord(buf []byte) (uint64, int64, error) {
	if err := db.rotateIfNeeded(int64(len(buf))); err != nil {
		return 0, 0, err
	}

	segID := db.activeID
	offset := db.activeSize

	if _, err := db.activeFile.WriteAt(buf, offset); err != nil {
		if terr := db.activeFile.Truncate(offset); terr != nil {
			db.broken = fmt.Errorf("engine: escrita falhou (%v) e não foi possível desfazê-la (%v)", err, terr)
		}
		return 0, 0, fmt.Errorf("engine: escrevendo registro: %w", err)
	}

	if db.opts.SyncPolicy == SyncAlways {
		if err := db.activeFile.Sync(); err != nil {
			db.broken = fmt.Errorf("engine: fsync falhou, banco inutilizável para escrita: %w", err)
			return 0, 0, db.broken
		}
	}

	db.activeSize += int64(len(buf))
	return segID, offset, nil
}

// Put grava (ou sobrescreve) o valor de uma chave no segmento ativo e atualiza o índice.
func (db *DB) Put(key, value []byte) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkWritable(); err != nil {
		return err
	}

	buf, err := record.Encode(record.Record{Type: record.TypePut, Key: key, Value: value})
	if err != nil {
		return err
	}

	segID, offset, err := db.appendRecord(buf)
	if err != nil {
		return err
	}

	db.index[string(key)] = entry{segID: segID, offset: offset, size: len(buf)}
	return nil
}

// PutIfAbsent grava o valor apenas se a chave ainda não existir no índice; se já existir, retorna store.ErrAlreadyExists.
func (db *DB) PutIfAbsent(key, value []byte) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkWritable(); err != nil {
		return err
	}

	// Valida o tamanho antes de gravar no disco mesmo quando a chave já existe.
	buf, err := record.Encode(record.Record{Type: record.TypePut, Key: key, Value: value})
	if err != nil {
		return err
	}

	if _, exists := db.index[string(key)]; exists {
		return store.ErrAlreadyExists
	}

	segID, offset, err := db.appendRecord(buf)
	if err != nil {
		return err
	}

	db.index[string(key)] = entry{segID: segID, offset: offset, size: len(buf)}
	return nil
}

// Healthy informa se o banco está aberto e sem falha irrecuperável de escrita/disco.
func (db *DB) Healthy() error {
	db.mu.RLock()
	defer db.mu.RUnlock()

	if db.closed {
		return ErrClosed
	}
	return db.broken
}

// Get devolve o valor mais recente da chave, ou store.ErrNotFound.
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

	f, ok := db.segments[e.segID]
	if !ok {
		return nil, fmt.Errorf("engine: segmento %s não encontrado para chave", segmentFileName(e.segID))
	}

	buf := make([]byte, e.size)
	if _, err := f.ReadAt(buf, e.offset); err != nil {
		return nil, fmt.Errorf("engine: lendo registro no offset %d: %w", e.offset, err)
	}

	rec, _, err := record.Decode(bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("engine: registro no offset %d: %w", e.offset, err)
	}

	if !bytes.Equal(rec.Key, key) {
		return nil, fmt.Errorf("engine: registro no offset %d é de outra chave: %w", e.offset, record.ErrCorrupt)
	}

	return rec.Value, nil
}

// Delete remove a chave gravando um tombstone no segmento ativo.
func (db *DB) Delete(key []byte) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if err := db.checkWritable(); err != nil {
		return err
	}

	if _, ok := db.index[string(key)]; !ok {
		return nil
	}

	buf, err := record.Encode(record.Record{Type: record.TypeDelete, Key: key})
	if err != nil {
		return err
	}
	if _, _, err := db.appendRecord(buf); err != nil {
		return err
	}

	delete(db.index, string(key))
	return nil
}

func (db *DB) closeResources() error {
	var firstErr error
	for id, f := range db.segments {
		if err := f.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("engine: fechando %s: %w", segmentFileName(id), err)
		}
	}
	db.segments = nil
	db.activeFile = nil

	if db.dirLock != nil {
		if err := db.dirLock.Unlock(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("engine: liberando lock do diretório: %w", err)
		}
		db.dirLock = nil
	}

	return firstErr
}

// Close fecha todos os arquivos de segmento e libera o lock do diretório.
func (db *DB) Close() error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.closed {
		return nil
	}
	db.closed = true
	return db.closeResources()
}
