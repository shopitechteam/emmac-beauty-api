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
	otherCategory, otherProduct, variantID := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err = a.store.Collection("categories").InsertMany(context.Background(), []any{
		bson.M{"_id": categoryID, "name": "Skincare", "slug": "skincare", "isActive": true, "level": 1},
		bson.M{"_id": childID, "name": "Face treatments", "slug": "face-treatments", "parent": categoryID, "isActive": true, "level": 2},
		bson.M{"_id": otherCategory, "name": "Fragrance", "slug": "fragrance", "isActive": true, "level": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_, err = a.store.Collection("products").InsertMany(context.Background(), []any{
		bson.M{"_id": productID, "name": "Glow Serum", "slug": "glow-serum", "description": "Hydrating formula", "brand": "Emmac", "brandSlug": "emmac", "category": childID, "status": "active", "inStock": true, "isOnSale": true, "ratingAverage": 4.5, "reviewCount": 2, "minPrice": 500, "maxPrice": 500, "createdAt": now, "updatedAt": now, "tags": bson.A{"face-care"},
			"variants": bson.A{bson.M{"_id": variantID, "isActive": true, "stock": 2, "lowStockThreshold": 3, "costPrice": 300, "barcode": "4006381333931", "price": 500, "compareAtPrice": 600, "imageKeys": bson.A{"serum.jpg"}, "attributes": bson.A{bson.M{"name": "Size", "value": "30ml"}}}}},
		bson.M{"_id": otherProduct, "name": "Rose Mist", "slug": "rose-mist", "brand": "Legacy Beauty", "category": otherCategory, "status": "active", "minPrice": 500, "createdAt": now},
		bson.M{"name": "Unpublished Serum", "slug": "unpublished-serum", "brand": "Draft", "category": childID, "status": "draft", "inStock": true, "minPrice": 1000},
	})
	if err != nil {
		t.Fatal(err)
	}

	router := a.Router()
	request := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	for _, tc := range []struct {
		query string
		id    bson.ObjectID
		total int
	}{
		{"q=serum", productID, 1},
		{"q=Emmac", productID, 1},
		{"q=hydrating", productID, 1},
		{"q=skincare", productID, 1},
		{"tag=face-care", productID, 1},
		{"categorySlug=skincare&brand=Emmac&inStock=true&onSale=true&minRating=4&minPrice=500&maxPrice=500", productID, 1},
		{"categorySlug=skincare&category=" + otherCategory.Hex(), bson.NilObjectID, 0},
		{"categorySlug=unknown&ids=" + productID.Hex(), bson.NilObjectID, 0},
		{"sort=price_asc&limit=1", productID, 2},
		{"sort=price_asc&limit=1&page=2", otherProduct, 2},
		{"sort=price_desc&limit=1", otherProduct, 2},
		{"limit=1&page=3", bson.NilObjectID, 2},
	} {
		rec := request("/api/v1/products?" + tc.query)
		var result struct {
			Success bool `json:"success"`
			Data    struct {
				Items []map[string]any `json:"items"`
				Meta  struct {
					Total int `json:"total"`
				} `json:"meta"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		items := result.Data.Items
		if rec.Code != 200 || !result.Success || result.Data.Meta.Total != tc.total {
			t.Fatalf("list %q: status %d, body %s", tc.query, rec.Code, rec.Body.String())
		}
		if tc.id.IsZero() {
			if len(items) != 0 {
				t.Fatalf("list %q: wanted an empty page, got %v", tc.query, items)
			}
			continue
		}
		if len(items) != 1 || items[0]["id"] != tc.id.Hex() {
			t.Fatalf("list %q: want %s, got %v", tc.query, tc.id.Hex(), items)
		}
		if tc.id == productID {
			media := items[0]["variantMedia"].([]any)
			if items[0]["stockState"] != "low" || items[0]["compareAtPrice"] != float64(600) || len(media) != 1 || media[0].(map[string]any)["label"] != "Size 30ml" {
				t.Fatalf("projected product card is incomplete: %v", items[0])
			}
		}
	}
	if rec := request("/api/v1/products?minRating=NaN"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("NaN rating: status %d, body %s", rec.Code, rec.Body.String())
	}

	// The full view carries what the product page shows, and nothing for staff only.
	rec := request("/api/v1/products?view=detail&q=serum")
	body := rec.Body.String()
	for _, want := range []string{`"description":"Hydrating formula"`, `"gtin":"4006381333931"`, `"total":1`, `"updatedAt":"` + now.UTC().Format("2006-01-02")} {
		if rec.Code != 200 || !strings.Contains(body, want) {
			t.Fatalf("view=detail: status %d, %s missing from %s", rec.Code, want, body)
		}
	}
	for _, private := range []string{"costPrice", "barcode", "reserved", "unpublished"} {
		if strings.Contains(body, private) {
			t.Fatalf("view=detail leaks %s: %s", private, body)
		}
	}
	if body := request("/api/v1/products?q=serum").Body.String(); !strings.Contains(body, `"updatedAt":"`+now.UTC().Format("2006-01-02")) || strings.Contains(body, "gtin") {
		t.Fatalf("product card: %s", body)
	}

	rec = request("/api/v1/products/facets")
	var facets struct {
		Data struct {
			Total  int            `json:"total"`
			Counts map[string]int `json:"counts"`
			Price  map[string]int `json:"price"`
			Brands []struct {
				Slug  string `json:"slug"`
				Count int    `json:"count"`
			} `json:"brands"`
			Categories []struct {
				Slug  string `json:"slug"`
				Count int    `json:"count"`
			} `json:"categories"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &facets); err != nil {
		t.Fatal(err)
	}
	d := facets.Data
	if rec.Code != 200 || d.Total != 2 || d.Counts["inStock"] != 1 || d.Counts["onSale"] != 1 || d.Counts["reviewed"] != 1 || d.Price["min"] != 500 || d.Price["max"] != 500 || len(d.Brands) != 2 || len(d.Categories) != 3 {
		t.Fatalf("facets: status %d, body %s", rec.Code, rec.Body.String())
	}
	if d.Brands[1].Slug != "legacy-beauty" || d.Brands[1].Count != 1 || d.Categories[1].Slug != "skincare" || d.Categories[1].Count != 1 {
		t.Fatalf("legacy brand or parent category missing from facets: %s", rec.Body.String())
	}
}
