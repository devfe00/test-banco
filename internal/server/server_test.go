package server

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devfe00/test-banco/internal/record"
	"github.com/devfe00/test-banco/internal/store"
	"github.com/devfe00/test-banco/internal/store/memstore"
)

func TestHealthz(t *testing.T) {
	srv := novoServidor(t)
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
	srv := novoServidor(t)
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
	srv := novoServidor(t)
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

// pedido envia uma requisição com o token certo e devolve a resposta.
func pedido(t *testing.T, metodo, url, corpo string) *http.Response {
	t.Helper()

	req, err := http.NewRequest(metodo, url, strings.NewReader(corpo))
	if err != nil {
		t.Fatalf("erro ao criar pedido: %v", err)
	}
	req.Header.Set("Authorization", "Bearer segredo")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("erro ao enviar pedido: %v", err)
	}
	return resp
}

func TestGetChaveInexistenteRetorna404(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := pedido(t, http.MethodGet, ts.URL+"/v1/kv/nao-existe", "")
	resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d; quer %d", resp.StatusCode, http.StatusNotFound)
	}
}

func TestChaveVaziaRetorna400(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := pedido(t, http.MethodPut, ts.URL+"/v1/kv/", "valor")
	resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d; quer %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestValorGrandeRetorna413(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 16 MiB + 1 byte: um byte acima do limite da seção 8.
	grande := strings.Repeat("a", 16<<20+1)

	resp := pedido(t, http.MethodPut, ts.URL+"/v1/kv/chave", grande)
	resp.Body.Close()

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d; quer %d", resp.StatusCode, http.StatusRequestEntityTooLarge)
	}
}
func TestDeleteEIdempotente(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	url := ts.URL + "/v1/kv/link:abc123"

	// 1) guardar um valor
	resp := pedido(t, http.MethodPut, url, "https://google.com")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT: status = %d; quer %d", resp.StatusCode, http.StatusNoContent)
	}

	// 2) apagar duas vezes: as duas devem dar 204
	for i := 1; i <= 2; i++ {
		resp = pedido(t, http.MethodDelete, url, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("DELETE #%d: status = %d; quer %d", i, resp.StatusCode, http.StatusNoContent)
		}
	}

	// 3) a chave não pode mais existir
	resp = pedido(t, http.MethodGet, url, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET depois do DELETE: status = %d; quer %d", resp.StatusCode, http.StatusNotFound)
	}
}

