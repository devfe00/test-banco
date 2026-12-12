// Package memstore é um Store 100% em memória. Serve como implementação de
// referência do contrato e como "banco de mentira" para desenvolver o servidor.
package memstore

import (
	"errors"
	"fmt"
	"sync"

	"github.com/devfe00/test-banco/internal/record"
	"github.com/devfe00/test-banco/internal/store"
)

var errClosed = errors.New("memstore: fechado")
var errEmptyKey = errors.New("memstore: chave vazia")

// Store é uma implementação em memória do contrato store.Store, segura para uso concorrente.
type Store struct {
	mu     sync.RWMutex
	m      map[string][]byte
	closed bool
}

var _ store.Store = (*Store)(nil)

// New cria uma nova instância vazia de Store em memória.
func New() *Store { return &Store{m: make(map[string][]byte)} }

// validateWrite valida chave não vazia e os limites máximos de chave e valor.
func validateWrite(key, value []byte) error {
	if len(key) == 0 {
		return errEmptyKey
	}
	if len(key) > record.MaxKeySize {
		return fmt.Errorf("memstore: chave (%d bytes): %w", len(key), record.ErrTooLarge)
	}
	if len(value) > record.MaxValueSize {
		return fmt.Errorf("memstore: valor (%d bytes): %w", len(value), record.ErrTooLarge)
	}
	return nil
}

// Put grava ou sobrescreve o valor associado à chave.
func (s *Store) Put(key, value []byte) error {
	if err := validateWrite(key, value); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	s.m[string(key)] = append([]byte(nil), value...)
	return nil
}

// PutIfAbsent grava o valor apenas se a chave ainda não existir; se já existir, retorna store.ErrAlreadyExists.
func (s *Store) PutIfAbsent(key, value []byte) error {
	if err := validateWrite(key, value); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	if _, exists := s.m[string(key)]; exists {
		return store.ErrAlreadyExists
	}
	s.m[string(key)] = append([]byte(nil), value...)
	return nil
}

// Get devolve uma cópia do valor associado à chave, ou store.ErrNotFound se não existir.
func (s *Store) Get(key []byte) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, errClosed
	}
	v, ok := s.m[string(key)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return append([]byte{}, v...), nil
}

// Delete remove a chave se ela existir; apagar chave inexistente não retorna erro.
func (s *Store) Delete(key []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	delete(s.m, string(key))
	return nil
}

// Close marca o store como fechado e libera seus recursos.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
