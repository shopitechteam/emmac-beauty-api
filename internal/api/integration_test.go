package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/catalog"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCommerceFlow(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	// No Redis: rate limits would otherwise share counters with other runs.
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_go_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: 30 * 24 * time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{}}
	a, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(context.Background())
	defer a.store.Drop(context.Background())
	r := a.Router()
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
		if method == "POST" && path == "/api/v1/orders" {
			req.Header.Set("Idempotency-Key", "checkout-test-1")
		}
		r.ServeHTTP(rec, req)
		out := map[string]any{}
		if rec.Body.Len() > 0 {
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Code, out
	}
	status, res := request("POST", "/api/v1/auth/register", "", `{"email":"shopper@example.com","password":"Password123"}`)
	if status != 201 {
		t.Fatalf("register: %d %v", status, res)
	}
	token := res["data"].(map[string]any)["tokens"].(map[string]any)["accessToken"].(string)
	status, res = request("GET", "/api/v1/auth/me", token, "")
	if status != 200 {
		t.Fatalf("me: %d %v", status, res)
	}
	pid, vid := bson.NewObjectID(), bson.NewObjectID()
	now := time.Now().UTC()
	_, err = a.store.Collection("products").InsertOne(context.Background(), bson.M{"_id": pid, "name": "Serum", "slug": "serum", "description": "Serum", "brand": "Emmac", "brandSlug": "emmac", "category": bson.NewObjectID(), "status": "active", "variants": bson.A{bson.M{"_id": vid, "sku": "SER-1", "price": 500, "stock": 3, "lowStockThreshold": 1, "isActive": true, "imageKeys": bson.A{}}}, "minPrice": 500, "maxPrice": 500, "inStock": true, "createdAt": now, "updatedAt": now})
	if err != nil {
		t.Fatal(err)
	}
	status, res = request("GET", "/api/v1/products/serum", "", "")
	if status != 200 {
		t.Fatalf("product: %d %v", status, res)
	}
	status, res = request("POST", "/api/v1/cart/items", token, `{"productId":"`+pid.Hex()+`","variantId":"`+vid.Hex()+`","quantity":2}`)
	if status != 201 {
		t.Fatalf("cart: %d %v", status, res)
	}
	status, res = request("POST", "/api/v1/orders", token, `{"deliveryOptionId":"nyahururu","address":{"firstName":"A","lastName":"B","phone":"0712345678","addressLine":"Road","town":"Kisumu","county":"Kisumu"},"paymentMethod":"cod"}`)
	if status != 422 || !strings.Contains(fmt.Sprint(res), "unavailable for the selected county") {
		t.Fatalf("Nyahururu delivery must reject a Kisumu address: %d %v", status, res)
	}
	status, res = request("POST", "/api/v1/orders", token, `{"deliveryOptionId":"nyahururu","address":{"firstName":"A","lastName":"B","phone":"0712345678","addressLine":"Road","town":"Nyahururu","county":"Laikipia"},"paymentMethod":"cod"}`)
	if status != 422 || !strings.Contains(fmt.Sprint(res), "only for orders you pick up") {
		t.Fatalf("pay at the shop must be refused for delivered orders: %d %v", status, res)
	}
	status, res = request("POST", "/api/v1/orders", token, `{"deliveryOptionId":"pickup","address":{"firstName":"A","lastName":"B","phone":"0712345678","addressLine":"Road","town":"Nairobi","county":"Nairobi"},"paymentMethod":"cod"}`)
	if status != http.StatusCreated {
		t.Fatalf("checkout: %d %v", status, res)
	}
	order := res["data"].(map[string]any)["order"].(map[string]any)
	if order["reference"] == "" {
		t.Fatal("missing order reference")
	}
	status, res = request("POST", "/api/v1/orders", token, `{"deliveryOptionId":"pickup","address":{"firstName":"A","lastName":"B","phone":"0712345678","addressLine":"Road","town":"Nairobi","county":"Nairobi"},"paymentMethod":"cod"}`)
	if status != 200 || res["data"].(map[string]any)["order"].(map[string]any)["reference"] != order["reference"] {
		t.Fatalf("checkout retry must return same order: %d %v", status, res)
	}
	var p catalog.Product
	if err := a.store.Collection("products").FindOne(context.Background(), bson.M{"_id": pid}).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if p.Variants[0].Stock != 1 {
		t.Fatalf("stock after checkout: %d", p.Variants[0].Stock)
	}
	var cancels sync.WaitGroup
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		cancels.Add(1)
		go func() {
			defer cancels.Done()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/api/v1/orders/"+order["reference"].(string)+"/cancel", strings.NewReader(`{"reason":"Changed mind"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+token)
			r.ServeHTTP(rec, req)
			results <- rec.Code
		}()
	}
	cancels.Wait()
	close(results)
	counts := map[int]int{}
	for code := range results {
		counts[code]++
	}
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatalf("concurrent cancellations: %v", counts)
	}
	if err := a.store.Collection("products").FindOne(context.Background(), bson.M{"_id": pid}).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if p.Variants[0].Stock != 3 {
		t.Fatalf("stock after cancel: %d", p.Variants[0].Stock)
	}
	status, _ = request("POST", "/api/v1/orders/"+order["reference"].(string)+"/cancel", token, `{"reason":"Again"}`)
	if status != 409 {
		t.Fatalf("repeat cancellation should conflict: %d", status)
	}
	if err := a.ReconcilePendingRestocks(context.Background()); err != nil {
		t.Fatalf("restock reconciliation: %v", err)
	}
	if err := a.store.Collection("products").FindOne(context.Background(), bson.M{"_id": pid}).Decode(&p); err != nil || p.Variants[0].Stock != 3 {
		t.Fatalf("stock after reconciliation: %d %v", p.Variants[0].Stock, err)
	}
	_, err = a.store.Collection("users").UpdateOne(context.Background(), bson.M{"email": "shopper@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}}})
	if err != nil {
		t.Fatal(err)
	}
	status, res = request("POST", "/api/v1/auth/admin/login", "", `{"email":"shopper@example.com","password":"Password123"}`)
	if status != 200 {
		t.Fatalf("admin login: %d %v", status, res)
	}
	adminToken := res["data"].(map[string]any)["tokens"].(map[string]any)["accessToken"].(string)
	status, res = request("GET", "/api/v1/admin/orders?q="+order["reference"].(string), adminToken, "")
	if status != 200 || len(res["data"].(map[string]any)["items"].([]any)) != 1 {
		t.Fatalf("admin order reference search: %d %v", status, res)
	}
	status, res = request("POST", "/api/v1/admin/categories", adminToken, `{"name":"Skin Care","level":1}`)
	if status != 201 {
		t.Fatalf("create category: %d %v", status, res)
	}
	categoryID := res["data"].(map[string]any)["id"].(string)
	status, res = request("POST", "/api/v1/admin/products", adminToken, `{"name":"Face Cream","description":"Cream","brand":"Emmac","categoryId":"`+categoryID+`","variants":[{"sku":"CRM-1","price":1000,"stock":5}]}`)
	if status != 201 {
		t.Fatalf("create product: %d %v", status, res)
	}
	status, res = request("GET", "/api/v1/products/face-cream", "", "")
	if status != 404 {
		t.Fatalf("draft product leaked publicly: %d %v", status, res)
	}
}
