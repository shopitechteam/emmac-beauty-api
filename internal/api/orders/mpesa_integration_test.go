package orders_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/catalog"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/orders"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMPesaOrderFlow(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	var pushes atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/v1/generate":
			_, _ = w.Write([]byte(`{"access_token":"mock-token","expires_in":"3599"}`))
		case "/mpesa/stkpush/v1/processrequest":
			id := pushes.Add(1)
			_, _ = w.Write([]byte(fmt.Sprintf(`{"ResponseCode":"0","CheckoutRequestID":"ws_%d","MerchantRequestID":"mr_%d"}`, id, id)))
		case "/mpesa/stkpushquery/v1/query":
			_, _ = w.Write([]byte(`{"ResultCode":"0","ResultDesc":"Processed"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	callbackToken := strings.Repeat("x", 40)
	mpesa := config.MpesaConfig{BaseURL: provider.URL, ConsumerKey: "key", ConsumerSecret: "secret", Shortcode: "174379", Passkey: "passkey", PartyB: "174379", TransactionType: "CustomerPayBillOnline", CallbackURL: "https://example.test/api/v1/payments/stk/" + callbackToken, CallbackToken: callbackToken}
	cfg := config.Config{Version: "v1", MongoURI: uri, Database: "emmac_mpesa_test_" + time.Now().Format("150405000000"), JWTSecret: strings.Repeat("s", 32), AccessTTL: time.Hour, RefreshTTL: time.Hour, BcryptCost: 4, Mpesa: mpesa}
	a, err := api.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(context.Background())
	store, err := repository.Open(context.Background(), cfg.MongoURI, cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(context.Background())
	defer store.Drop(context.Background())
	r := a.Router()
	request := func(method, path, bearer, key, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		r.ServeHTTP(rec, req)
		out := map[string]any{}
		if rec.Body.Len() > 0 {
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
		}
		return rec.Code, out
	}
	status, res := request("POST", "/api/v1/auth/register", "", "", `{"email":"mpesa@example.com","password":"Password123"}`)
	if status != 201 {
		t.Fatalf("register: %d %v", status, res)
	}
	token := res["data"].(map[string]any)["tokens"].(map[string]any)["accessToken"].(string)
	pid, vid := bson.NewObjectID(), bson.NewObjectID()
	now := time.Now().UTC()
	_, err = store.Collection("products").InsertOne(context.Background(), bson.M{"_id": pid, "name": "Serum", "slug": "serum", "brand": "Emmac", "brandSlug": "emmac", "category": bson.NewObjectID(), "status": "active", "variants": bson.A{bson.M{"_id": vid, "sku": "SER-1", "price": 500, "stock": 3, "isActive": true, "imageKeys": bson.A{}}}, "minPrice": 500, "maxPrice": 500, "inStock": true, "createdAt": now, "updatedAt": now})
	if err != nil {
		t.Fatal(err)
	}
	addToCart := func() {
		status, res := request("POST", "/api/v1/cart/items", token, "", `{"productId":"`+pid.Hex()+`","variantId":"`+vid.Hex()+`","quantity":1}`)
		if status != 201 {
			t.Fatalf("cart: %d %v", status, res)
		}
	}
	checkout := func(key string) string {
		status, res := request("POST", "/api/v1/orders", token, key, `{"deliveryOptionId":"pickup","address":{"firstName":"A","lastName":"B","phone":"0712345678","addressLine":"Road","town":"Nairobi","county":"Nairobi"},"paymentMethod":"mpesa","mpesaPhone":"0712345678"}`)
		if status != 201 {
			t.Fatalf("checkout: %d %v", status, res)
		}
		order := res["data"].(map[string]any)["order"].(map[string]any)
		if order["payment"].(map[string]any)["status"] != "pending" {
			t.Fatalf("payment not pending: %v", order)
		}
		return order["reference"].(string)
	}
	callback := func(id string, code int, metadata string) (int, map[string]any) {
		body := fmt.Sprintf(`{"Body":{"stkCallback":{"CheckoutRequestID":"%s","ResultCode":%d,"ResultDesc":"Result","CallbackMetadata":{"Item":%s}}}}`, id, code, metadata)
		return request("POST", "/api/v1/payments/stk/"+callbackToken, "", "", body)
	}
	addToCart()
	first := checkout("mpesa-order-1")
	status, res = request("POST", "/api/v1/orders", token, "mpesa-order-1", `{"deliveryOptionId":"pickup","address":{"firstName":"A","lastName":"B","phone":"0712345678","addressLine":"Road","town":"Nairobi","county":"Nairobi"},"paymentMethod":"mpesa","mpesaPhone":"0712345678"}`)
	if status != 200 || pushes.Load() != 1 || res["data"].(map[string]any)["order"].(map[string]any)["reference"] != first {
		t.Fatalf("retry should return the original order without a second prompt: %d %v", status, res)
	}
	status, _ = request("POST", "/api/v1/payments/stk/wrong-token", "", "", `{}`)
	if status != 404 {
		t.Fatalf("wrong callback token: %d", status)
	}
	items := `[{"Name":"Amount","Value":500},{"Name":"PhoneNumber","Value":254712345678},{"Name":"MpesaReceiptNumber","Value":"REC001"}]`
	status, res = callback("ws_1", 0, items)
	if status != 200 {
		t.Fatalf("paid callback: %d %v", status, res)
	}
	status, _ = callback("ws_1", 0, items)
	if status != 200 {
		t.Fatalf("duplicate callback: %d", status)
	}
	status, res = request("GET", "/api/v1/orders/"+first, token, "", "")
	if status != 200 || res["data"].(map[string]any)["payment"].(map[string]any)["status"] != "paid" || res["data"].(map[string]any)["status"] != "processing" {
		t.Fatalf("paid order: %d %v", status, res)
	}
	addToCart()
	second := checkout("mpesa-order-2")
	status, res = request("POST", "/api/v1/orders/"+second+"/payment/verify", token, "", "")
	if status != 200 || res["data"].(map[string]any)["payment"].(map[string]any)["status"] != "paid" {
		t.Fatalf("query verification: %d %v", status, res)
	}
	addToCart()
	third := checkout("mpesa-order-3")
	status, res = callback("ws_3", 1032, `[]`)
	if status != 200 {
		t.Fatalf("failed callback: %d %v", status, res)
	}
	status, res = request("GET", "/api/v1/orders/"+third, token, "", "")
	if status != 200 || res["data"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("failed payment order: %d %v", status, res)
	}
	var product catalog.Product
	if err := store.Collection("products").FindOne(context.Background(), bson.M{"_id": pid}).Decode(&product); err != nil || product.Variants[0].Stock != 1 {
		t.Fatalf("stock after failed payment: %v %v", product.Variants, err)
	}
	addToCart()
	fourth := checkout("mpesa-order-4")
	status, res = callback("ws_4", 0, `[{"Name":"Amount","Value":400},{"Name":"PhoneNumber","Value":254712345678},{"Name":"MpesaReceiptNumber","Value":"REC004"}]`)
	if status != 200 {
		t.Fatalf("mismatched callback: %d %v", status, res)
	}
	status, res = request("GET", "/api/v1/orders/"+fourth, token, "", "")
	if status != 200 || res["data"].(map[string]any)["payment"].(map[string]any)["status"] != "needs_review" {
		t.Fatalf("mismatched payment must wait for review: %d %v", status, res)
	}
	_, err = store.Collection("users").UpdateOne(context.Background(), bson.M{"email": "mpesa@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}}})
	if err != nil {
		t.Fatal(err)
	}
	status, res = request("POST", "/api/v1/auth/admin/login", "", "", `{"email":"mpesa@example.com","password":"Password123"}`)
	if status != 200 {
		t.Fatalf("admin login: %d %v", status, res)
	}
	adminToken := res["data"].(map[string]any)["tokens"].(map[string]any)["accessToken"].(string)
	var reviewOrder orders.Order
	if err := store.Collection("orders").FindOne(context.Background(), bson.M{"reference": fourth}).Decode(&reviewOrder); err != nil {
		t.Fatal(err)
	}
	status, res = request("POST", "/api/v1/admin/orders/"+reviewOrder.ID.Hex()+"/payment/resolve", adminToken, "", `{"decision":"failed","note":"Amount did not match"}`)
	if status != 200 || res["data"].(map[string]any)["payment"].(map[string]any)["status"] != "failed" {
		t.Fatalf("payment review: %d %v", status, res)
	}
	if err := store.Collection("products").FindOne(context.Background(), bson.M{"_id": pid}).Decode(&product); err != nil || product.Variants[0].Stock != 1 {
		t.Fatalf("stock after review: %v %v", product.Variants, err)
	}
}
