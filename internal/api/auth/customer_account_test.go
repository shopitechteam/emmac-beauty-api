package auth

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestCustomerAccountManagement(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	cfg := config.Config{MongoURI: uri, Database: "emmac_account_test_" + bson.NewObjectID().Hex(), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4}
	store, err := repository.Open(context.Background(), cfg.MongoURI, cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(context.Background())
	defer store.Drop(context.Background())
	r := gin.New()
	New(cfg, store).Register(r.Group("/api/v1"), func(string, int64, time.Duration) gin.HandlerFunc { return func(c *gin.Context) { c.Next() } }, nil)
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
	must := func(status, want int, body map[string]any) {
		t.Helper()
		if status != want {
			t.Fatalf("status %d, want %d: %v", status, want, body)
		}
	}
	status, result := request("POST", "/api/v1/auth/register", "", `{"email":"buyer@example.com","password":"Password123","firstName":"Amina","lastName":"Otieno"}`)
	must(status, 201, result)
	access := result["data"].(map[string]any)["tokens"].(map[string]any)["accessToken"].(string)
	userID, _ := bson.ObjectIDFromHex(result["data"].(map[string]any)["user"].(map[string]any)["id"].(string))
	status, result = request("PATCH", "/api/v1/auth/me", access, `{"firstName":"Amina","lastName":"Otieno","phone":"not-a-phone"}`)
	must(status, 422, result)
	status, result = request("PATCH", "/api/v1/auth/me", access, `{"firstName":"Amina","lastName":"Wanjiku","phone":"0712345678"}`)
	must(status, 200, result)
	if result["data"].(map[string]any)["phone"] != "+254712345678" {
		t.Fatalf("phone not normalized: %v", result)
	}
	first := `{"label":"Home","firstName":"Amina","lastName":"Wanjiku","phone":"0712345678","addressLine":"Kilimani","town":"Nairobi","county":"Nairobi"}`
	status, result = request("POST", "/api/v1/auth/addresses", access, first)
	must(status, 201, result)
	firstID := result["data"].(map[string]any)["id"].(string)
	if result["data"].(map[string]any)["isDefault"] != true {
		t.Fatalf("first address must be default: %v", result)
	}
	staleUser, err := store.Users().ActiveByID(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	second := `{"label":"Work","firstName":"Amina","lastName":"Wanjiku","phone":"0712345678","addressLine":"Westlands","town":"Nairobi","county":"Nairobi"}`
	status, result = request("POST", "/api/v1/auth/addresses", access, second)
	must(status, 201, result)
	if saved, err := store.Users().ReplaceAddresses(context.Background(), userID, staleUser.UpdatedAt, staleUser.Addresses); err != nil || saved {
		t.Fatalf("stale address update was accepted: saved=%v err=%v", saved, err)
	}
	secondID := result["data"].(map[string]any)["id"].(string)
	status, result = request("PATCH", "/api/v1/auth/addresses/"+secondID, access, `{"label":"Work","firstName":"Amina","lastName":"Wanjiku","phone":"0712345678","addressLine":"Parklands","town":"Nairobi","county":"Nairobi","isDefault":true}`)
	must(status, 200, result)
	status, result = request("GET", "/api/v1/auth/addresses", access, "")
	must(status, 200, result)
	addresses := result["data"].([]any)
	if addresses[0].(map[string]any)["isDefault"] != false || addresses[1].(map[string]any)["isDefault"] != true {
		t.Fatalf("default selection failed: %v", addresses)
	}
	status, result = request("DELETE", "/api/v1/auth/addresses/"+secondID, access, "")
	must(status, 200, result)
	status, result = request("GET", "/api/v1/auth/addresses", access, "")
	must(status, 200, result)
	addresses = result["data"].([]any)
	if len(addresses) != 1 || addresses[0].(map[string]any)["id"] != firstID || addresses[0].(map[string]any)["isDefault"] != true {
		t.Fatalf("default promotion failed: %v", addresses)
	}
	status, result = request("POST", "/api/v1/auth/password", access, `{"currentPassword":"wrong","newPassword":"NewPassword123"}`)
	must(status, 403, result)
	status, result = request("POST", "/api/v1/auth/password", access, `{"currentPassword":"Password123","newPassword":"NewPassword123"}`)
	must(status, 200, result)
	status, result = request("GET", "/api/v1/auth/me", access, "")
	must(status, 401, result)
	status, result = request("POST", "/api/v1/auth/login", "", `{"email":"buyer@example.com","password":"Password123"}`)
	must(status, 401, result)
	status, result = request("POST", "/api/v1/auth/login", "", `{"email":"buyer@example.com","password":"NewPassword123"}`)
	must(status, 200, result)
	access = result["data"].(map[string]any)["tokens"].(map[string]any)["accessToken"].(string)
	_, err = store.Collection("orders").InsertOne(context.Background(), bson.M{"_id": bson.NewObjectID(), "user": userID, "status": "pending"})
	if err != nil {
		t.Fatal(err)
	}
	status, result = request("DELETE", "/api/v1/auth/me", access, `{"password":"NewPassword123"}`)
	must(status, 409, result)
	_, err = store.Collection("orders").UpdateOne(context.Background(), bson.M{"user": userID}, bson.M{"$set": bson.M{"status": "delivered"}})
	if err != nil {
		t.Fatal(err)
	}
	status, result = request("DELETE", "/api/v1/auth/me", access, `{"password":"NewPassword123"}`)
	must(status, 200, result)
	status, result = request("GET", "/api/v1/auth/me", access, "")
	must(status, 401, result)
	status, result = request("POST", "/api/v1/auth/register", "", `{"email":"buyer@example.com","password":"Password123"}`)
	must(status, 201, result)
}
