package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "admin" {
		slog.Error("usage: go run ./cmd/seed admin")
		os.Exit(2)
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		slog.Error("configuration", "error", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	store, err := repository.Open(ctx, cfg.MongoURI, cfg.Database)
	if err != nil {
		slog.Error("database", "error", err)
		os.Exit(1)
	}
	defer store.Close(context.Background())
	err = seedAdmin(ctx, store, cfg)
	if err != nil {
		slog.Error("seed failed", "error", err)
		os.Exit(1)
	}
}

func seedAdmin(ctx context.Context, store *repository.Store, cfg config.Config) error {
	email := strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_EMAIL")))
	password := os.Getenv("ADMIN_PASSWORD")
	if !service.ValidRegistration(email, password) {
		return errors.New("ADMIN_EMAIL and a strong ADMIN_PASSWORD are required")
	}
	hash, err := service.NewAuth(cfg.JWTSecret, cfg.BcryptCost).HashPassword(password)
	if err != nil {
		return err
	}
	firstName := strings.TrimSpace(os.Getenv("ADMIN_FIRST_NAME"))
	if firstName == "" {
		firstName = "Admin"
	}
	now := time.Now().UTC()
	values := bson.M{"email": email, "passwordHash": hash, "firstName": firstName, "roles": bson.A{"admin"}, "status": "active", "emailVerified": true, "providers": bson.A{bson.M{"provider": "local", "providerId": email, "email": email}}, "updatedAt": now}
	if lastName := strings.TrimSpace(os.Getenv("ADMIN_LAST_NAME")); lastName != "" {
		values["lastName"] = lastName
	}
	_, err = store.Collection("users").UpdateOne(ctx, bson.M{"email": email}, bson.M{"$set": values, "$setOnInsert": bson.M{"_id": bson.NewObjectID(), "createdAt": now, "refreshTokens": bson.A{}}}, options.UpdateOne().SetUpsert(true))
	if err == nil {
		slog.Info("admin account ready", "email", email)
	}
	return err
}
