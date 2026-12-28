package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yazu-codes/scanme-ordering.git/internal/config"
	"github.com/yazu-codes/scanme-ordering.git/internal/database"
	"github.com/yazu-codes/scanme-ordering.git/internal/handlers"
	"github.com/yazu-codes/scanme-ordering.git/internal/menus"
	"github.com/yazu-codes/scanme-ordering.git/internal/repository"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("component", "ordering_service"))
	if err := run(); err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := database.Connect(cfg.DSN)
	if err != nil {
		return err
	}

	orders := &service.OrderService{
		Orders:   &repository.OrderRepository{DB: db},
		Menus:    menus.NewClient(cfg.MenuServiceURL),
		Currency: cfg.Currency,
		Location: cfg.Location,
	}
	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handlers.NewRouter(cfg, orders),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		// Let requests in progress finish when a new version is deployed.
		timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		server.Shutdown(timeout)
	}()

	slog.Info("listening", "port", cfg.Port)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