// TestTokenQuaseCertoRetorna401 verifica que tokens parecidos com o correto
// (prefixo, sufixo ou tamanho diferente) são recusados com 401.
func TestTokenQuaseCertoRetorna401(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	casos := []string{
		"Bearer segreda",  // mesmo tamanho, último caractere diferente
		"Bearer Segredo",  // mesmo tamanho, primeira letra diferente
		"Bearer segred",   // um caractere a menos
		"Bearer segredoo", // um caractere a mais
	}

	for _, auth := range casos {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/kv/minha-chave", nil)
		if err != nil {
			t.Fatalf("erro ao criar pedido: %v", err)
		}
		req.Header.Set("Authorization", auth)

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

// TestGetTemCabecalhosDeSeguranca verifica que o GET responde com
// Content-Type application/octet-stream e X-Content-Type-Options nosniff.
func TestGetTemCabecalhosDeSeguranca(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	url := ts.URL + "/v1/kv/pagina"

	// Um valor que parece HTML: sem os cabeçalhos, um navegador poderia
	// tentar interpretá-lo como página.
	resp := pedido(t, http.MethodPut, url, "<script>alert(1)</script>")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT: status = %d; quer %d", resp.StatusCode, http.StatusNoContent)
	}

	resp = pedido(t, http.MethodGet, url, "")
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET: status = %d; quer %d", resp.StatusCode, http.StatusOK)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/octet-stream" {
		t.Errorf("Content-Type = %q; quer %q", got, "application/octet-stream")
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q; quer %q", got, "nosniff")
	}
}

// novoServidor cria um Server de teste com o token "segredo".
func novoServidor(t *testing.T) *Server {
	t.Helper()

	srv, _ := novoServidorComStore(t)
	return srv
}

// novoServidorComStore cria um Server de teste com o token "segredo" e
// devolve também o store, para o teste conferir o que foi gravado.
func novoServidorComStore(t *testing.T) (*Server, store.Store) {
	t.Helper()

	st := memstore.New()
	srv, err := New(st, Config{Token: "segredo"})
	if err != nil {
		t.Fatalf("erro ao criar servidor: %v", err)
	}
	return srv, st
}

// TestNewRecusaTokenVazio garante que New não cria servidor sem token útil
// (vazio ou só espaços).
func TestNewRecusaTokenVazio(t *testing.T) {
	for _, token := range []string{"", "   ", "\t\n"} {
		srv, err := New(memstore.New(), Config{Token: token})
		if !errors.Is(err, ErrTokenVazio) {
			t.Errorf("token %q: err = %v; quer %v", token, err, ErrTokenVazio)
		}
		if srv != nil {
			t.Errorf("token %q: srv = %v; quer nil", token, srv)
		}
	}
}

// TestBearerVazioRetorna401 garante que um Bearer sem token nunca autentica.
func TestBearerVazioRetorna401(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	casos := []string{
		"Bearer",
		"Bearer ",
		"Bearer    ",
	}

	for _, auth := range casos {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/kv/minha-chave", nil)
		if err != nil {
			t.Fatalf("erro ao criar pedido: %v", err)
		}
		req.Header.Set("Authorization", auth)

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

// storeComErro é um Store de mentira em que toda operação falha com err.
type storeComErro struct{ err error }

// Put sempre falha com o erro configurado.
func (s storeComErro) Put(key, value []byte) error { return s.err }

// PutIfAbsent sempre falha com o erro configurado.
func (s storeComErro) PutIfAbsent(key, value []byte) error { return s.err }

// Get sempre falha com o erro configurado.
func (s storeComErro) Get(key []byte) ([]byte, error) { return nil, s.err }

// Delete sempre falha com o erro configurado.
func (s storeComErro) Delete(key []byte) error { return s.err }

// Close não faz nada.
func (s storeComErro) Close() error { return nil }

// TestErro500LogaOErroRealENaoVazaParaOCliente confere que o erro real vai
// para o log e que o corpo da resposta traz só "erro interno".
func TestErro500LogaOErroRealENaoVazaParaOCliente(t *testing.T) {
	const textoDoErro = "disco cheio em /var/lib/kvdb/seg-0001.log"

	casos := []struct {
		metodo  string
		caminho string
	}{
		{http.MethodPut, "/v1/kv/a"},
		{http.MethodGet, "/v1/kv/a"},
		{http.MethodDelete, "/v1/kv/a"},
	}

	for _, c := range casos {
		var saidaDoLog bytes.Buffer
		srv, err := New(storeComErro{err: errors.New(textoDoErro)}, Config{
			Token:  "segredo",
			Logger: log.New(&saidaDoLog, "", 0),
		})
		if err != nil {
			t.Fatalf("erro ao criar servidor: %v", err)
		}

		req := httptest.NewRequest(c.metodo, c.caminho, strings.NewReader("valor"))
		req.Header.Set("Authorization", "Bearer segredo")
		rec := httptest.NewRecorder()

		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: status = %d; quer %d", c.metodo, rec.Code, http.StatusInternalServerError)
		}

		corpo := strings.TrimSpace(rec.Body.String())
		if corpo != "erro interno" {
			t.Errorf("%s: corpo = %q; quer %q", c.metodo, corpo, "erro interno")
		}
		if strings.Contains(corpo, "disco cheio") || strings.Contains(corpo, "/var/lib") {
			t.Errorf("%s: o corpo vazou o erro real: %q", c.metodo, corpo)
		}

		log := saidaDoLog.String()
		for _, quer := range []string{c.metodo, c.caminho, textoDoErro} {
			if !strings.Contains(log, quer) {
				t.Errorf("%s: log %q não contém %q", c.metodo, log, quer)
			}
		}
	}
}

// TestChaveInvalidaRetorna400 confere que PUT, GET e DELETE rejeitam a mesma
// chave inválida da mesma forma (a validação é uma função só).
func TestChaveInvalidaRetorna400(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	casos := []struct {
		nome  string
		chave string
	}{
		{"vazia", ""},
		{"maior que o limite", strings.Repeat("a", record.MaxKeySize+1)},
	}
	metodos := []string{http.MethodPut, http.MethodGet, http.MethodDelete}

	for _, c := range casos {
		for _, metodo := range metodos {
			resp := pedido(t, metodo, ts.URL+"/v1/kv/"+c.chave, "valor")
			resp.Body.Close()

			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("chave %s, %s: status = %d; quer %d", c.nome, metodo, resp.StatusCode, http.StatusBadRequest)
			}
		}
	}
}

// TestChaveComBarraCodificada confere que %2F decodifica para "/" e vale como
// parte da chave: a mesma chave é alcançada com %2F ou com a barra normal.
func TestChaveComBarraCodificada(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := pedido(t, http.MethodPut, ts.URL+"/v1/kv/pasta%2Farquivo", "conteudo")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT: status = %d; quer %d", resp.StatusCode, http.StatusNoContent)
	}

	for _, caminho := range []string{"/v1/kv/pasta%2Farquivo", "/v1/kv/pasta/arquivo"} {
		resp = pedido(t, http.MethodGet, ts.URL+caminho, "")
		corpo, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("GET %s: erro ao ler corpo: %v", caminho, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status = %d; quer %d", caminho, resp.StatusCode, http.StatusOK)
		}
		if string(corpo) != "conteudo" {
			t.Errorf("GET %s: corpo = %q; quer %q", caminho, corpo, "conteudo")
		}
	}
}

