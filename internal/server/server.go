package server

import (
	"crypto/subtle"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/devfe00/test-banco/internal/record"
	"github.com/devfe00/test-banco/internal/store"
)

// Config reúne a configuração do servidor.
type Config struct {
	Token string
	// Logger recebe os erros internos. Se for nil, usa o log padrão.
	Logger *log.Logger
}

type Server struct {
	store  store.Store
	token  string
	logger *log.Logger
}

// ErrTokenVazio é retornado por New quando a configuração não traz um token
// útil (vazio ou só espaços).
var ErrTokenVazio = errors.New("server: token vazio")

// New cria o servidor. Recusa token vazio ou só de espaços para nunca subir
// sem autenticação.
func New(st store.Store, cfg Config) (*Server, error) {
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return nil, ErrTokenVazio
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	return &Server{
		store:  st,
		token:  token,
		logger: logger,
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("PUT /v1/kv/{key...}", s.handlePut)
	mux.HandleFunc("GET /v1/kv/{key...}", s.handleGet)
	mux.HandleFunc("DELETE /v1/kv/{key...}", s.handleDelete)
	return s.withAuth(mux)
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}

		auth := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if s.token == "" || !strings.HasPrefix(auth, prefix) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		got := strings.TrimSpace(auth[len(prefix):])
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// erroInterno registra no log o erro real (método, caminho e erro) e responde
// ao cliente apenas "erro interno", sem caminho de disco nem texto do erro.
func (s *Server) erroInterno(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Printf("erro interno: %s %q: %v", r.Method, r.URL.Path, err)
	http.Error(w, "erro interno", http.StatusInternalServerError)
}

// chaveDoPedido lê a chave do caminho e a valida (não vazia e com no máximo
// record.MaxKeySize bytes). Se for inválida, já responde 400 e devolve
// ok=false; quem chamou só precisa dar return.
func chaveDoPedido(w http.ResponseWriter, r *http.Request) (key string, ok bool) {
	key = r.PathValue("key")
	if key == "" {
		http.Error(w, "empty key", http.StatusBadRequest)
		return "", false
	}
	if len(key) > record.MaxKeySize {
		http.Error(w, "key too large", http.StatusBadRequest)
		return "", false
	}
	return key, true
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request) {
	key, ok := chaveDoPedido(w, r)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, int64(record.MaxValueSize))
	val, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "value too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}

	if err := s.store.Put([]byte(key), val); err != nil {
		if errors.Is(err, record.ErrTooLarge) {
			http.Error(w, "value too large", http.StatusRequestEntityTooLarge)
			return
		}
		if errors.Is(err, record.ErrInvalid) {
			http.Error(w, "invalid key or value", http.StatusBadRequest)
			return
		}
		s.erroInterno(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	key, ok := chaveDoPedido(w, r)
	if !ok {
		return
	}

	val, err := s.store.Get([]byte(key))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		s.erroInterno(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(val)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	key, ok := chaveDoPedido(w, r)
	if !ok {
		return
	}

	if err := s.store.Delete([]byte(key)); err != nil {
		s.erroInterno(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
