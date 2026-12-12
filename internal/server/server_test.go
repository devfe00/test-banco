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

func TestTokenInvalidoRetorna401(t *testing.T) {
	srv := New(memstore.New(), Config{Token: "segredo"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	casos := []string{
		"",
		"Bearer errado",
		"segredo",
	}

	for _, auth := range casos {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/kv/minha-chave", nil)
		if err != nil {
			t.Fatalf("erro ao criar pedido: %v", err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("erro ao chamar: %v", err)
		}
		resp.Body.Close()

		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("Authorization %q: status = %d; quer %d", auth, resp.StatusCode, http.StatusUnauthorized)
		}
	}
}
