package memstore_test

import (
	"testing"

	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store"
	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store/memstore"
	"github.com/SEU-USUARIO/NOME-DO-REPO/internal/store/storetest"
)

func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store { return memstore.New() })
}
