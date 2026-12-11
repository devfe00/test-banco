// Package engine é o motor de armazenamento em disco (estilo Bitcask).
// Projeto completo em docs/DESIGN.md.
// Estado: M1 (Put/Get/Delete em um segmento) e M2.1 (recuperação de crash)
// prontos, em db.go. Rotação de segmentos, lock do diretório e compactação
// virão nos próximos marcos.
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

	// Strict: se true, Open RECUSA abrir um arquivo com registro incompleto ou
	// corrompido e não altera o arquivo. Se false (padrão), o pedaço inválido
	// do fim do arquivo é cortado e o banco abre com os registros anteriores.
	Strict bool

	// Logf recebe os avisos do engine (ex.: bytes descartados na recuperação).
	// Se for nil, usa log.Printf.
	Logf func(format string, args ...any)
}
