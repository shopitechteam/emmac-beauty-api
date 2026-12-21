package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestAdminModules covers the endpoints the admin app depends on: inventory,
// discounts, shelves, banners, newsletter, review moderation, customers and
// the order summary.
func TestAdminModules(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	// No Redis: rate limits would otherwise share counters with other runs.
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_admin_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{}}
	a, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	defer a.store.Drop(ctx)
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
		r.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	data := func(res map[string]any) map[string]any { return res["data"].(map[string]any) }
	list := func(res map[string]any) []any { return res["data"].([]any) }
	items := func(res map[string]any) []any { return data(res)["items"].([]any) }
	expect := func(label string, want, got int, res map[string]any) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: want %d, got %d %v", label, want, got, res)
		}
	}
	register := func(email string) string {
		t.Helper()
		status, res := request("POST", "/api/v1/auth/register", "", `{"email":"`+email+`","password":"Password123","firstName":"Wanjiru","lastName":"Kamau"}`)
		expect("register "+email, 201, status, res)
		return data(res)["tokens"].(map[string]any)["accessToken"].(string)
	}
	register("admin@example.com")
	if _, err := a.store.Collection("users").UpdateOne(ctx, bson.M{"email": "admin@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}}}); err != nil {
		t.Fatal(err)
	}
	status, res := request("POST", "/api/v1/auth/admin/login", "", `{"email":"admin@example.com","password":"Password123"}`)
	expect("admin login", 200, status, res)
	admin := data(res)["tokens"].(map[string]any)["accessToken"].(string)
	shopper := register("shopper@example.com")

	// Customers can't reach any of it.
	for _, path := range []string{"/api/v1/admin/inventory", "/api/v1/admin/users", "/api/v1/admin/orders/summary", "/api/v1/admin/banners", "/api/v1/admin/newsletter", "/api/v1/admin/collections", "/api/v1/admin/reviews/counts"} {
		status, res = request("GET", path, shopper, "")
		expect("shopper "+path, 403, status, res)
	}

	// Catalogue: a product with one stocked and one empty variant.
	category := bson.NewObjectID()
	if _, err := a.store.Collection("categories").InsertOne(ctx, bson.M{"_id": category, "name": "Skincare", "slug": "skincare", "level": 1}); err != nil {
		t.Fatal(err)
	}
	status, res = request("POST", "/api/v1/admin/brands", admin, `{"name":"Emmac Naturals"}`)
	expect("create brand", 201, status, res)
	status, res = request("POST", "/api/v1/admin/products", admin, `{"name":"Pawpaw Lotion","description":"Lotion","brand":"Emmac Naturals","categoryId":"`+category.Hex()+`","status":"active","variants":[{"sku":"PAW-350","price":400,"stock":4,"weightGrams":380,"attributes":[{"name":"Size","value":"350","unit":"ml"}]},{"sku":"PAW-700","price":700,"stock":0}]}`)
	expect("create product", 201, status, res)
	product := data(res)["id"].(string)

	status, res = request("GET", "/api/v1/admin/brands", admin, "")
	expect("brands", 200, status, res)
	if n := list(res)[0].(map[string]any)["productCount"].(float64); n != 1 {
		t.Fatalf("brand productCount: %v", n)
	}
	status, res = request("GET", "/api/v1/admin/products?inStock=false&limit=1", admin, "")
	expect("out of stock filter", 200, status, res)
	if total := data(res)["meta"].(map[string]any)["total"].(float64); total != 0 {
		t.Fatalf("a product with stock counted as out of stock: %v", total)
	}

	// Discount writes only the was-price, and keeps every other variant field.
	status, res = request("POST", "/api/v1/admin/products/"+product+"/discount", admin, `{"percent":20}`)
	expect("discount", 200, status, res)
	p := data(res)
	if p["isOnSale"] != true || p["maxDiscountPercent"].(float64) != 20 {
		t.Fatalf("discount not applied: %v %v", p["isOnSale"], p["maxDiscountPercent"])
	}
	first := p["variants"].([]any)[0].(map[string]any)
	if first["compareAtPrice"].(float64) != 500 || first["weightGrams"].(float64) != 380 || first["stock"].(float64) != 4 || len(first["attributes"].([]any)) != 1 {
		t.Fatalf("discount changed other variant fields: %v", first)
	}
	status, res = request("POST", "/api/v1/admin/products/"+product+"/discount", admin, `{"percent":95}`)
	expect("discount over limit", 422, status, res)
	status, res = request("POST", "/api/v1/admin/products/"+product+"/discount", admin, `{"percent":0}`)
	expect("clear discount", 200, status, res)
	if data(res)["isOnSale"] != false {
		t.Fatal("discount was not cleared")
	}

	// Inventory: two SKUs, one in stock and one out, valued at on-hand × price.
	status, res = request("GET", "/api/v1/admin/inventory", admin, "")
	expect("inventory", 200, status, res)
	summary := data(res)["summary"].(map[string]any)
	if summary["skus"].(float64) != 2 || summary["outOfStock"].(float64) != 1 || summary["lowStock"].(float64) != 1 || summary["stockValue"].(float64) != 1600 {
		t.Fatalf("inventory summary: %v", summary)
	}
	if groups := data(res)["categories"].([]any); len(groups) != 1 || groups[0].(map[string]any)["name"] != "Skincare" {
		t.Fatalf("inventory groups: %v", groups)
	}
	status, res = request("GET", "/api/v1/admin/inventory?state=out&q=paw", admin, "")
	expect("inventory filter", 200, status, res)
	if rows := items(res); len(rows) != 1 || rows[0].(map[string]any)["sku"] != "PAW-700" {
		t.Fatalf("inventory filter rows: %v", rows)
	}

	now0 := time.Now().UTC().Truncate(time.Millisecond)
	// Shelves: defaults exist, pinning puts a product first and is idempotent.
	status, res = request("GET", "/api/v1/admin/collections", admin, "")
	expect("shelves", 200, status, res)
	if len(list(res)) != 4 {
		t.Fatalf("want 4 default shelves, got %v", list(res))
	}
	shelf := ""
	for _, s := range list(res) {
		if s.(map[string]any)["slug"] == "bestsellers" {
			shelf = s.(map[string]any)["id"].(string)
		}
	}
	status, res = request("GET", "/api/v1/collections/bestsellers", "", "")
	expect("empty bestsellers", 200, status, res)
	if n := len(data(res)["products"].([]any)); n != 0 {
		t.Fatalf("a product with no sales is a bestseller: %d", n)
	}
	for i := 0; i < 2; i++ {
		status, res = request("POST", "/api/v1/admin/collections/"+shelf+"/pin", admin, `{"productId":"`+product+`"}`)
		expect("pin", 200, status, res)
	}
	if data(res)["pinnedCount"].(float64) != 1 {
		t.Fatalf("pinning twice pinned twice: %v", data(res))
	}
	status, res = request("GET", "/api/v1/admin/collections/pins/"+product, admin, "")
	expect("pins", 200, status, res)
	if ids := data(res)["collectionIds"].([]any); len(ids) != 1 || ids[0] != shelf {
		t.Fatalf("pins: %v", ids)
	}
	status, res = request("GET", "/api/v1/collections/bestsellers", "", "")
	expect("pinned bestsellers", 200, status, res)
	if products := data(res)["products"].([]any); len(products) != 1 || products[0].(map[string]any)["id"] != product {
		t.Fatalf("pinned product missing from shelf: %v", products)
	}
	status, res = request("DELETE", "/api/v1/admin/collections/"+shelf+"/pin/"+product, admin, "")
	expect("unpin", 200, status, res)

	// A shelf saved by the earlier Node API: {product, position} members, null
	// rule fields and extra keys. It must read as it is.
	productID, _ := bson.ObjectIDFromHex(product)
	if _, err := a.store.Collection("collections").InsertOne(ctx, bson.M{"_id": bson.NewObjectID(), "name": "Staff picks", "slug": "staff-picks", "type": "manual", "rule": nil, "ruleWindowDays": nil, "limit": 12, "members": bson.A{bson.M{"product": productID, "position": 0}}, "pinned": bson.A{}, "heroImageKey": "", "description": "Old", "isActive": true, "position": 9, "createdAt": now0, "updatedAt": now0}); err != nil {
		t.Fatal(err)
	}
	status, res = request("GET", "/api/v1/collections/staff-picks", "", "")
	expect("legacy shelf", 200, status, res)
	if products := data(res)["products"].([]any); len(products) != 1 {
		t.Fatalf("legacy shelf products: %v", products)
	}
	status, res = request("GET", "/api/v1/collections", "", "")
	expect("home shelves with legacy data", 200, status, res)

	// Banners: an image that was never uploaded is refused; a stored banner can
	// be edited, scheduled and taken off the shop.
	status, res = request("POST", "/api/v1/admin/banners", admin, `{"placement":"hero","title":"Glow","imageKey":"banners/missing.jpg"}`)
	expect("banner without upload", 422, status, res)
	bannerID := bson.NewObjectID()
	now := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := a.store.Collection("banners").InsertOne(ctx, bson.M{"_id": bannerID, "placement": "hero", "title": "Glow", "imageKey": "banners/glow.jpg", "isActive": true, "position": 0, "createdAt": now, "updatedAt": now}); err != nil {
		t.Fatal(err)
	}
	status, res = request("PATCH", "/api/v1/admin/banners/"+bannerID.Hex(), admin, `{"ctaLabel":"Shop","ctaHref":"javascript:alert(1)"}`)
	expect("unsafe link", 422, status, res)
	status, res = request("PATCH", "/api/v1/admin/banners/"+bannerID.Hex(), admin, `{"ctaLabel":"Shop","ctaHref":"/shop?sale=1"}`)
	expect("edit banner", 200, status, res)
	status, res = request("GET", "/api/v1/banners?placement=hero", "", "")
	expect("live banners", 200, status, res)
	if len(list(res)) != 1 {
		t.Fatalf("live banners: %v", list(res))
	}
	future := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	status, res = request("PATCH", "/api/v1/admin/banners/"+bannerID.Hex(), admin, `{"startsAt":"`+future+`"}`)
	expect("schedule banner", 200, status, res)
	if data(res)["isLive"] != false {
		t.Fatal("a scheduled banner reports live")
	}
	status, res = request("GET", "/api/v1/banners", "", "")
	expect("scheduled banners", 200, status, res)
	if len(list(res)) != 0 {
		t.Fatalf("a scheduled banner is on the shop: %v", list(res))
	}
	status, res = request("DELETE", "/api/v1/admin/banners/"+bannerID.Hex(), admin, "")
	expect("delete banner", 204, status, res)

	// Newsletter: signing up twice is one subscriber; unsubscribing needs the token.
	// A sign-up from the earlier API has no token until the address signs up again.
	if _, err := a.store.Collection("subscribers").InsertOne(ctx, bson.M{"_id": bson.NewObjectID(), "email": "amina@example.com", "source": "homepage", "isActive": false, "subscribedAt": now0, "unsubscribedAt": now0}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		status, res = request("POST", "/api/v1/newsletter", "", `{"email":" Amina@Example.com ","source":"footer"}`)
		expect("subscribe", 201, status, res)
	}
	status, res = request("POST", "/api/v1/newsletter", "", `{"email":"not-an-email"}`)
	expect("bad email", 422, status, res)
	status, res = request("GET", "/api/v1/admin/newsletter/stats", admin, "")
	expect("newsletter stats", 200, status, res)
	if data(res)["active"].(float64) != 1 || data(res)["total"].(float64) != 1 {
		t.Fatalf("newsletter stats: %v", data(res))
	}
	var sub struct {
		ID    bson.ObjectID `bson:"_id"`
		Token string        `bson:"unsubscribeToken"`
	}
	if err := a.store.Collection("subscribers").FindOne(ctx, bson.M{"email": "amina@example.com"}).Decode(&sub); err != nil {
		t.Fatal(err)
	}
	status, res = request("POST", "/api/v1/newsletter/unsubscribe", "", `{"token":"`+sub.Token+`"}`)
	expect("unsubscribe", 200, status, res)
	status, res = request("GET", "/api/v1/admin/newsletter?status=unsubscribed&q=amina", admin, "")
	expect("unsubscribed list", 200, status, res)
	if len(items(res)) != 1 {
		t.Fatalf("unsubscribed list: %v", items(res))
	}
	status, res = request("DELETE", "/api/v1/admin/newsletter/"+sub.ID.Hex(), admin, "")
	expect("delete subscriber", 204, status, res)

	// Reviews: an unverified review waits; staff publish, feature, reply, then
	// delete it, and the product's rating follows each step.
	status, res = request("POST", "/api/v1/reviews", shopper, `{"productId":"`+product+`","rating":4,"comment":"Smells lovely and soaks in fast."}`)
	expect("write review", 201, status, res)
	review := data(res)["id"].(string)
	status, res = request("GET", "/api/v1/admin/reviews/counts", admin, "")
	expect("review counts", 200, status, res)
	if data(res)["pending"].(float64) != 1 {
		t.Fatalf("review counts: %v", data(res))
	}
	status, res = request("PATCH", "/api/v1/admin/reviews/"+review+"/feature", admin, `{"isFeatured":true}`)
	expect("feature pending review", 409, status, res)
	status, res = request("PATCH", "/api/v1/admin/reviews/bulk", admin, `{"ids":["`+review+`"],"status":"published"}`)
	expect("bulk publish", 200, status, res)
	if data(res)["updated"].(float64) != 1 {
		t.Fatalf("bulk publish: %v", data(res))
	}
	status, res = request("PATCH", "/api/v1/admin/reviews/"+review+"/feature", admin, `{"isFeatured":true}`)
	expect("feature", 200, status, res)
	status, res = request("POST", "/api/v1/admin/reviews/"+review+"/replies", admin, `{"comment":"Thank you, Wanjiru!"}`)
	expect("reply", 200, status, res)
	replies := data(res)["replies"].([]any)
	if len(replies) != 1 || replies[0].(map[string]any)["user"].(map[string]any)["name"] != "Emmac Beauty" {
		t.Fatalf("staff reply: %v", replies)
	}
	status, res = request("GET", "/api/v1/admin/reviews?status=published&rating=4&q=lovely", admin, "")
	expect("filtered reviews", 200, status, res)
	if rows := items(res); len(rows) != 1 || rows[0].(map[string]any)["product"].(map[string]any)["name"] != "Pawpaw Lotion" {
		t.Fatalf("admin review rows: %v", rows)
	}
	var rated struct {
		Count int `bson:"reviewCount"`
	}
	_ = a.store.Collection("products").FindOne(ctx, bson.M{"slug": "pawpaw-lotion"}).Decode(&rated)
	if rated.Count != 1 {
		t.Fatalf("published review not counted: %d", rated.Count)
	}
	status, res = request("DELETE", "/api/v1/admin/reviews/"+review, admin, "")
	expect("delete review", 204, status, res)
	_ = a.store.Collection("products").FindOne(ctx, bson.M{"slug": "pawpaw-lotion"}).Decode(&rated)
	if rated.Count != 0 {
		t.Fatalf("deleted review still counted: %d", rated.Count)
	}

	// Customers: listed without secrets; suspending signs them out everywhere.
	status, res = request("GET", "/api/v1/admin/users?q=shopper", admin, "")
	expect("users", 200, status, res)
	rows := items(res)
	if len(rows) != 1 {
		t.Fatalf("users: %v", rows)
	}
	customer := rows[0].(map[string]any)
	if _, leaked := customer["passwordHash"]; leaked || customer["name"] != "Wanjiru Kamau" {
		t.Fatalf("user row: %v", customer)
	}
	status, res = request("PATCH", "/api/v1/admin/users/"+customer["id"].(string)+"/status", admin, `{"status":"suspended"}`)
	expect("suspend", 200, status, res)
	status, res = request("GET", "/api/v1/auth/me", shopper, "")
	expect("suspended session", 401, status, res)
	status, res = request("PATCH", "/api/v1/admin/users/"+customer["id"].(string)+"/status", admin, `{"status":"active"}`)
	expect("restore", 200, status, res)
	var self struct {
		ID bson.ObjectID `bson:"_id"`
	}
	_ = a.store.Collection("users").FindOne(ctx, bson.M{"email": "admin@example.com"}).Decode(&self)
	status, res = request("PATCH", "/api/v1/admin/users/"+self.ID.Hex()+"/status", admin, `{"status":"suspended"}`)
	expect("suspend self", 409, status, res)

	// Order summary answers on an empty shop.
	status, res = request("GET", "/api/v1/admin/orders/summary", admin, "")
	expect("order summary", 200, status, res)
	if data(res)["needsAction"].(map[string]any)["paymentReview"].(float64) != 0 {
		t.Fatalf("order summary: %v", data(res))
	}
}
