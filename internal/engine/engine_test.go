package engine_test

import (
	"testing"

	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/engine"
	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store"
	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store/storetest"
)

// Roda a suíte de contrato (a mesma do memstore) contra o engine em disco.
// SyncNever deixa o teste rápido; o caminho com fsync é testado em db_test.go.
func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store {
		db, err := engine.Open(t.TempDir(), engine.Options{SyncPolicy: engine.SyncNever})
		if err != nil {
			t.Fatal(err)
		}
		return db
	})
}

// Marco M2 da Dev A: testes de corte no meio de um registro (recuperação de
// crash), rotação de segmentos e lock do diretório.
