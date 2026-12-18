// Package storetest é a suíte de testes de contrato do store.Store.
// Qualquer implementação (memstore, engine em disco, ...) deve passar nela.
package storetest

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/devfe00/test-banco/internal/record"
	"github.com/devfe00/test-banco/internal/store"
)

// Run executa a suíte. newStore deve devolver um Store novo e vazio a cada chamada.
func Run(t *testing.T, newStore func(t *testing.T) store.Store) {
	t.Helper()

	open := func(t *testing.T) store.Store {
		t.Helper()
		s := newStore(t)
		t.Cleanup(func() { _ = s.Close() })
		return s
	}

	t.Run("PutGet", func(t *testing.T) {
		s := open(t)
		if err := s.Put([]byte("a"), []byte("1")); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get([]byte("a"))
		if err != nil || !bytes.Equal(got, []byte("1")) {
			t.Fatalf("Get = %q, %v; quer \"1\", nil", got, err)
		}
	})

	t.Run("GetInexistente", func(t *testing.T) {
		s := open(t)
		if _, err := s.Get([]byte("nada")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("err = %v; quer ErrNotFound", err)
		}
	})

	t.Run("Sobrescrever", func(t *testing.T) {
		s := open(t)
		_ = s.Put([]byte("k"), []byte("v1"))
		_ = s.Put([]byte("k"), []byte("v2"))
		got, _ := s.Get([]byte("k"))
		if string(got) != "v2" {
			t.Fatalf("Get = %q; quer v2", got)
		}
	})

	t.Run("ValorVazio", func(t *testing.T) {
		s := open(t)
		if err := s.Put([]byte("k"), nil); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get([]byte("k"))
		if err != nil || len(got) != 0 {
			t.Fatalf("Get = %q, %v; quer vazio, nil", got, err)
		}
	})

	t.Run("ChaveVaziaEhErro", func(t *testing.T) {
		s := open(t)
		if err := s.Put(nil, []byte("v")); err == nil {
			t.Fatal("Put com chave vazia deveria falhar")
		}
	})

	t.Run("Delete", func(t *testing.T) {
		s := open(t)
		_ = s.Put([]byte("k"), []byte("v"))
		if err := s.Delete([]byte("k")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get([]byte("k")); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("err = %v; quer ErrNotFound", err)
		}
	})

	t.Run("DeleteInexistenteNaoEhErro", func(t *testing.T) {
		s := open(t)
		if err := s.Delete([]byte("nada")); err != nil {
			t.Fatalf("Delete de chave inexistente deveria ser nil, veio %v", err)
		}
	})

	t.Run("IsolamentoDeBuffers", func(t *testing.T) {
		s := open(t)
		val := []byte("original")
		_ = s.Put([]byte("k"), val)
		copy(val, "XXXXXXXX") // mexer no buffer de entrada não pode afetar o banco
		got, _ := s.Get([]byte("k"))
		if string(got) != "original" {
			t.Fatalf("banco guardou referência ao buffer de entrada: %q", got)
		}
		copy(got, "YYYYYYYY") // nem mexer no retorno
		again, _ := s.Get([]byte("k"))
		if string(again) != "original" {
			t.Fatalf("Get devolveu referência interna: %q", again)
		}
	})

	t.Run("Concorrencia", func(t *testing.T) {
		s := open(t)
		const workers, perWorker = 8, 100
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for i := 0; i < perWorker; i++ {
					k := []byte(fmt.Sprintf("w%d-k%d", w, i))
					v := []byte(fmt.Sprintf("v%d", i))
					if err := s.Put(k, v); err != nil {
						t.Error(err)
						return
					}
					got, err := s.Get(k)
					if err != nil || !bytes.Equal(got, v) {
						t.Errorf("Get(%s) = %q, %v", k, got, err)
						return
					}
				}
			}(w)
		}
		wg.Wait()
	})

	t.Run("PutIfAbsent", func(t *testing.T) {
		s := open(t)
		if err := s.PutIfAbsent([]byte("slug"), []byte("https://um.dev")); err != nil {
			t.Fatalf("primeiro PutIfAbsent falhou: %v", err)
		}
		if err := s.PutIfAbsent([]byte("slug"), []byte("https://dois.dev")); !errors.Is(err, store.ErrAlreadyExists) {
			t.Fatalf("err = %v; quer ErrAlreadyExists", err)
		}
		got, err := s.Get([]byte("slug"))
		if err != nil || !bytes.Equal(got, []byte("https://um.dev")) {
			t.Fatalf("Get = %q, %v; quer \"https://um.dev\", nil", got, err)
		}
	})

	t.Run("LimitesDeTamanho", func(t *testing.T) {
		s := open(t)
		bigKey := make([]byte, record.MaxKeySize+1)
		if err := s.Put(bigKey, []byte("v")); !errors.Is(err, record.ErrTooLarge) {
			t.Fatalf("chave grande: err = %v; quer ErrTooLarge", err)
		}
		bigVal := make([]byte, record.MaxValueSize+1)
		if err := s.Put([]byte("k"), bigVal); !errors.Is(err, record.ErrTooLarge) {
			t.Fatalf("valor grande: err = %v; quer ErrTooLarge", err)
		}
	})

	// PutIfAbsentAposDelete: uma chave apagada volta a ser "ausente",
	// então o PutIfAbsent seguinte deve criá-la de novo com o valor novo.
	t.Run("PutIfAbsentAposDelete", func(t *testing.T) {
		s := open(t)
		if err := s.PutIfAbsent([]byte("slug"), []byte("v1")); err != nil {
			t.Fatal(err)
		}
		if err := s.Delete([]byte("slug")); err != nil {
			t.Fatal(err)
		}
		if err := s.PutIfAbsent([]byte("slug"), []byte("v2")); err != nil {
			t.Fatalf("PutIfAbsent depois de Delete falhou: %v", err)
		}
		got, err := s.Get([]byte("slug"))
		if err != nil || !bytes.Equal(got, []byte("v2")) {
			t.Fatalf("Get = %q, %v; quer \"v2\", nil", got, err)
		}
	})

	// PutIfAbsentValidaEntrada: o PutIfAbsent impõe as mesmas regras do Put
	// (chave vazia e limites de tamanho), mesmo quando a chave já existe.
	t.Run("PutIfAbsentValidaEntrada", func(t *testing.T) {
		s := open(t)
		if err := s.PutIfAbsent(nil, []byte("v")); err == nil {
			t.Fatal("PutIfAbsent com chave vazia deveria falhar")
		}
		bigKey := make([]byte, record.MaxKeySize+1)
		if err := s.PutIfAbsent(bigKey, []byte("v")); !errors.Is(err, record.ErrTooLarge) {
			t.Fatalf("chave grande: err = %v; quer ErrTooLarge", err)
		}
		bigVal := make([]byte, record.MaxValueSize+1)
		if err := s.PutIfAbsent([]byte("k"), bigVal); !errors.Is(err, record.ErrTooLarge) {
			t.Fatalf("valor grande: err = %v; quer ErrTooLarge", err)
		}
		// Chave que já existe com valor grande: validação vem antes de ErrAlreadyExists.
		_ = s.Put([]byte("existe"), []byte("v"))
		if err := s.PutIfAbsent([]byte("existe"), bigVal); !errors.Is(err, record.ErrTooLarge) {
			t.Fatalf("valor grande em chave existente: err = %v; quer ErrTooLarge", err)
		}
	})
}
