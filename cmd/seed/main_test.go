package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSeedAdmin(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	store, err := repository.Open(ctx, uri, "emmac_seed_test_"+time.Now().Format("150405000000"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	defer store.Drop(ctx)
	t.Setenv("ADMIN_EMAIL", "owner@example.com")
	t.Setenv("ADMIN_PASSWORD", "SecurePassword123")
	if err := seedAdmin(ctx, store, config.Config{JWTSecret: "test-secret", BcryptCost: 4}); err != nil {
		t.Fatal(err)
	}
	var admin struct {
		PasswordHash string   `bson:"passwordHash"`
		Roles        []string `bson:"roles"`
	}
	if err := store.Collection("users").FindOne(ctx, bson.M{"email": "owner@example.com"}).Decode(&admin); err != nil {
		t.Fatal(err)
	}
	if !service.NewAuth("test-secret", 4).CheckPassword(admin.PasswordHash, "SecurePassword123") || !service.HasRole(admin.Roles, "admin") {
		t.Fatal("admin credentials or role missing")
	}
}
