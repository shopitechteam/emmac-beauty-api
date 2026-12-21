package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPublicProductSearch(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	// No Redis: rate limits would otherwise share counters with other runs.
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_search_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: 30 * 24 * time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{}}
	a, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(context.Background())
	defer a.store.Drop(context.Background())

	categoryID, childID, productID := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err = a.store.Collection("categories").InsertMany(context.Background(), []any{
		bson.M{"_id": categoryID, "name": "Skincare", "slug": "skincare", "isActive": true, "level": 1},
		bson.M{"_id": childID, "name": "Face treatments", "slug": "face-treatments", "parent": categoryID, "isActive": true, "level": 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.store.Collection("products").InsertOne(context.Background(), bson.M{
		"_id": productID, "name": "Glow Serum", "slug": "glow-serum", "description": "Hydrating formula", "brand": "Emmac", "brandSlug": "emmac", "category": childID, "status": "active", "variants": bson.A{}, "minPrice": 500, "maxPrice": 500, "createdAt": time.Now(), "updatedAt": time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, term := range []string{"serum", "Emmac", "hydrating", "skincare"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/products?q="+term, nil)
		a.Router().ServeHTTP(rec, req)
		var result struct {
			Success bool `json:"success"`
			Data    struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || !result.Success || len(result.Data.Items) != 1 || result.Data.Items[0]["id"] != productID.Hex() {
			t.Fatalf("search %q: status %d, body %s", term, rec.Code, rec.Body.String())
		}
	}
}
