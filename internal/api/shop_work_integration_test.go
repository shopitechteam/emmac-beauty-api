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

// TestShopWork covers the jobs the shop repeats: staff roles, quick add,
// receiving a delivery, counting stock, the reorder list, shop barcodes,
// copying a product, expenses, closing the day and the customer book.
func TestShopWork(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_shopwork_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{}}
	a, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	defer a.store.Drop(ctx)
	if err := a.store.EnsureIndexes(ctx); err != nil {
		t.Fatal(err)
	}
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
	must := func(want int, label string) func(int, map[string]any) map[string]any {
		return func(status int, res map[string]any) map[string]any {
			t.Helper()
			if status != want {
				t.Fatalf("%s: want %d, got %d %v", label, want, status, res)
			}
			if d, ok := res["data"].(map[string]any); ok {
				return d
			}
			return res
		}
	}
	login := func(email, password string) (string, map[string]any) {
		t.Helper()
		status, res := request("POST", "/api/v1/auth/admin/login", "", "", `{"email":"`+email+`","password":"`+password+`"}`)
		if status != 200 {
			t.Fatalf("admin login %s: %d %v", email, status, res)
		}
		return data(res)["tokens"].(map[string]any)["accessToken"].(string), data(res)["user"].(map[string]any)
	}
	must(201, "register owner")(request("POST", "/api/v1/auth/register", "", "", `{"email":"owner@example.com","password":"Password123"}`))
	if _, err := a.store.Collection("users").UpdateOne(ctx, bson.M{"email": "owner@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}, "firstName": "Emma"}}); err != nil {
		t.Fatal(err)
	}
	owner, ownerUser := login("owner@example.com", "Password123")
	root, child := bson.NewObjectID(), bson.NewObjectID()
	other := bson.NewObjectID()
	if _, err := a.store.Collection("categories").InsertMany(ctx, []any{bson.M{"_id": root, "name": "Skincare", "slug": "skincare"}, bson.M{"_id": child, "name": "Soaps", "slug": "soaps", "parent": root}, bson.M{"_id": other, "name": "Fragrance", "slug": "fragrance"}}); err != nil {
		t.Fatal(err)
	}

	// --- Staff: an attendant signs in, works the till and the stock, and
	// never sees buying prices, profit, expenses or the product editor.
	must(422, "staff with a weak password")(request("POST", "/api/v1/admin/users/staff", owner, "", `{"firstName":"Wanjiru","email":"wanjiru@example.com","password":"short"}`))
	staffRow := must(201, "add attendant")(request("POST", "/api/v1/admin/users/staff", owner, "", `{"firstName":"Wanjiru","lastName":"K","email":"wanjiru@example.com","phone":"0712345678","password":"Shop12345"}`))
	if fmt.Sprint(staffRow["roles"]) != "[customer attendant]" || staffRow["phone"] != "+254712345678" {
		t.Fatalf("attendant row: %v", staffRow)
	}
	must(409, "same email twice")(request("POST", "/api/v1/admin/users/staff", owner, "", `{"firstName":"W","email":"wanjiru@example.com","password":"Shop12345"}`))
	attendant, _ := login("wanjiru@example.com", "Shop12345")
	staffList := must(200, "list staff")(request("GET", "/api/v1/admin/users?role=staff", owner, "", ""))
	if len(staffList["items"].([]any)) != 2 {
		t.Fatalf("staff list: %v", staffList)
	}
	must(409, "own role")(request("PATCH", "/api/v1/admin/users/"+ownerUser["id"].(string)+"/role", owner, "", `{"role":"attendant"}`))
	must(403, "attendant manages staff")(request("GET", "/api/v1/admin/users", attendant, "", ""))

	// --- Quick add: no description, no SKU, a shop barcode on request.
	quick := must(201, "quick add")(request("POST", "/api/v1/admin/products", owner, "", `{"name":"Shea Body Butter","brand":"Emmac","categoryId":"`+child.Hex()+`","status":"active","variants":[{"price":800,"costPrice":450,"stock":3,"lowStockThreshold":10,"barcode":"auto","attributes":[{"name":"Size","value":"200","unit":"ml"}]}]}`))
	productID := quick["id"].(string)
	variant := quick["variants"].([]any)[0].(map[string]any)
	variantID := variant["id"].(string)
	code := variant["barcode"].(string)
	if !strings.HasPrefix(variant["sku"].(string), "SBB-") || len(code) != 13 || code[0] != '2' {
		t.Fatalf("quick add sku/barcode: %v", variant)
	}
	second := must(201, "second product")(request("POST", "/api/v1/admin/products", owner, "", `{"name":"Oud Mist","description":"A mist","brand":"Emmac","categoryId":"`+other.Hex()+`","status":"active","variants":[{"sku":"OUD-1","price":1500,"stock":2,"lowStockThreshold":5}]}`))
	secondID := second["id"].(string)
	secondVariant := second["variants"].([]any)[0].(map[string]any)["id"].(string)
	must(403, "attendant adds a product")(request("POST", "/api/v1/admin/products", attendant, "", `{"name":"X","brand":"Y","categoryId":"`+child.Hex()+`","variants":[{"price":1}]}`))

	// Products page filters: department, running low, no buying price.
	list := func(query string) []string {
		t.Helper()
		d := must(200, "products "+query)(request("GET", "/api/v1/admin/products?"+query, owner, "", ""))
		names := []string{}
		for _, item := range d["items"].([]any) {
			names = append(names, item.(map[string]any)["name"].(string))
		}
		return names
	}
	if got := list("group=" + root.Hex()); fmt.Sprint(got) != "[Shea Body Butter]" {
		t.Fatalf("department filter: %v", got)
	}
	if got := list("stock=low"); fmt.Sprint(got) != "[Shea Body Butter Oud Mist]" && fmt.Sprint(got) != "[Oud Mist Shea Body Butter]" {
		t.Fatalf("low filter: %v", got)
	}
	if got := list("noCost=true"); fmt.Sprint(got) != "[Oud Mist]" {
		t.Fatalf("no buying price filter: %v", got)
	}
	if got := list("stock=low&noCost=true&ids=" + productID); len(got) != 0 {
		t.Fatalf("explicit IDs must intersect the stock and cost filters: %v", got)
	}
	if got := list("stock=low&noCost=true&ids=" + secondID); fmt.Sprint(got) != "[Oud Mist]" {
		t.Fatalf("combined stock and cost filters: %v", got)
	}

	// --- Receive a delivery: stock up, buying price updated, one ledger entry
	// a line, and a resend applies once.
	deliveryBody := `{"supplier":"Nyahururu Wholesalers","reference":"INV-77","lines":[{"productId":"` + productID + `","variantId":"` + variantID + `","quantity":10,"unitCost":480},{"productId":"` + secondID + `","variantId":"` + secondVariant + `","quantity":4,"unitCost":900}]}`
	must(422, "delivery without a key")(request("POST", "/api/v1/admin/stock/deliveries", attendant, "", deliveryBody))
	got := must(201, "receive delivery")(request("POST", "/api/v1/admin/stock/deliveries", attendant, "delivery-0001", deliveryBody))
	if got["units"].(float64) != 14 || got["totalCost"].(float64) != 0 || got["lines"].([]any)[0].(map[string]any)["unitCost"].(float64) != 0 {
		t.Fatalf("attendant's delivery view shows costs: %v", got)
	}
	again := must(200, "resend delivery")(request("POST", "/api/v1/admin/stock/deliveries", owner, "delivery-0001", deliveryBody))
	if again["id"] != got["id"] || again["totalCost"].(float64) != 10*480+4*900 {
		t.Fatalf("resent delivery: %v", again)
	}
	stockOf := func(pid, vid string) (int, int) {
		t.Helper()
		p := must(200, "product")(request("GET", "/api/v1/admin/products/"+pid, owner, "", ""))
		for _, raw := range p["variants"].([]any) {
			v := raw.(map[string]any)
			if v["id"] == vid {
				return int(v["stock"].(float64)), int(v["costPrice"].(float64))
			}
		}
		t.Fatalf("variant %s missing", vid)
		return 0, 0
	}
	if stock, cost := stockOf(productID, variantID); stock != 13 || cost != 480 {
		t.Fatalf("after delivery: stock %d cost %d", stock, cost)
	}
	deliveries := must(200, "deliveries")(request("GET", "/api/v1/admin/stock/deliveries", owner, "", ""))
	if fmt.Sprint(deliveries["suppliers"]) != "[Nyahururu Wholesalers]" || len(deliveries["items"].([]any)) != 1 {
		t.Fatalf("deliveries: %v", deliveries)
	}
	moves := must(200, "movements")(request("GET", "/api/v1/admin/products/"+productID+"/stock-movements", owner, "", ""))
	if first := moves["items"].([]any)[0].(map[string]any); first["type"] != "receive" || first["reason"] != "Delivery from Nyahururu Wholesalers" {
		t.Fatalf("ledger: %v", first)
	}

	// --- The attendant's views carry no buying prices.
	inv := must(200, "attendant inventory")(request("GET", "/api/v1/admin/inventory", attendant, "", ""))
	if _, leaked := inv["summary"].(map[string]any)["stockCost"]; leaked {
		t.Fatalf("attendant sees stock cost: %v", inv["summary"])
	}
	for _, raw := range inv["items"].([]any) {
		if raw.(map[string]any)["costPrice"].(float64) != 0 {
			t.Fatalf("attendant sees a buying price: %v", raw)
		}
	}

	// --- Sales at the till by the attendant, one with a phone number.
	sale := func(key, who, phone string, qty int) map[string]any {
		t.Helper()
		body := fmt.Sprintf(`{"lines":[{"productId":"%s","variantId":"%s","quantity":%d}],"customer":{"name":"%s","phone":"%s"},"payment":{"method":"cash"}}`, productID, variantID, qty, who, phone)
		return must(201, "sale "+key)(request("POST", "/api/v1/admin/pos/sales", attendant, key, body))
	}
	first := sale("till-sale-0001", "Akinyi", "0722000111", 2)
	if _, leaked := first["items"].([]any)[0].(map[string]any)["unitCost"]; leaked {
		t.Fatalf("attendant sale shows the buying price: %v", first["items"])
	}
	sale("till-sale-0002", "Akinyi", "+254722000111", 1)
	sale("till-sale-0003", "", "", 1)
	must(403, "attendant sales book")(request("GET", "/api/v1/admin/sales/summary", attendant, "", ""))
	must(403, "attendant expenses")(request("GET", "/api/v1/admin/expenses", attendant, "", ""))
	dash := must(200, "attendant dashboard")(request("GET", "/api/v1/admin/orders/summary", attendant, "", ""))
	if dash["profit"] != nil {
		t.Fatalf("attendant dashboard shows profit: %v", dash["profit"])
	}

	// --- Count: one line short, applied; a count under what orders hold is
	// refused and nothing of it applies.
	countBody := func(pidA, vidA string, a int, pidB, vidB string, b int) string {
		return fmt.Sprintf(`{"area":"Front shelf","lines":[{"productId":"%s","variantId":"%s","counted":%d},{"productId":"%s","variantId":"%s","counted":%d}]}`, pidA, vidA, a, pidB, vidB, b)
	}
	count := must(201, "count")(request("POST", "/api/v1/admin/stock/counts", owner, "count-0001", countBody(productID, variantID, 8, secondID, secondVariant, 6)))
	if count["changed"].(float64) != 1 || count["missing"].(float64) != 1 || count["valueLost"].(float64) != 480 {
		t.Fatalf("count result: %v", count)
	}
	if stock, _ := stockOf(productID, variantID); stock != 8 {
		t.Fatalf("after count: %d", stock)
	}
	// An online order holds one Oud Mist; counting 0 of it is refused.
	if _, err := a.store.Collection("products").UpdateOne(ctx, bson.M{"variants._id": mustID(t, secondVariant)}, bson.M{"$inc": bson.M{"variants.$.stock": -1, "variants.$.reserved": 1}}); err != nil {
		t.Fatal(err)
	}
	must(409, "count below reserved")(request("POST", "/api/v1/admin/stock/counts", owner, "count-0002", countBody(productID, variantID, 2, secondID, secondVariant, 0)))
	if stock, _ := stockOf(productID, variantID); stock != 8 {
		t.Fatalf("refused count changed stock: %d", stock)
	}

	// --- Reorder: Shea sold 4 in a few minutes, so it is running out.
	reorder := must(200, "reorder")(request("GET", "/api/v1/admin/stock/reorder", owner, "", ""))
	rows := reorder["items"].([]any)
	if len(rows) == 0 {
		t.Fatalf("reorder empty: %v", reorder)
	}
	top := rows[0].(map[string]any)
	if top["name"] != "Shea Body Butter" || top["supplier"] != "Nyahururu Wholesalers" || top["sold30"].(float64) != 4 || top["suggest"].(float64) < 1 || top["unitCost"].(float64) != 480 {
		t.Fatalf("reorder row: %v", top)
	}
	if reorder["lowNotSelling"].(float64) != 1 {
		t.Fatalf("Oud Mist is low but not selling: %v", reorder)
	}

	// --- Shop barcodes for everything without one; codes are valid EAN-13.
	codes := must(200, "barcodes")(request("POST", "/api/v1/admin/stock/barcodes", attendant, "", `{"missing":true}`))
	assigned := codes["assigned"].([]any)
	if len(assigned) != 1 {
		t.Fatalf("barcodes: %v", codes)
	}
	newCode := assigned[0].(map[string]any)["barcode"].(string)
	if newCode == code || !validEAN13(newCode) || !validEAN13(code) {
		t.Fatalf("codes %s %s", code, newCode)
	}

	// --- Copy a product: a draft with no stock, new SKUs and no barcode.
	copied := must(200, "copy")(request("POST", "/api/v1/admin/products/"+productID+"/copy", owner, "", ""))
	cv := copied["variants"].([]any)[0].(map[string]any)
	if copied["status"] != "draft" || copied["name"] != "Shea Body Butter (copy)" || cv["stock"].(float64) != 0 || cv["barcode"] != "" || cv["sku"] == variant["sku"] || cv["costPrice"].(float64) != 480 {
		t.Fatalf("copy: %v", copied)
	}

	// --- Expenses lower the profit and, paid in cash, the drawer.
	must(422, "expense without what for")(request("POST", "/api/v1/admin/expenses", owner, "", `{"category":"other","amount":100,"paidWith":"cash"}`))
	must(201, "expense")(request("POST", "/api/v1/admin/expenses", owner, "", `{"category":"transport","amount":300,"paidWith":"cash","note":"Boda to the wholesaler"}`))
	must(201, "rent")(request("POST", "/api/v1/admin/expenses", owner, "", `{"category":"rent","amount":5000,"paidWith":"mpesa"}`))
	summary := must(200, "sales summary")(request("GET", "/api/v1/admin/sales/summary", owner, "", ""))
	profit := summary["total"].(map[string]any)["profit"].(float64)
	if summary["expenses"].(map[string]any)["total"].(float64) != 5300 || summary["profitAfterExpenses"].(float64) != profit-5300 {
		t.Fatalf("summary expenses: %v %v", summary["expenses"], summary["profitAfterExpenses"])
	}

	// --- Close yesterday with a float left in; today expects float + cash
	// sales − cash expenses.
	nairobi, _ := time.LoadLocation("Africa/Nairobi")
	today := time.Now().In(nairobi)
	yesterday := today.AddDate(0, 0, -1).Format("2006-01-02")
	must(422, "difference without a note")(request("PUT", "/api/v1/admin/day-close/"+yesterday, attendant, "", `{"counted":1000,"takenOut":0}`))
	must(200, "close yesterday")(request("PUT", "/api/v1/admin/day-close/"+yesterday, attendant, "", `{"counted":1000,"takenOut":200,"note":"Opening float"}`))
	day := must(200, "today")(request("GET", "/api/v1/admin/day-close", attendant, "", ""))
	f := day["figures"].(map[string]any)
	if f["float"].(float64) != 800 || f["cash"].(float64) != 3200 || f["cashExpenses"].(float64) != 300 || f["expected"].(float64) != 800+3200-300 || day["profit"] != nil {
		t.Fatalf("day figures: %v", day)
	}
	closed := must(200, "close today")(request("PUT", "/api/v1/admin/day-close/"+today.Format("2006-01-02"), attendant, "", `{"counted":3700,"takenOut":3000}`))
	if c := closed["closed"].(map[string]any); c["difference"].(float64) != 0 || c["left"].(float64) != 700 || c["closedBy"] != "Wanjiru K" {
		t.Fatalf("closed: %v", closed["closed"])
	}
	recount := must(200, "close today again")(request("PUT", "/api/v1/admin/day-close/"+today.Format("2006-01-02"), owner, "", `{"counted":3650,"takenOut":3000,"note":"KES 50 short"}`))
	if c := recount["closed"].(map[string]any); c["difference"].(float64) != -50 || len(c["history"].([]any)) != 1 {
		t.Fatalf("recount: %v", recount["closed"])
	}
	if ownerDay := must(200, "owner day")(request("GET", "/api/v1/admin/day-close", owner, "", "")); ownerDay["profit"] == nil {
		t.Fatalf("owner day has no profit: %v", ownerDay)
	}
	history := must(200, "history")(request("GET", "/api/v1/admin/day-close/history", owner, "", ""))
	if len(history["items"].([]any)) != 2 {
		t.Fatalf("history: %v", history)
	}

	// --- Customer book: Akinyi's two visits are one customer; the walk-in
	// without a phone is not listed. Search by phone digits.
	book := must(200, "customer book")(request("GET", "/api/v1/admin/customers?q=0722000111", attendant, "", ""))
	items := book["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("book: %v", book)
	}
	akinyi := items[0].(map[string]any)
	if akinyi["name"] != "Akinyi" || akinyi["orders"].(float64) != 2 || akinyi["spent"].(float64) != 2400 || fmt.Sprint(akinyi["favourites"]) != "[Shea Body Butter]" {
		t.Fatalf("akinyi: %v", akinyi)
	}
	if all := must(200, "book")(request("GET", "/api/v1/admin/customers", owner, "", "")); all["meta"].(map[string]any)["total"].(float64) != 1 {
		t.Fatalf("walk-in listed: %v", all)
	}

	// --- Taking staff access away signs the attendant out at once.
	staffID := staffRow["id"].(string)
	must(200, "remove attendant")(request("PATCH", "/api/v1/admin/users/"+staffID+"/role", owner, "", `{"role":"customer"}`))
	must(401, "removed attendant's token")(request("GET", "/api/v1/admin/inventory", attendant, "", ""))
	status, _ := request("POST", "/api/v1/auth/admin/login", "", "", `{"email":"wanjiru@example.com","password":"Shop12345"}`)
	if status != 401 {
		t.Fatalf("removed attendant signs in to the admin: %d", status)
	}
}

func mustID(t *testing.T, hex string) bson.ObjectID {
	t.Helper()
	id, err := bson.ObjectIDFromHex(hex)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func validEAN13(code string) bool {
	if len(code) != 13 {
		return false
	}
	sum := 0
	for i := 0; i < 12; i++ {
		d := int(code[i] - '0')
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return (10-sum%10)%10 == int(code[12]-'0')
}
