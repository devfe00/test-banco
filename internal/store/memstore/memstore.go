// Package memstore é um Store 100% em memória. Serve como implementação de
// referência do contrato e como "banco de mentira" para desenvolver o servidor.
package memstore

import (
	"errors"
	"sync"

	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store"
)

var errClosed = errors.New("memstore: fechado")
var errEmptyKey = errors.New("memstore: chave vazia")

type Store struct {
	mu     sync.RWMutex
	m      map[string][]byte
	closed bool
}

var _ store.Store = (*Store)(nil)

func New() *Store { return &Store{m: make(map[string][]byte)} }

func (s *Store) Put(key, value []byte) error {
	if len(key) == 0 {
		return errEmptyKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	s.m[string(key)] = append([]byte(nil), value...)
	return nil
}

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

func (s *Store) Delete(key []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errClosed
	}
	delete(s.m, string(key))
	return nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
