package memstore_test

import (
	"testing"

	"github.com/devfe00/test-banco/internal/store"
	"github.com/devfe00/test-banco/internal/store/memstore"
	"github.com/devfe00/test-banco/internal/store/storetest"
)

func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store { return memstore.New() })
}
