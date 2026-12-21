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
	"sync"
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
	// Query answers per checkout ID; a prompt not listed here reports paid.
	var queryAnswers, queryCounts sync.Map
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/v1/generate":
			_, _ = w.Write([]byte(`{"access_token":"mock-token","expires_in":"3599"}`))
		case "/mpesa/stkpush/v1/processrequest":
			id := pushes.Add(1)
			_, _ = w.Write([]byte(fmt.Sprintf(`{"ResponseCode":"0","CheckoutRequestID":"ws_%d","MerchantRequestID":"mr_%d"}`, id, id)))
		case "/mpesa/stkpushquery/v1/query":
			var in struct{ CheckoutRequestID string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			count, _ := queryCounts.LoadOrStore(in.CheckoutRequestID, new(atomic.Int64))
			count.(*atomic.Int64).Add(1)
			if answer, ok := queryAnswers.Load(in.CheckoutRequestID); ok {
				_, _ = w.Write([]byte(answer.(string)))
				return
			}
			_, _ = w.Write([]byte(`{"ResultCode":"0","ResultDesc":"Processed"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	callbackToken := strings.Repeat("x", 40)
	mpesa := config.MpesaConfig{BaseURL: provider.URL, ConsumerKey: "key", ConsumerSecret: "secret", Shortcode: "174379", Passkey: "passkey", PartyB: "174379", TransactionType: "CustomerPayBillOnline", CallbackURL: "https://example.test/api/v1/payments/stk/" + callbackToken, CallbackToken: callbackToken}
	// No Redis: rate limits would otherwise share counters with other runs.
	cfg := config.Config{Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_mpesa_test_" + time.Now().Format("150405000000"), JWTSecret: strings.Repeat("s", 32), AccessTTL: time.Hour, RefreshTTL: time.Hour, BcryptCost: 4, Mpesa: mpesa}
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
	if types := eventTypes(res["data"].(map[string]any)); types != "prompt_sent,paid" {
		t.Fatalf("a repeated callback must not record the payment twice: %s", types)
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
	_, _ = callback("ws_3", 1032, `[]`)
	status, res = request("GET", "/api/v1/orders/"+third, token, "", "")
	if status != 200 || res["data"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("failed payment order: %d %v", status, res)
	}
	thirdOrder := res["data"].(map[string]any)
	if thirdOrder["payment"].(map[string]any)["failureReason"] != "You cancelled the M-Pesa prompt." || thirdOrder["cancellationReason"] != "Payment not completed: You cancelled the M-Pesa prompt." {
		t.Fatalf("buyer must see why the payment failed: %v", thirdOrder)
	}
	if types := eventTypes(thirdOrder); types != "prompt_sent,failed" {
		t.Fatalf("a repeated failure must not be recorded twice: %s", types)
	}
	var product catalog.Product
	if err := store.Collection("products").FindOne(context.Background(), bson.M{"_id": pid}).Decode(&product); err != nil || product.Variants[0].Stock != 1 {
		t.Fatalf("stock after failed payment: %v %v", product.Variants, err)
	}
	// Money that arrives after the order was cancelled is never dropped.
	_, _ = callback("ws_3", 0, `[{"Name":"Amount","Value":500},{"Name":"PhoneNumber","Value":254712345678},{"Name":"MpesaReceiptNumber","Value":"REC003"}]`)
	status, res = request("GET", "/api/v1/orders/"+third, token, "", "")
	if payment := res["data"].(map[string]any)["payment"].(map[string]any); status != 200 || payment["status"] != "needs_review" || payment["reviewKind"] != "late" || res["data"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("late payment must wait for review: %d %v", status, res)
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
	status, res = request("POST", "/api/v1/orders/"+fourth+"/payment/verify", token, "", "")
	if status != 200 || res["data"].(map[string]any)["payment"].(map[string]any)["status"] != "needs_review" {
		t.Fatalf("a status query must not clear a mismatch: %d %v", status, res)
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

	reconcile := func() {
		t.Helper()
		if _, err := a.ReconcilePayments(context.Background()); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
	}
	orderDoc := func(reference string) orders.Order {
		t.Helper()
		var o orders.Order
		if err := store.Collection("orders").FindOne(context.Background(), bson.M{"reference": reference}).Decode(&o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	age := func(reference string, set bson.M) {
		t.Helper()
		if _, err := store.Collection("orders").UpdateOne(context.Background(), bson.M{"reference": reference}, bson.M{"$set": set}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Collection("products").UpdateOne(context.Background(), bson.M{"_id": pid}, bson.M{"$set": bson.M{"variants.0.stock": 10}}); err != nil {
		t.Fatal(err)
	}
	stillProcessing := `{"ResponseCode":"0","errorCode":"500.001.1001","errorMessage":"The transaction is being processed"}`

	// A prompt M-Pesa never settles goes to review, then settles when M-Pesa answers.
	addToCart()
	fifth := checkout("mpesa-order-5")
	queryAnswers.Store("ws_5", stillProcessing)
	age(fifth, bson.M{"createdAt": time.Now().Add(-11 * time.Minute)})
	reconcile()
	if o := orderDoc(fifth); o.Payment.Status != "needs_review" || o.Payment.ReviewKind != "unconfirmed" || o.Status != "pending" {
		t.Fatalf("unsettled prompt must go to review: %+v", o.Payment)
	}
	queryAnswers.Store("ws_5", `{"ResponseCode":"0","ResultCode":"1032","ResultDesc":"Request cancelled by user"}`)
	age(fifth, bson.M{"payment.lastQueriedAt": time.Now().Add(-11 * time.Minute)})
	reconcile()
	if o := orderDoc(fifth); o.Payment.Status != "failed" || o.Status != "cancelled" || o.StockCommitted || o.CancellationReason != "Payment not completed: You cancelled the M-Pesa prompt." {
		t.Fatalf("a later answer must settle the review: %+v %s", o.Payment, o.CancellationReason)
	}

	// A push whose response was lost cannot be queried; it goes to review.
	addToCart()
	sixth := checkout("mpesa-order-6")
	age(sixth, bson.M{"payment.providerRef": "", "createdAt": time.Now().Add(-6 * time.Minute)})
	reconcile()
	if o := orderDoc(sixth); o.Payment.Status != "needs_review" || o.Payment.ReviewKind != "push_unknown" {
		t.Fatalf("lost push must go to review: %+v", o.Payment)
	}

	// Two reconcilers at once query each prompt only once.
	addToCart()
	seventh := checkout("mpesa-order-7")
	queryAnswers.Store("ws_7", stillProcessing)
	age(seventh, bson.M{"createdAt": time.Now().Add(-2 * time.Minute)})
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = a.ReconcilePayments(context.Background()) }()
	}
	wg.Wait()
	if count, _ := queryCounts.Load("ws_7"); count == nil || count.(*atomic.Int64).Load() != 1 {
		t.Fatalf("each prompt must be queried once per round, got %v", count)
	}
	if o := orderDoc(seventh); o.Payment.Status != "pending" {
		t.Fatalf("a young unsettled prompt stays pending: %+v", o.Payment)
	}
}

func eventTypes(order map[string]any) string {
	types := []string{}
	for _, e := range order["payment"].(map[string]any)["events"].([]any) {
		types = append(types, e.(map[string]any)["type"].(string))
	}
	return strings.Join(types, ",")
}
