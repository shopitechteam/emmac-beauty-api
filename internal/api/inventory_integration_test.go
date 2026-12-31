package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestInventoryLifecycle follows one variant through the stock ledger:
// on hand = available + reserved at every step, and no step applies twice.
func TestInventoryLifecycle(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	// No Redis: rate limits would otherwise share counters with other runs.
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_inventory_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{}}
	a, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	defer a.store.Drop(ctx)
	r := a.Router()
	request := func(method, path, token, key, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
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
	data := func(res map[string]any) map[string]any { return res["data"].(map[string]any) }
	register := func(email string) string {
		t.Helper()
		status, res := request("POST", "/api/v1/auth/register", "", "", `{"email":"`+email+`","password":"Password123"}`)
		if status != 201 {
			t.Fatalf("register %s: %d %v", email, status, res)
		}
		return data(res)["tokens"].(map[string]any)["accessToken"].(string)
	}
	register("admin@example.com")
	if _, err := a.store.Collection("users").UpdateOne(ctx, bson.M{"email": "admin@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}}}); err != nil {
		t.Fatal(err)
	}
	status, res := request("POST", "/api/v1/auth/admin/login", "", "", `{"email":"admin@example.com","password":"Password123"}`)
	if status != 200 {
		t.Fatalf("admin login: %d %v", status, res)
	}
	admin := data(res)["tokens"].(map[string]any)["accessToken"].(string)
	category := bson.NewObjectID()
	if _, err := a.store.Collection("categories").InsertOne(ctx, bson.M{"_id": category, "name": "Skin", "slug": "skin"}); err != nil {
		t.Fatal(err)
	}

	// Opening stock is recorded in the ledger; a client cannot preset reserved.
	status, res = request("POST", "/api/v1/admin/products", admin, "", `{"name":"Pawpaw Soap","description":"Soap","brand":"Emmac","categoryId":"`+category.Hex()+`","status":"active","variants":[{"sku":"PAW-1","price":400,"stock":4,"reserved":9},{"sku":"PAW-2","price":900,"stock":0}]}`)
	if status != 201 {
		t.Fatalf("create product: %d %v", status, res)
	}
	product := data(res)
	pid := product["id"].(string)
	vid := product["variants"].([]any)[0].(map[string]any)["id"].(string)
	other := product["variants"].([]any)[1].(map[string]any)["id"].(string)
	counts := func(label string, available, reserved, onHand int) {
		t.Helper()
		status, res := request("GET", "/api/v1/admin/products/"+pid, admin, "", "")
		if status != 200 {
			t.Fatalf("%s: read product %d %v", label, status, res)
		}
		v := data(res)["variants"].([]any)[0].(map[string]any)
		got := fmt.Sprint(v["stock"], "/", v["reserved"], "/", v["onHand"])
		if want := fmt.Sprint(available, "/", reserved, "/", onHand); got != want {
			t.Fatalf("%s: available/reserved/on hand = %s, want %s", label, got, want)
		}
	}
	counts("created", 4, 0, 4)
	expiryPath := "/api/v1/admin/products/" + pid + "/variants/" + vid + "/expiry"
	expiryDate := time.Now().UTC().AddDate(0, 0, 10).Format(time.DateOnly)
	if status, res := request("PUT", expiryPath, admin, "", `{"nextExpiryDate":"`+expiryDate+`"}`); status != 200 {
		t.Fatalf("set expiry: %d %v", status, res)
	}
	if status, _ := request("PUT", expiryPath, admin, "", `{"nextExpiryDate":"2026-02-30"}`); status != 422 {
		t.Fatalf("invalid expiry: %d", status)
	}
	counts("expiry recorded", 4, 0, 4)

	// A cart holds no stock, but cannot ask for more than is available.
	buyer := register("buyer@example.com")
	addToCart := func(token string, qty int) (int, map[string]any) {
		return request("POST", "/api/v1/cart/items", token, "", fmt.Sprintf(`{"productId":"%s","variantId":"%s","quantity":%d}`, pid, vid, qty))
	}
	if status, res := addToCart(buyer, 5); status != 409 || !strings.Contains(fmt.Sprint(res), "Only 4 left in stock.") {
		t.Fatalf("over-asking must be refused: %d %v", status, res)
	}
	if status, res := addToCart(buyer, 1); status != 201 {
		t.Fatalf("add to cart: %d %v", status, res)
	}
	counts("in a cart", 4, 0, 4)
	if status, res := request("POST", "/api/v1/cart/items", buyer, "", fmt.Sprintf(`{"productId":"%s","variantId":"%s","quantity":1}`, pid, other)); status != 409 || !strings.Contains(fmt.Sprint(res), "sold out") {
		t.Fatalf("sold-out variant: %d %v", status, res)
	}

	checkout := func(token, key string) string {
		t.Helper()
		status, res := request("POST", "/api/v1/orders", token, key, `{"deliveryOptionId":"pickup","address":{"firstName":"A","lastName":"B","phone":"0712345678","addressLine":"Road","town":"Nyahururu","county":"Laikipia"},"paymentMethod":"cod"}`)
		if status != 201 {
			t.Fatalf("checkout: %d %v", status, res)
		}
		return data(res)["order"].(map[string]any)["reference"].(string)
	}
	orderID := func(reference string) string {
		var o struct {
			ID bson.ObjectID `bson:"_id"`
		}
		if err := a.store.Collection("orders").FindOne(ctx, bson.M{"reference": reference}).Decode(&o); err != nil {
			t.Fatal(err)
		}
		return o.ID.Hex()
	}
	first := checkout(buyer, "inventory-order-1")
	counts("ordered", 3, 1, 4)

	// Saving the product cannot overwrite live counts, and a variant held by an
	// open order cannot be removed.
	status, res = request("PATCH", "/api/v1/admin/products/"+pid, admin, "", `{"variants":[{"sku":"PAW-1","price":400,"stock":100},{"sku":"PAW-2","price":900,"stock":0}]}`)
	if status != 200 {
		t.Fatalf("save product: %d %v", status, res)
	}
	counts("after product save", 3, 1, 4)
	status, res = request("GET", "/api/v1/admin/inventory?expiry=soon", admin, "", "")
	if status != 200 {
		t.Fatalf("read expiry alerts: %d %v", status, res)
	}
	expiring := data(res)["items"].([]any)
	if len(expiring) != 1 || expiring[0].(map[string]any)["nextExpiryDate"] != expiryDate {
		t.Fatalf("product save should preserve expiry: %v", expiring)
	}
	if status, res := request("PUT", expiryPath, admin, "", `{"nextExpiryDate":""}`); status != 200 {
		t.Fatalf("clear expiry: %d %v", status, res)
	}
	status, res = request("PATCH", "/api/v1/admin/products/"+pid, admin, "", `{"variants":[{"sku":"PAW-2","price":900,"stock":0}]}`)
	if status != 409 {
		t.Fatalf("removing a reserved variant must be refused: %d %v", status, res)
	}

	// Shipping takes the units out of reserved and on hand.
	for _, step := range []string{"processing", "shipped"} {
		if status, res := request("PATCH", "/api/v1/admin/orders/"+orderID(first)+"/status", admin, "", `{"status":"`+step+`"}`); status != 200 {
			t.Fatalf("order %s: %d %v", step, status, res)
		}
	}
	counts("shipped", 3, 0, 3)

	// Cancelling releases the reservation once, however often it is retried.
	if status, res := addToCart(buyer, 2); status != 201 {
		t.Fatalf("add to cart: %d %v", status, res)
	}
	second := checkout(buyer, "inventory-order-2")
	counts("second order", 1, 2, 3)
	if status, res := request("POST", "/api/v1/orders/"+second+"/cancel", buyer, "", `{"reason":"Changed my mind"}`); status != 200 {
		t.Fatalf("cancel: %d %v", status, res)
	}
	counts("cancelled", 3, 0, 3)
	if _, err := a.store.Collection("orders").UpdateOne(ctx, bson.M{"reference": second}, bson.M{"$set": bson.M{"stockCommitted": true}}); err != nil {
		t.Fatal(err)
	}
	if err := a.ReconcilePendingRestocks(ctx); err != nil {
		t.Fatal(err)
	}
	counts("release replayed", 3, 0, 3)

	// Adjustments change on hand, apply once per key, and cannot take units
	// that open orders hold.
	adjust := func(key, body string) (int, map[string]any) {
		return request("POST", "/api/v1/admin/products/"+pid+"/stock", admin, key, body)
	}
	for i := 0; i < 2; i++ {
		if status, res := adjust("delivery-2026-12-20", `{"variantId":"`+vid+`","delta":10,"reason":"Delivery received"}`); status != 200 {
			t.Fatalf("adjust: %d %v", status, res)
		}
	}
	counts("delivery received", 13, 0, 13)
	if status, _ := adjust("", `{"variantId":"`+vid+`","delta":-14}`); status != 409 {
		t.Fatalf("adjusting below zero must be refused: %d", status)
	}

	// The history explains every number.
	status, res = request("GET", "/api/v1/admin/products/"+pid+"/stock-movements?variantId="+vid+"&limit=50", admin, "", "")
	if status != 200 {
		t.Fatalf("movements: %d %v", status, res)
	}
	types := []string{}
	for _, item := range data(res)["items"].([]any) {
		m := item.(map[string]any)
		types = append(types, m["type"].(string))
		if m["onHandAfter"].(float64) != m["availableAfter"].(float64)+m["reservedAfter"].(float64) {
			t.Fatalf("on hand must equal available + reserved: %v", m)
		}
	}
	if got := strings.Join(types, ","); got != "adjust,release,reserve,fulfil,reserve,opening" {
		t.Fatalf("ledger, newest first: %s", got)
	}

	// Many buyers racing for the last units: exactly as many succeed as exist.
	inventory := service.NewInventory(a.store.Inventory())
	productID, _ := bson.ObjectIDFromHex(pid)
	variantID, _ := bson.ObjectIDFromHex(vid)
	var wins, soldOut int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := inventory.Reserve(ctx, bson.NewObjectID(), []service.StockLine{{ID: bson.NewObjectID(), ProductID: productID, VariantID: variantID, Quantity: 1}})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				wins++
			case errors.Is(err, service.ErrInsufficientStock):
				soldOut++
			default:
				t.Errorf("reserve: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins != 13 || soldOut != 7 {
		t.Fatalf("13 units for 20 buyers: %d reserved, %d sold out", wins, soldOut)
	}
	counts("sold out", 0, 13, 13)
}
