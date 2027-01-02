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

	"github.com/emmac-bebox/emmac-bebox-api/internal/api"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		slog.Error("configuration", "error", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := api.New(ctx, cfg)
	if err != nil {
		slog.Error("startup", "error", err)
		os.Exit(1)
	}
	defer app.Close(context.Background())
	reconcileCtx, doneReconcile := context.WithTimeout(context.Background(), time.Minute)
	defer doneReconcile()
	if err := app.ReconcilePendingRestocks(reconcileCtx); err != nil {
		slog.Error("pending stock restoration", "error", err)
		os.Exit(1)
	}
	srv := &http.Server{Addr: cfg.Host + ":" + cfg.Port, Handler: app.Router(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server", "error", err)
			os.Exit(1)
		}
	}()
	slog.Info("Emmac Go API ready", "address", srv.Addr)
	background, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	go app.RunReconcilers(background, 30*time.Second, cfg.Mpesa.Ready())
	go app.RunNotifications(background)
	go app.Warm(background)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	stopBackground()
	shutdown, done := context.WithTimeout(context.Background(), 15*time.Second)
	defer done()
	if err := srv.Shutdown(shutdown); err != nil {
		slog.Error("shutdown", "error", err)
	}
}
