// Package store define o contrato que TODO engine de armazenamento deve cumprir.
//
// O servidor HTTP depende só desta interface, então a Dev B pode desenvolver
// contra o memstore enquanto a Dev A constrói o engine em disco.
package store

import "errors"

// ErrNotFound é retornado por Get quando a chave não existe.
var ErrNotFound = errors.New("store: chave não encontrada")

// ErrAlreadyExists é retornado por PutIfAbsent quando a chave já existe.
var ErrAlreadyExists = errors.New("store: chave já existe")

// Store é um armazenamento chave-valor. Todas as implementações devem ser
// seguras para uso concorrente.
type Store interface {
	// Put grava (ou sobrescreve) o valor da chave. Chave não pode ser vazia.
	Put(key, value []byte) error

	// PutIfAbsent grava o valor apenas se a chave ainda não existir; caso contrário, retorna ErrAlreadyExists.
	PutIfAbsent(key, value []byte) error

	// Get devolve uma CÓPIA do valor, ou ErrNotFound.
	Get(key []byte) ([]byte, error)

	// Delete remove a chave. Apagar uma chave inexistente NÃO é erro.
	Delete(key []byte) error

	// Close libera recursos. Depois dele, as demais chamadas retornam erro.
	Close() error
}
