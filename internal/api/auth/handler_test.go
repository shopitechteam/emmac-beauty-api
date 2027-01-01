package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAuthFlow(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	cfg := config.Config{MongoURI: uri, Database: "emmac_auth_test_" + bson.NewObjectID().Hex(), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4}
	store, err := repository.Open(context.Background(), cfg.MongoURI, cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(context.Background())
	defer store.Drop(context.Background())
	r := gin.New()
	New(cfg, store).Register(r.Group("/api/v1"), func(string, int64, time.Duration) gin.HandlerFunc {
		return func(c *gin.Context) { c.Next() }
	}, nil)
	request := func(method, path, token, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		r.ServeHTTP(rec, req)
		out := map[string]any{}
		if rec.Body.Len() != 0 {
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Code, out
	}
	status, result := request(http.MethodPost, "/api/v1/auth/register", "", `{"email":"Buyer@Example.com","password":"Password123"}`)
	if status != http.StatusCreated {
		t.Fatalf("register: %d %v", status, result)
	}
	tokens := result["data"].(map[string]any)["tokens"].(map[string]any)
	access := tokens["accessToken"].(string)
	refresh := tokens["refreshToken"].(string)
	status, result = request(http.MethodGet, "/api/v1/auth/me", access, "")
	if status != http.StatusOK || result["data"].(map[string]any)["email"] != "buyer@example.com" {
		t.Fatalf("profile: %d %v", status, result)
	}
	status, result = request(http.MethodPost, "/api/v1/auth/refresh", "", `{"refreshToken":"`+refresh+`"}`)
	if status != http.StatusOK {
		t.Fatalf("refresh: %d %v", status, result)
	}
	newRefresh := result["data"].(map[string]any)["tokens"].(map[string]any)["refreshToken"].(string)
	status, _ = request(http.MethodPost, "/api/v1/auth/refresh", "", `{"refreshToken":"`+refresh+`"}`)
	if status != http.StatusUnauthorized {
		t.Fatalf("old refresh token should fail: %d", status)
	}
	status, _ = request(http.MethodPost, "/api/v1/auth/logout", "", `{"refreshToken":"`+newRefresh+`"}`)
	if status != http.StatusNoContent {
		t.Fatalf("logout: %d", status)
	}
	status, _ = request(http.MethodPost, "/api/v1/auth/refresh", "", `{"refreshToken":"`+newRefresh+`"}`)
	if status != http.StatusUnauthorized {
		t.Fatalf("logged out refresh token should fail: %d", status)
	}
	status, _ = request(http.MethodPost, "/api/v1/auth/admin/login", "", `{"email":"buyer@example.com","password":"Password123"}`)
	if status != http.StatusUnauthorized {
		t.Fatalf("customer admin login should fail: %d", status)
	}
}
