package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCheckoutSavesAddress(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	// No Redis: rate limits would otherwise share counters with other runs.
	cfg := config.Config{Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_address_test_" + bson.NewObjectID().Hex(), JWTSecret: strings.Repeat("s", 32), AccessTTL: time.Hour, RefreshTTL: time.Hour, BcryptCost: 4}
	a, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	defer a.store.Drop(ctx)
	r := a.Router()
	token := ""
	request := func(method, path, key, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		r.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	status, res := request("POST", "/api/v1/auth/register", "", `{"email":"address@example.com","password":"Password123"}`)
	if status != 201 {
		t.Fatalf("register: %d %v", status, res)
	}
	token = res["data"].(map[string]any)["tokens"].(map[string]any)["accessToken"].(string)
	pid, vid, now := bson.NewObjectID(), bson.NewObjectID(), time.Now().UTC()
	if _, err = a.store.Collection("products").InsertOne(ctx, bson.M{"_id": pid, "name": "Serum", "slug": "serum", "brand": "Emmac", "brandSlug": "emmac", "category": bson.NewObjectID(), "status": "active", "variants": bson.A{bson.M{"_id": vid, "sku": "SER-1", "price": 500, "stock": 50, "isActive": true, "imageKeys": bson.A{}}}, "minPrice": 500, "maxPrice": 500, "inStock": true, "createdAt": now, "updatedAt": now}); err != nil {
		t.Fatal(err)
	}
	address := func(line, phone string) string {
		return fmt.Sprintf(`"firstName":"Amina","lastName":"Wanjiku","phone":"%s","addressLine":"%s","town":"Nyahururu","county":"Laikipia"`, phone, line)
	}
	orders := 0
	checkout := func(fields string) {
		t.Helper()
		orders++
		if status, res := request("POST", "/api/v1/cart/items", "", `{"productId":"`+pid.Hex()+`","variantId":"`+vid.Hex()+`","quantity":1}`); status != 201 {
			t.Fatalf("cart: %d %v", status, res)
		}
		key, body := fmt.Sprintf("address-order-%d", orders), `{"deliveryOptionId":"pickup","address":{`+fields+`},"paymentMethod":"cod"}`
		if status, res := request("POST", "/api/v1/orders", key, body); status != 201 {
			t.Fatalf("checkout: %d %v", status, res)
		}
		// A retried checkout must not save anything again.
		if status, res := request("POST", "/api/v1/orders", key, body); status != 200 {
			t.Fatalf("retry: %d %v", status, res)
		}
	}
	// expect lists the saved streets in order, with * after the default.
	expect := func(want ...string) []any {
		t.Helper()
		_, res := request("GET", "/api/v1/auth/addresses", "", "")
		list := res["data"].([]any)
		got := []string{}
		for _, item := range list {
			saved := item.(map[string]any)
			line := saved["addressLine"].(string)
			if saved["isDefault"] == true {
				line += "*"
			}
			got = append(got, line)
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("saved addresses: got %v, want %v", got, want)
		}
		return list
	}

	checkout(address("Maina Road", "0712345678"))
	first := expect("Maina Road*")[0].(map[string]any)
	if first["label"] != "Nyahururu" || first["phone"] != "+254712345678" || first["id"] == "" {
		t.Fatalf("first address: %v", first)
	}
	// The same address, typed differently, is not a new one.
	checkout(address("  maina   ROAD ", "+254712345678"))
	expect("Maina Road*")
	// A second address keeps the customer's default.
	checkout(address("Ol Kalou Road", "0712345678"))
	expect("Maina Road*", "Ol Kalou Road")
	// Without any default, the address used becomes it.
	if _, err = a.store.Collection("users").UpdateOne(ctx, bson.M{"email": "address@example.com"}, bson.M{"$set": bson.M{"addresses.0.isDefault": false}}); err != nil {
		t.Fatal(err)
	}
	checkout(address("Ol Kalou Road", "0712345678"))
	expect("Maina Road", "Ol Kalou Road*")
	// Adding a saved address again relabels it instead of copying it.
	status, res = request("POST", "/api/v1/auth/addresses", "", `{"label":"Work",`+address("Maina Road", "0712345678")+`}`)
	if data := res["data"].(map[string]any); status != 200 || data["id"] != first["id"] || data["label"] != "Work" {
		t.Fatalf("repeated address: %d %v", status, res)
	}
	expect("Maina Road", "Ol Kalou Road*")
	// A full address book never blocks an order.
	want := []string{"Maina Road", "Ol Kalou Road*"}
	for i := len(want); i < 10; i++ {
		line := fmt.Sprintf("Plot %d", i)
		want = append(want, line)
		if status, res := request("POST", "/api/v1/auth/addresses", "", `{"label":"Home",`+address(line, "0712345678")+`}`); status != 201 {
			t.Fatalf("address %d: %d %v", i, status, res)
		}
	}
	checkout(address("Eleventh Street", "0712345678"))
	expect(want...)
}
