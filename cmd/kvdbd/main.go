// Comando kvdbd: servidor do banco.
//
// Responsável: Dev B.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store/memstore"
)

func main() {
	addr := flag.String("addr", ":8080", "endereço de escuta")
	data := flag.String("data", "./data", "diretório de dados do engine")
	flag.Parse()

	token := os.Getenv("KVDB_TOKEN")
	if token == "" {
		fmt.Fprintln(os.Stderr, "defina KVDB_TOKEN")
		os.Exit(2)
	}

	// TODO(Dev B): server.New(store, token).ListenAndServe(*addr)
	// Por enquanto usa o banco em memória; trocar por engine.Open(*data, ...)
	// quando o marco M3 chegar.
	s := memstore.New()
	defer s.Close()
	fmt.Fprintf(os.Stderr, "kvdbd: servidor ainda não implementado (addr=%s data=%s)\n", *addr, *data)
	os.Exit(1)
}
