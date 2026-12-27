package main

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/ca-x/tinybox/internal/api"
	"github.com/ca-x/tinybox/internal/vm"
)

//go:embed all:web/dist
var assets embed.FS

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func main() {
	if err := run(); err != nil {
		slog.Error("tinybox", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	web, err := fs.Sub(assets, "web/dist")
	if err != nil {
		return err
	}
	budget, err := strconv.Atoi(env("TINYBOX_BUDGET_MIB", "2048"))
	if err != nil {
		return err
	}
	m, err := vm.Open(ctx, vm.Config{
		Data:     env("TINYBOX_DATA", "data"),
		Guest:    env("TINYBOX_GUEST", "guest"),
		Exchange: os.Getenv("TINYBOX_EXCHANGE"),
		Budget:   budget,
	})
	if err != nil {
		return err
	}
	defer m.Close()
	handler, err := api.New(m, web, os.Getenv("TINYBOX_TOKEN"), os.Getenv("TINYBOX_GATEWAY_KEY"))
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              env("TINYBOX_ADDR", "127.0.0.1:8080"),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16384,
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
	}()
	slog.Info("TinyBox ready", "addr", server.Addr)
	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	<-drained
	return nil
}
