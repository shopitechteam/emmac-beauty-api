package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestOrderFulfilment follows orders through what staff do after checkout:
// bulk status changes, dispatch details, corrected addresses, failed
// deliveries, returns with and without restocking, refunds, and notes. Stock,
// refund due and what the customer sees must agree at every step.
func TestOrderFulfilment(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_fulfilment_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{}}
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
	if _, err := a.store.Collection("users").UpdateOne(ctx, bson.M{"email": "admin@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}, "firstName": "Wanjiku", "lastName": "M"}}); err != nil {
		t.Fatal(err)
	}
	status, res := request("POST", "/api/v1/auth/admin/login", "", "", `{"email":"admin@example.com","password":"Password123"}`)
	if status != 200 {
		t.Fatalf("admin login: %d %v", status, res)
	}
	admin := data(res)["tokens"].(map[string]any)["accessToken"].(string)
	buyer := register("buyer@example.com")
	category := bson.NewObjectID()
	if _, err := a.store.Collection("categories").InsertOne(ctx, bson.M{"_id": category, "name": "Skin", "slug": "skin"}); err != nil {
		t.Fatal(err)
	}
	status, res = request("POST", "/api/v1/admin/products", admin, "", `{"name":"Pawpaw Soap","description":"Soap","brand":"Emmac","categoryId":"`+category.Hex()+`","status":"active","variants":[{"sku":"PAW-1","price":400,"stock":20}]}`)
	if status != 201 {
		t.Fatalf("create product: %d %v", status, res)
	}
	pid := data(res)["id"].(string)
	vid := data(res)["variants"].([]any)[0].(map[string]any)["id"].(string)
	available := func(label string, want int) {
		t.Helper()
		_, res := request("GET", "/api/v1/admin/products/"+pid, admin, "", "")
		if got := data(res)["variants"].([]any)[0].(map[string]any)["stock"].(float64); int(got) != want {
			t.Fatalf("%s: available %v, want %d", label, got, want)
		}
	}
	type placed struct{ id, ref string }
	order := func(key string, qty int) placed {
		t.Helper()
		if status, res := request("POST", "/api/v1/cart/items", buyer, "", fmt.Sprintf(`{"productId":"%s","variantId":"%s","quantity":%d}`, pid, vid, qty)); status != 201 {
			t.Fatalf("add to cart: %d %v", status, res)
		}
		status, res := request("POST", "/api/v1/orders", buyer, key, `{"deliveryOptionId":"pickup","address":{"firstName":"Achieng","lastName":"O","phone":"0712345678","addressLine":"Mairo Inya","town":"Nyahururu","county":"Laikipia"},"paymentMethod":"cod"}`)
		if status != 201 {
			t.Fatalf("checkout: %d %v", status, res)
		}
		o := data(res)["order"].(map[string]any)
		return placed{o["id"].(string), o["reference"].(string)}
	}
	adminOrder := func(p placed) map[string]any {
		t.Helper()
		status, res := request("GET", "/api/v1/admin/orders/"+p.id, admin, "", "")
		if status != 200 {
			t.Fatalf("read order: %d %v", status, res)
		}
		return data(res)
	}
	act := func(label string, want int, method string, p placed, path, body string) map[string]any {
		t.Helper()
		status, res := request(method, "/api/v1/admin/orders/"+p.id+path, admin, "", body)
		if status != want {
			t.Fatalf("%s: %d %v, want %d", label, status, res, want)
		}
		if status == 200 {
			return data(res)
		}
		return res
	}

	// Bulk: each order is changed or refused on its own.
	first, second := order("fulfil-order-1", 1), order("fulfil-order-2", 1)
	status, res = request("POST", "/api/v1/admin/orders/bulk/status", admin, "", `{"ids":["`+first.id+`","`+second.id+`","nope"],"status":"processing"}`)
	if status != 200 || data(res)["succeeded"].(float64) != 2 || data(res)["failed"].(float64) != 1 {
		t.Fatalf("bulk processing: %d %v", status, res)
	}
	status, res = request("POST", "/api/v1/admin/orders/bulk/status", admin, "", `{"ids":["`+first.id+`"],"status":"delivered"}`)
	if status != 200 || data(res)["failed"].(float64) != 1 || !strings.Contains(fmt.Sprint(res), "cannot go from processing to delivered") {
		t.Fatalf("bulk must refuse a skipped step: %d %v", status, res)
	}
	history := adminOrder(first)["timeline"].([]any)
	if last := history[len(history)-1].(map[string]any); last["byName"] != "Wanjiku M" {
		t.Fatalf("staff changes name who made them: %v", last)
	}

	// Cancelling needs a reason from staff; a paid order owes its money back,
	// and the customer cannot cancel it themselves.
	act("cancel without reason", 422, "PATCH", second, "/status", `{"status":"cancelled"}`)
	// The customer's PDF: a confirmation until the money is in, then a receipt.
	document := func(token string) (int, string, string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/orders/"+second.ref+"/receipt", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code, w.Header().Get("Content-Disposition"), w.Body.String()
	}
	if status, name, body := document(buyer); status != 200 || !strings.Contains(name, "Emmac-confirmation-"+second.ref+".pdf") || !strings.HasPrefix(body, "%PDF-") {
		t.Fatalf("confirmation: %d %q", status, name)
	}
	if status, _, _ := document(admin); status != 404 {
		t.Fatalf("someone else's receipt: %d", status)
	}
	act("record payment", 200, "POST", second, "/mark-paid", `{"receipt":"CASH-1"}`)
	if status, name, _ := document(buyer); status != 200 || !strings.Contains(name, "Emmac-receipt-"+second.ref+".pdf") {
		t.Fatalf("receipt: %d %q", status, name)
	}
	if status, res := request("POST", "/api/v1/orders/"+second.ref+"/cancel", buyer, "", `{}`); status != 409 {
		t.Fatalf("customer cancelling a paid order: %d %v", status, res)
	}
	cancelled := act("cancel paid", 200, "PATCH", second, "/status", `{"status":"cancelled","note":"Out of stock at the counter"}`)
	if cancelled["refundDue"].(float64) != 400 {
		t.Fatalf("a cancelled paid order owes its total: %v", cancelled["refundDue"])
	}
	available("after cancel", 19)

	// A delivery order: dispatch details, corrections, a failed attempt.
	delivery := order("fulfil-order-3", 3)
	available("third order", 16)
	if _, err := a.store.Collection("orders").UpdateOne(ctx, bson.M{"reference": delivery.ref}, bson.M{"$set": bson.M{"delivery.optionId": "nationwide", "delivery.label": "Nationwide Courier", "delivery.isPickup": false, "delivery.fee": 350, "totals.deliveryFee": 350, "totals.total": 1550}}); err != nil {
		t.Fatal(err)
	}
	act("record payment", 200, "POST", delivery, "/mark-paid", `{}`)
	act("bad phone", 422, "PATCH", delivery, "/delivery", `{"address":{"phone":"12"}}`)
	act("nothing changed", 422, "PATCH", delivery, "/delivery", `{"address":{"town":"Nyahururu"}}`)
	edited := act("correct address", 200, "PATCH", delivery, "/delivery", `{"address":{"phone":"0722000111","town":"Nyeri","county":"Nyeri"}}`)
	if addr := edited["delivery"].(map[string]any)["address"].(map[string]any); addr["phone"] != "+254722000111" || addr["town"] != "Nyeri" {
		t.Fatalf("address not corrected: %v", addr)
	}
	act("no shipment before dispatch", 409, "PATCH", delivery, "/delivery", `{"shipment":{"riderName":"Kim"}}`)
	act("prepare", 200, "PATCH", delivery, "/status", `{"status":"processing"}`)
	act("bad rider phone", 422, "PATCH", delivery, "/status", `{"status":"shipped","shipment":{"riderPhone":"abc"}}`)
	sent := act("dispatch", 200, "PATCH", delivery, "/status", `{"status":"shipped","shipment":{"carrier":"Our rider","riderName":"Kim","riderPhone":"0711222333","trackingNumber":"R-1"}}`)
	if s := sent["delivery"].(map[string]any)["shipment"].(map[string]any); s["riderPhone"] != "+254711222333" || s["dispatchedAt"] == nil {
		t.Fatalf("dispatch details: %v", s)
	}
	available("dispatched", 16)
	act("town is fixed once out", 409, "PATCH", delivery, "/delivery", `{"address":{"town":"Nakuru"}}`)
	act("phone can still change", 200, "PATCH", delivery, "/delivery", `{"address":{"phone":"0733000111"},"shipment":{"carrier":"Our rider","riderName":"Otieno","riderPhone":"0711222333","trackingNumber":"R-1"}}`)
	act("other needs a note", 422, "POST", delivery, "/delivery-attempts", `{"reason":"other"}`)
	act("failed attempt", 200, "POST", delivery, "/delivery-attempts", `{"reason":"unreachable","note":"Called twice"}`)
	status, res = request("GET", "/api/v1/orders/"+delivery.ref, buyer, "", "")
	public := data(res)
	if attempts := public["delivery"].(map[string]any)["attempts"].([]any); status != 200 || len(attempts) != 1 || !strings.Contains(attempts[0].(map[string]any)["message"].(string), "could not reach you") {
		t.Fatalf("customer sees the failed attempt: %v", public["delivery"])
	}
	if _, staffOnly := public["activity"]; staffOnly {
		t.Fatal("staff activity must not reach the customer")
	}

	// Returns: one unit refused and restocked, then the rest back unsold.
	item := sent["items"].([]any)[0].(map[string]any)["id"].(string)
	act("too many", 422, "POST", delivery, "/returns", `{"lines":[{"itemId":"`+item+`","quantity":4}],"reason":"Refused"}`)
	part := act("partial return", 200, "POST", delivery, "/returns", `{"lines":[{"itemId":"`+item+`","quantity":1}],"reason":"One was the wrong shade","restock":true}`)
	if part["status"] != "shipped" || part["refundDue"].(float64) != 400 || part["returns"].([]any)[0].(map[string]any)["restocked"] != true {
		t.Fatalf("partial return: status %v, refund due %v, returns %v", part["status"], part["refundDue"], part["returns"])
	}
	available("one restocked", 17)
	rest := act("full return", 200, "POST", delivery, "/returns", `{"reason":"Customer could not be reached","restock":false}`)
	// Never delivered, so the delivery fee goes back too: 3 × 400 + 350.
	if rest["status"] != "returned" || rest["refundDue"].(float64) != 1550 {
		t.Fatalf("full return: status %v, refund due %v", rest["status"], rest["refundDue"])
	}
	available("not restocked", 17)
	act("nothing left", 409, "POST", delivery, "/returns", `{"reason":"Again"}`)
	if _, err := a.store.Collection("orders").UpdateOne(ctx, bson.M{"reference": delivery.ref}, bson.M{"$set": bson.M{"returns.0.restocked": false}}); err != nil {
		t.Fatal(err)
	}
	if err := a.orders.ReconcilePendingRestocks(ctx); err != nil {
		t.Fatal(err)
	}
	available("restock replayed", 17)

	status, res = request("GET", "/api/v1/admin/orders/summary", admin, "", "")
	if needs := data(res)["needsAction"].(map[string]any); status != 200 || needs["refundsDue"].(float64) != 2 || needs["refundDueAmount"].(float64) != 1950 {
		t.Fatalf("summary refunds: %d %v", status, data(res)["needsAction"])
	}
	// The chart's days add up to the headline figures: 60 days, oldest first,
	// today last, and the last 30 equal the month's totals.
	{
		summary := data(res)
		daily := summary["daily"].([]any)
		last := daily[len(daily)-1].(map[string]any)
		monthRevenue, monthOrders := 0.0, 0.0
		for _, d := range daily[len(daily)-30:] {
			monthRevenue += d.(map[string]any)["revenue"].(float64)
			monthOrders += d.(map[string]any)["orders"].(float64)
		}
		revenue, orders := summary["revenue"].(map[string]any), summary["orders"].(map[string]any)
		if len(daily) != 60 || last["date"] != time.Now().In(time.FixedZone("EAT", 3*3600)).Format("2006-01-02") ||
			last["revenue"] != revenue["today"] || last["orders"] != orders["today"] ||
			monthRevenue != revenue["month"] || monthOrders != orders["month"] || monthOrders == 0 {
			t.Fatalf("daily series: %d days, last %v, month %v/%v vs %v/%v", len(daily), last, monthRevenue, monthOrders, revenue, orders)
		}
	}
	status, res = request("GET", "/api/v1/admin/orders?refundDue=true", admin, "", "")
	if status != 200 || len(data(res)["items"].([]any)) != 2 {
		t.Fatalf("refund due filter: %d %v", status, res)
	}

	// Refunds: up to what is due, M-Pesa ones with their code, once each.
	act("over refund", 422, "POST", delivery, "/refunds", `{"amount":2000,"method":"cash"}`)
	act("M-Pesa needs its code", 422, "POST", delivery, "/refunds", `{"amount":1000,"method":"mpesa"}`)
	refunded := act("M-Pesa refund", 200, "POST", delivery, "/refunds", `{"amount":1000,"method":"mpesa","reference":"sfx12abc34"}`)
	if refunded["refundDue"].(float64) != 550 || refunded["payment"].(map[string]any)["refundedTotal"].(float64) != 1000 {
		t.Fatalf("after M-Pesa refund: %v %v", refunded["refundDue"], refunded["payment"])
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, _ := request("POST", "/api/v1/admin/orders/"+delivery.id+"/refunds", admin, "", `{"amount":550,"method":"cash"}`)
			mu.Lock()
			codes[status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[200] != 1 {
		t.Fatalf("five clicks on the last refund must record one: %v", codes)
	}
	status, res = request("GET", "/api/v1/orders/"+delivery.ref, buyer, "", "")
	public = data(res)
	pay := public["payment"].(map[string]any)
	if public["refundDue"].(float64) != 0 || pay["refundedTotal"].(float64) != 1550 || len(pay["refunds"].([]any)) != 2 || !strings.Contains(fmt.Sprint(pay["events"]), "Transaction SFX12ABC34") {
		t.Fatalf("customer sees the refunds: due %v, payment %v", public["refundDue"], pay)
	}

	// Notes are staff-only and name their author.
	noted := act("note", 200, "POST", delivery, "/notes", `{"body":"Customer asked us to call before 5pm"}`)
	kinds := []string{}
	for _, e := range noted["activity"].([]any) {
		entry := e.(map[string]any)
		kinds = append(kinds, entry["kind"].(string))
		if entry["byName"] != "Wanjiku M" {
			t.Fatalf("activity names its author: %v", entry)
		}
	}
	if got := strings.Join(kinds, ","); got != "edit,edit,attempt,return,return,refund,refund,note" {
		t.Fatalf("activity: %s", got)
	}

	// Bulk to delivered settles pay-at-shop orders as paid.
	status, res = request("POST", "/api/v1/admin/orders/bulk/status", admin, "", `{"ids":["`+first.id+`"],"status":"shipped"}`)
	if status != 200 || data(res)["succeeded"].(float64) != 1 {
		t.Fatalf("bulk shipped: %d %v", status, res)
	}
	request("POST", "/api/v1/admin/orders/bulk/status", admin, "", `{"ids":["`+first.id+`"],"status":"delivered"}`)
	if done := adminOrder(first); done["status"] != "delivered" || done["payment"].(map[string]any)["status"] != "paid" {
		t.Fatalf("collected: %v %v", done["status"], done["payment"])
	}
}
