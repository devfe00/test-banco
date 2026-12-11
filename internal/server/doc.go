// Package server expõe um store.Store por HTTP (API em docs/DESIGN.md, seção 8).
//
// Responsável: Dev B. Desenvolva contra internal/store/memstore; quando o
// engine ficar pronto, basta trocar a implementação em cmd/kvdbd/main.go.
//
// Requisitos mínimos: autenticação por Bearer token (comparação em tempo
// constante), limite de tamanho do corpo = record.MaxValueSize, timeouts de
// leitura/escrita e shutdown gracioso.
package server
