// Package engine é o motor de armazenamento em disco (estilo Bitcask).
// Projeto completo em docs/DESIGN.md.
// Estado: M1 pronto (Put/Get/Delete em um segmento, em db.go). Recuperação de
// crash, rotação de segmentos e compactação virão nos marcos M2 a M4.
//
// Responsável: Dev A.
package engine

import "errors"

// ErrNotImplemented é devolvido por recursos que ainda não existem.
var ErrNotImplemented = errors.New("engine: não implementado")

// SyncPolicy define quando os dados são forçados para o disco (fsync).
type SyncPolicy int

const (
	// SyncAlways: fsync a cada escrita. Mais seguro e mais lento. É o padrão.
	SyncAlways SyncPolicy = iota
	// SyncInterval: fsync em segundo plano a cada Options.SyncEvery.
	SyncInterval
	// SyncNever: só o sistema operacional decide. Use apenas em testes.
	SyncNever
)

type Options struct {
	SyncPolicy     SyncPolicy
	MaxSegmentSize int64 // padrão: 64 MiB (ainda não usado: rotação chega no M2)
}
