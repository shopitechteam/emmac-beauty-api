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
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// The till: cash, M-Pesa prompts and M-Pesa codes paid to the shop, with the
// stock, the receipt and the record book that follow.
func TestShopTill(t *testing.T) {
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
	callbackToken := strings.Repeat("y", 40)
	mpesa := config.MpesaConfig{BaseURL: provider.URL, ConsumerKey: "key", ConsumerSecret: "secret", Shortcode: "174379", Passkey: "passkey", PartyB: "174379", TransactionType: "CustomerPayBillOnline", CallbackURL: "https://example.test/api/v1/payments/stk/" + callbackToken, CallbackToken: callbackToken}
	cfg := config.Config{Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_till_test_" + time.Now().Format("150405000000"), JWTSecret: strings.Repeat("s", 32), AccessTTL: time.Hour, RefreshTTL: time.Hour, BcryptCost: 4, Mpesa: mpesa}
	ctx := context.Background()
	a, err := api.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	store, err := repository.Open(ctx, cfg.MongoURI, cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	defer store.Drop(ctx)
	r := a.Router()
	request := func(method, path, bearer, key, body string) (int, map[string]any, string) {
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
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}
	data := func(res map[string]any) map[string]any { return res["data"].(map[string]any) }

	// Staff and a shopper.
	for _, email := range []string{"till@example.com", "shopper@example.com"} {
		if status, res, _ := request("POST", "/api/v1/auth/register", "", "", `{"email":"`+email+`","password":"Password123"}`); status != 201 {
			t.Fatalf("register %s: %d %v", email, status, res)
		}
	}
	if _, err := store.Collection("users").UpdateOne(ctx, bson.M{"email": "till@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}, "firstName": "Emma", "lastName": "W"}}); err != nil {
		t.Fatal(err)
	}
	_, res, _ := request("POST", "/api/v1/auth/admin/login", "", "", `{"email":"till@example.com","password":"Password123"}`)
	admin := data(res)["tokens"].(map[string]any)["accessToken"].(string)
	_, res, _ = request("POST", "/api/v1/auth/login", "", "", `{"email":"shopper@example.com","password":"Password123"}`)
	shopper := data(res)["tokens"].(map[string]any)["accessToken"].(string)

	// A product with a buying price and a barcode, which stay off the shop.
	category := bson.NewObjectID()
	if _, err := store.Collection("categories").InsertOne(ctx, bson.M{"_id": category, "name": "Skin", "slug": "skin"}); err != nil {
		t.Fatal(err)
	}
	product := func(cost string) (int, map[string]any) {
		status, res, _ := request("POST", "/api/v1/admin/products", admin, "", `{"name":"Shea Butter","description":"Rich","brand":"Emmac","categoryId":"`+category.Hex()+`","status":"active","variants":[{"sku":"SHEA-200","price":500,"stock":10,"costPrice":`+cost+`,"barcode":"  6001234500017 ","attributes":[{"name":"Size","value":"200","unit":"ml"}]}]}`)
		return status, res
	}
	for _, cost := range []string{"-1", "12.5", `"300"`} {
		if status, res := product(cost); status != 422 {
			t.Fatalf("costPrice %s should be refused: %d %v", cost, status, res)
		}
	}
	status, res := product("300")
	if status != 201 {
		t.Fatalf("create product: %d %v", status, res)
	}
	pid := data(res)["id"].(string)
	variant := data(res)["variants"].([]any)[0].(map[string]any)
	vid := variant["id"].(string)
	if variant["costPrice"] != float64(300) || variant["barcode"] != "6001234500017" {
		t.Fatalf("admin should see the buying price and trimmed barcode: %v", variant)
	}
	if _, _, body := request("GET", "/api/v1/products/shea-butter", "", "", ""); strings.Contains(body, "costPrice") || strings.Contains(body, "6001234500017") || !strings.Contains(body, "SHEA-200") {
		t.Fatalf("the shop must not show the buying price or barcode: %s", body)
	}
	_, res, _ = request("GET", "/api/v1/admin/inventory?q=6001234500017", admin, "", "")
	if rows := data(res)["items"].([]any); len(rows) != 1 || rows[0].(map[string]any)["costPrice"] != float64(300) {
		t.Fatalf("inventory search by barcode: %v", res)
	}
	stock := func() (int, int) {
		var p struct {
			Variants []struct{ Stock, Reserved int } `bson:"variants"`
		}
		if err := store.Collection("products").FindOne(ctx, bson.M{}).Decode(&p); err != nil {
			t.Fatal(err)
		}
		return p.Variants[0].Stock, p.Variants[0].Reserved
	}
	line := func(qty, price int) string {
		return fmt.Sprintf(`{"productId":"%s","variantId":"%s","quantity":%d,"unitPrice":%d}`, pid, vid, qty, price)
	}
	sell := func(key, lines, payment string) (int, map[string]any) {
		status, res, _ := request("POST", "/api/v1/admin/pos/sales", admin, key, `{"lines":[`+lines+`],"customer":{"name":"Akinyi","phone":"0722000111"},"payment":`+payment+`}`)
		return status, res
	}

	// Only staff ring up sales, and every sale has a key.
	if status, _, _ := request("POST", "/api/v1/admin/pos/sales", shopper, "till-shopper-1", `{}`); status != 403 {
		t.Fatalf("a shopper must not use the till: %d", status)
	}
	if status, _ := sell("", line(1, 500), `{"method":"cash"}`); status != 422 {
		t.Fatalf("a sale needs an Idempotency-Key: %d", status)
	}

	// Cash, two at an agreed 450 against an RRP of 500.
	status, res = sell("till-cash-0001", line(2, 450), `{"method":"cash","tendered":1000}`)
	if status != 201 {
		t.Fatalf("cash sale: %d %v", status, res)
	}
	cash := data(res)
	pay := cash["payment"].(map[string]any)
	item := cash["items"].([]any)[0].(map[string]any)
	totals := cash["totals"].(map[string]any)
	if cash["status"] != "delivered" || pay["status"] != "paid" || pay["method"] != "cash" || pay["change"] != float64(100) || cash["channel"] != "shop" || cash["soldBy"] != "Emma W" {
		t.Fatalf("cash sale should be paid and handed over: %v", cash)
	}
	if item["unitPrice"] != float64(450) || item["listPrice"] != float64(500) || item["unitCost"] != float64(300) || totals["total"] != float64(900) || totals["discountTotal"] != float64(100) {
		t.Fatalf("cash sale prices: %v %v", item, totals)
	}
	if s, held := stock(); s != 8 || held != 0 {
		t.Fatalf("cash sale should take 2 off the shelf: stock %d reserved %d", s, held)
	}
	if status, res = sell("till-cash-0001", line(2, 450), `{"method":"cash","tendered":1000}`); status != 200 || data(res)["reference"] != cash["reference"] {
		t.Fatalf("a repeated sale must return the first: %d %v", status, res)
	}
	if s, _ := stock(); s != 8 {
		t.Fatalf("a repeated sale must not take stock twice: %d", s)
	}

	// Below the buying price is allowed; the till warns before.
	if status, res = sell("till-cash-0002", line(1, 200), `{"method":"cash"}`); status != 201 {
		t.Fatalf("below-cost sale: %d %v", status, res)
	}
	if status, _ = sell("till-cash-0003", line(1, 500), `{"method":"cash","tendered":300}`); status != 422 {
		t.Fatalf("too little cash should be refused: %d", status)
	}
	if status, _ = sell("till-cash-0004", line(8, 500), `{"method":"cash"}`); status != 409 {
		t.Fatalf("more than the stock should be refused: %d", status)
	}
	if status, _ = sell("till-cash-0005", line(1, 0), `{"method":"cash"}`); status != 422 {
		t.Fatalf("a zero price should be refused: %d", status)
	}

	// An M-Pesa prompt holds the stock until M-Pesa answers.
	prompt := func(key string) map[string]any {
		t.Helper()
		status, res := sell(key, line(1, 500), `{"method":"mpesa","phone":"0712345678"}`)
		if status != 201 {
			t.Fatalf("prompt sale: %d %v", status, res)
		}
		sale := data(res)
		if sale["status"] != "pending" || sale["payment"].(map[string]any)["status"] != "pending" {
			t.Fatalf("a prompted sale waits for M-Pesa: %v", sale)
		}
		return sale
	}
	paid := prompt("till-mpesa-0001")
	if s, held := stock(); s != 6 || held != 1 {
		t.Fatalf("a prompt should hold one: stock %d reserved %d", s, held)
	}
	callback := func(id string, code int, amount int) {
		body := fmt.Sprintf(`{"Body":{"stkCallback":{"CheckoutRequestID":"%s","ResultCode":%d,"ResultDesc":"Result","CallbackMetadata":{"Item":[{"Name":"Amount","Value":%d},{"Name":"PhoneNumber","Value":254712345678},{"Name":"MpesaReceiptNumber","Value":"TILL%04d"}]}}}}`, id, code, amount, pushes.Load())
		if status, res, _ := request("POST", "/api/v1/payments/stk/"+callbackToken, "", "", body); status != 200 {
			t.Fatalf("callback: %d %v", status, res)
		}
	}
	callback("ws_1", 0, 500)
	_, res, _ = request("GET", "/api/v1/admin/orders/"+paid["id"].(string), admin, "", "")
	if o := data(res); o["status"] != "delivered" || o["payment"].(map[string]any)["status"] != "paid" {
		t.Fatalf("a paid prompt hands the sale over: %v", o)
	}
	if s, held := stock(); s != 6 || held != 0 {
		t.Fatalf("a paid prompt takes the unit off the shelf: stock %d reserved %d", s, held)
	}

	// A prompt the customer cancels puts the stock back.
	prompt("till-mpesa-0002")
	callback("ws_2", 1032, 500)
	if s, held := stock(); s != 6 || held != 0 {
		t.Fatalf("a cancelled prompt returns the stock: stock %d reserved %d", s, held)
	}

	// Staff can ask M-Pesa straight away rather than wait for the callback.
	checked := prompt("till-mpesa-0003")
	status, res, _ = request("POST", "/api/v1/admin/orders/"+checked["id"].(string)+"/payment/check", admin, "", "")
	if status != 200 || data(res)["status"] != "delivered" {
		t.Fatalf("check now: %d %v", status, res)
	}
	if s, held := stock(); s != 5 || held != 0 {
		t.Fatalf("a checked payment takes the unit off the shelf: stock %d reserved %d", s, held)
	}

	// The customer paid the shop's till number and reads out the code.
	if status, res = sell("till-code-0001", line(1, 500), `{"method":"mpesa","receipt":"slk4h7q2xz"}`); status != 201 || data(res)["status"] != "delivered" || data(res)["payment"].(map[string]any)["receipt"] != "SLK4H7Q2XZ" {
		t.Fatalf("till code sale: %d %v", status, res)
	}
	codeSale := data(res)
	if status, _ = sell("till-code-0002", line(1, 500), `{"method":"mpesa","receipt":"SLK4H7Q2XZ"}`); status != 409 {
		t.Fatalf("a code already used must be refused: %d", status)
	}
	if pushes.Load() != 3 {
		t.Fatalf("only the three prompts reach M-Pesa: %d", pushes.Load())
	}

	// The receipt link works signed out and shows nothing staff-only.
	status, res, body := request("GET", "/api/v1/receipts/"+codeSale["receiptToken"].(string), "", "", "")
	if status != 200 || data(res)["reference"] != codeSale["reference"] || data(res)["servedBy"] != "Emma" || strings.Contains(body, "unitCost") || strings.Contains(body, "300") {
		t.Fatalf("receipt: %d %s", status, body)
	}
	if status, _, _ = request("GET", "/api/v1/receipts/not-a-real-receipt-token-x", "", "", ""); status != 404 {
		t.Fatalf("unknown receipt: %d", status)
	}

	// The record book: five sales, the cancelled prompt left out.
	status, res, _ = request("GET", "/api/v1/admin/sales/summary", admin, "", "")
	if status != 200 {
		t.Fatalf("summary: %d %v", status, res)
	}
	total := data(res)["total"].(map[string]any)
	want := map[string]float64{"orders": 5, "units": 6, "sales": 2600, "atRrp": 3000, "discount": 400, "cost": 1800, "profit": 800, "uncosted": 0, "received": 2600}
	for k, v := range want {
		if total[k] != v {
			t.Fatalf("summary %s = %v, want %v: %v", k, total[k], v, total)
		}
	}
	methods := data(res)["byMethod"].(map[string]any)
	if methods["cash"].(map[string]any)["sales"] != float64(1100) || methods["mpesa"].(map[string]any)["orders"] != float64(3) {
		t.Fatalf("summary by method: %v", methods)
	}
	if data(res)["byChannel"].(map[string]any)["online"].(map[string]any)["orders"] != float64(0) {
		t.Fatalf("no online sales yet: %v", data(res)["byChannel"])
	}
	// Profit over time, by product and by department.
	series := data(res)["series"].([]any)
	if data(res)["granularity"] != "day" || len(series) != 1 {
		t.Fatalf("one day of sales: %v %v", data(res)["granularity"], series)
	}
	if day := series[0].(map[string]any); day["profit"] != float64(800) || day["sales"] != float64(2600) || day["orders"] != float64(5) {
		t.Fatalf("today's profit: %v", day)
	}
	products := data(res)["products"].([]any)
	if len(products) != 1 {
		t.Fatalf("one product sold: %v", products)
	}
	if p := products[0].(map[string]any); p["name"] != "Shea Butter" || p["profit"] != float64(800) || p["units"] != float64(6) || p["orders"] != float64(5) {
		t.Fatalf("product profit: %v", p)
	}
	categories := data(res)["categories"].([]any)
	if len(categories) != 1 || categories[0].(map[string]any)["category"].(map[string]any)["name"] != "Skin" || categories[0].(map[string]any)["profit"] != float64(800) {
		t.Fatalf("department profit: %v", categories)
	}
	today := time.Now().In(nairobiZone(t)).Format("2006-01-02")
	_, res, _ = request("GET", "/api/v1/admin/sales/summary?from="+today[:4]+"-01-01&to="+today, admin, "", "")
	// Early in January the year so far is short enough to go by day.
	if month := data(res)["series"].([]any); time.Now().In(nairobiZone(t)).YearDay() > 63 && (data(res)["granularity"] != "month" || len(month) > 12) {
		t.Fatalf("a long range goes by month: %v %d", data(res)["granularity"], len(month))
	}
	if data(res)["total"].(map[string]any)["profit"] != float64(800) {
		t.Fatalf("year to date profit: %v", data(res)["total"])
	}
	// The dashboard reads the same profit.
	_, res, _ = request("GET", "/api/v1/admin/orders/summary", admin, "", "")
	if p := data(res)["profit"].(map[string]any)["today"].(map[string]any); p["profit"] != float64(800) || p["costedSale"] != float64(2600) {
		t.Fatalf("dashboard profit today: %v", p)
	}
	daily := data(res)["daily"].([]any)
	if last := daily[len(daily)-1].(map[string]any); last["profit"] != float64(800) {
		t.Fatalf("dashboard profit per day: %v", last)
	}
	_, res, _ = request("GET", "/api/v1/admin/orders?channel=shop&limit=50", admin, "", "")
	if n := len(data(res)["items"].([]any)); n != 6 {
		t.Fatalf("shop orders listed: %d", n)
	}
	_, res, _ = request("GET", "/api/v1/admin/orders?q=SLK4H7Q2XZ", admin, "", "")
	if n := len(data(res)["items"].([]any)); n != 1 {
		t.Fatalf("search by M-Pesa code: %d", n)
	}
}

func nairobiZone(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Africa/Nairobi")
	if err != nil {
		return time.FixedZone("EAT", 3*60*60)
	}
	return loc
}
