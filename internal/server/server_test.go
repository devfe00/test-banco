package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/devfe00/test-banco/internal/store/memstore"
)

func TestHealthz(t *testing.T) {
	srv := New(memstore.New(), Config{Token: "segredo"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("erro ao chamar /healthz: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; quer %d", resp.StatusCode, http.StatusOK)
	}
}
