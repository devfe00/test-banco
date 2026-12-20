// Package engine é o motor de armazenamento em disco (estilo Bitcask).
// Projeto completo em docs/DESIGN.md.
// Estado: M1 (Put/Get/Delete/PutIfAbsent) e M2 (recuperação de crash, rotação
// de segmentos, lock do diretório e detecção de segmento faltando) prontos, em
// db.go. A compactação (M4) e o SyncInterval ainda não existem.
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
	// SyncInterval: fsync em segundo plano. AINDA NÃO IMPLEMENTADO: o Open
	// devolve ErrNotImplemented se esta política for pedida.
	SyncInterval
	// SyncNever: só o sistema operacional decide. Use apenas em testes.
	SyncNever
)

// Options configura o Open. O valor zero é seguro: SyncAlways, segmentos de
// 64 MiB, recuperação de crash ligada (Strict desligado) e avisos em log.Printf.
type Options struct {
	SyncPolicy     SyncPolicy
	MaxSegmentSize int64 // tamanho máximo de um segmento antes de rotacionar; se <= 0, usa 64 MiB

	// Strict: se true, Open RECUSA abrir um arquivo com registro incompleto ou
	// corrompido e não altera o arquivo. Se false (padrão), o pedaço inválido
	// do fim do arquivo é cortado e o banco abre com os registros anteriores.
	Strict bool

	// Logf recebe os avisos do engine (ex.: bytes descartados na recuperação).
	// Se for nil, usa log.Printf.
	Logf func(format string, args ...any)
}
