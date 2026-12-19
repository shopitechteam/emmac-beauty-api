package main

import (
	"context"
	"log/slog"
	"os"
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
	if !cfg.Mpesa.Ready() {
		slog.Error("M-Pesa is not configured")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	app, err := api.New(ctx, cfg)
	if err != nil {
		slog.Error("startup", "error", err)
		os.Exit(1)
	}
	defer app.Close(context.Background())
	checked, err := app.ReconcilePayments(ctx)
	if err != nil {
		slog.Error("payment reconciliation", "error", err)
		os.Exit(1)
	}
	slog.Info("payments checked", "orders", checked)
}