// TestChaveComPontosNoMeio confere que ".." dentro de um nome (sem ser um
// segmento inteiro do caminho) é uma chave comum.
func TestChaveComPontosNoMeio(t *testing.T) {
	srv := novoServidor(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	url := ts.URL + "/v1/kv/a..b"

	resp := pedido(t, http.MethodPut, url, "x")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT: status = %d; quer %d", resp.StatusCode, http.StatusNoContent)
	}

	resp = pedido(t, http.MethodGet, url, "")
	corpo, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("GET: erro ao ler corpo: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(corpo) != "x" {
		t.Fatalf("GET: status = %d, corpo = %q; quer %d e %q", resp.StatusCode, corpo, http.StatusOK, "x")
	}
}

// chamaHandler chama o handler direto, sem rede nem cliente HTTP, para que o
// caminho chegue ao roteador sem ser normalizado antes. Envia o token certo.
func chamaHandler(srv *Server, metodo, alvo, corpo string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(metodo, alvo, strings.NewReader(corpo))
	req.Header.Set("Authorization", "Bearer segredo")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// TestSegmentosPontoNoCaminhoRedirecionam verifica que "a/../b" escrito
// literalmente é normalizado pelo roteador (resposta 3xx) e que PUT, GET e
// DELETE não gravam nem apagam nada: a chave "b" continua com o valor original
// e a chave "a/../b" não existe.
func TestSegmentosPontoNoCaminhoRedirecionam(t *testing.T) {
	for _, metodo := range []string{http.MethodPut, http.MethodGet, http.MethodDelete} {
		t.Run(metodo, func(t *testing.T) {
			srv, st := novoServidorComStore(t)
			if err := st.Put([]byte("b"), []byte("original")); err != nil {
				t.Fatalf("Put inicial: %v", err)
			}

			rec := chamaHandler(srv, metodo, "/v1/kv/a/../b", "novo")
			if rec.Code < 300 || rec.Code > 399 {
				t.Fatalf("%s: status = %d; quer 3xx", metodo, rec.Code)
			}

			if _, err := st.Get([]byte("a/../b")); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("chave %q: err = %v; quer ErrNotFound", "a/../b", err)
			}
			got, err := st.Get([]byte("b"))
			if err != nil {
				t.Fatalf("Get de %q: %v", "b", err)
			}
			if string(got) != "original" {
				t.Errorf("chave %q = %q; quer %q", "b", got, "original")
			}
		})
	}
}

// TestChaveDoisPontosCodificada verifica que ".." enviado como %2e%2e é uma
// chave comum: o PUT responde 204, o valor fica no store sob a chave ".." e o
// GET do mesmo caminho devolve o mesmo valor.
func TestChaveDoisPontosCodificada(t *testing.T) {
	srv, st := novoServidorComStore(t)

	rec := chamaHandler(srv, http.MethodPut, "/v1/kv/%2e%2e", "valor")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT: status = %d; quer %d", rec.Code, http.StatusNoContent)
	}

	got, err := st.Get([]byte(".."))
	if err != nil {
		t.Fatalf("Get de %q: %v", "..", err)
	}
	if string(got) != "valor" {
		t.Errorf("store: chave %q = %q; quer %q", "..", got, "valor")
	}

	rec = chamaHandler(srv, http.MethodGet, "/v1/kv/%2e%2e", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET: status = %d; quer %d", rec.Code, http.StatusOK)
	}
	if rec.Body.String() != "valor" {
		t.Errorf("GET: corpo = %q; quer %q", rec.Body.String(), "valor")
	}
}
