package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
func TestPutEGetComTokenCerto(t *testing.T) {
	srv := New(memstore.New(), Config{Token: "segredo"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	url := ts.URL + "/v1/kv/link:abc123"

	// 1) PUT: guardar o valor
	req, err := http.NewRequest(http.MethodPut, url, strings.NewReader("https://google.com"))
	if err != nil {
		t.Fatalf("erro ao criar PUT: %v", err)
	}
	req.Header.Set("Authorization", "Bearer segredo")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("erro no PUT: %v", err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT: status = %d; quer %d", resp.StatusCode, http.StatusNoContent)
	}

	// 2) GET: buscar de volta
	req, err = http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("erro ao criar GET: %v", err)
	}
	req.Header.Set("Authorization", "Bearer segredo")

	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("erro no GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET: status = %d; quer %d", resp.StatusCode, http.StatusOK)
	}

	corpo, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("erro ao ler corpo: %v", err)
	}
	if string(corpo) != "https://google.com" {
		t.Fatalf("GET: corpo = %q; quer %q", corpo, "https://google.com")
	}
}
