package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/devfe00/test-banco/internal/server"
	"github.com/devfe00/test-banco/internal/store/memstore"
)

func main() {
	token := os.Getenv("KVDB_TOKEN")
	if token == "" {
		log.Fatal("KVDB_TOKEN não definido: recusando iniciar sem token")
	}

	addr := os.Getenv("KVDB_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	srv, err := server.New(memstore.New(), server.Config{Token: token})
	if err != nil {
		log.Fatalf("erro ao criar o servidor: %v", err)
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("kvdbd escutando em %s", addr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("erro no servidor: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("desligando...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("erro ao desligar: %v", err)
	}
	log.Println("desligado")
}
