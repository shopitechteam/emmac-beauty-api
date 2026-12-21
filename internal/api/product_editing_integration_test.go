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

// TestProductEditing guards what an editor must not lose: saving a product's
// details or a variant's price keeps its photos, video, sale window and stock,
// and the media endpoint changes only the variant it names.
func TestProductEditing(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_editing_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{}, PublicURL: "https://media.example.test"}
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
	if status, res := request("POST", "/api/v1/auth/register", "", `{"email":"admin@example.com","password":"Password123"}`); status != 201 {
		t.Fatalf("register: %d %v", status, res)
	}
	if _, err := a.store.Collection("users").UpdateOne(ctx, bson.M{"email": "admin@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}}}); err != nil {
		t.Fatal(err)
	}
	_, res := request("POST", "/api/v1/auth/admin/login", "", `{"email":"admin@example.com","password":"Password123"}`)
	admin := data(res)["tokens"].(map[string]any)["accessToken"].(string)
	category := bson.NewObjectID()
	if _, err := a.store.Collection("categories").InsertOne(ctx, bson.M{"_id": category, "name": "Lips", "slug": "lips"}); err != nil {
		t.Fatal(err)
	}
	status, res := request("POST", "/api/v1/admin/products", admin, `{"name":"Velvet Lipstick","description":"Matte","brand":"Emmac","categoryId":"`+category.Hex()+`","status":"active","variants":[{"sku":"LIP-RED","price":900,"stock":5,"attributes":[{"name":"Shade","value":"Red"}]},{"sku":"LIP-NUDE","price":900,"stock":3,"attributes":[{"name":"Shade","value":"Nude"}]}]}`)
	if status != 201 {
		t.Fatalf("create: %d %v", status, res)
	}
	pid := data(res)["id"].(string)
	productID, _ := bson.ObjectIDFromHex(pid)
	// Staff see the category by name, on the product and in the full list.
	if cat := data(res)["category"].(map[string]any); cat["name"] != "Lips" || cat["slug"] != "lips" {
		t.Fatalf("created product category: %v", cat)
	}
	if status, res := request("GET", "/api/v1/admin/products?view=full", admin, ""); status != 200 || data(res)["items"].([]any)[0].(map[string]any)["category"].(map[string]any)["name"] != "Lips" {
		t.Fatalf("admin list category: %d %v", status, res)
	}
	red := data(res)["variants"].([]any)[0].(map[string]any)["id"].(string)
	nude := data(res)["variants"].([]any)[1].(map[string]any)["id"].(string)
	// Media as uploads leave it (no object storage in tests), plus a sale window.
	if _, err := a.store.Collection("products").UpdateOne(ctx, bson.M{"_id": productID, "variants.sku": "LIP-RED"}, bson.M{"$set": bson.M{
		"variants.$.imageKeys": bson.A{"products/red-1.jpg", "products/red-2.jpg", "products/red-3.jpg"},
		"variants.$.videoKey":  "products/red.mp4", "variants.$.videoPosterKey": "products/red-poster.jpg",
		"variants.$.compareAtPrice": 1200, "variants.$.saleEndsAt": time.Now().Add(48 * time.Hour), "variants.$.lowStockThreshold": 2,
	}}); err != nil {
		t.Fatal(err)
	}
	variant := func(label, id string) map[string]any {
		t.Helper()
		status, res := request("GET", "/api/v1/admin/products/"+pid, admin, "")
		if status != 200 {
			t.Fatalf("%s: read %d %v", label, status, res)
		}
		for _, v := range data(res)["variants"].([]any) {
			if v.(map[string]any)["id"] == id {
				return v.(map[string]any)
			}
		}
		t.Fatalf("%s: variant %s is gone", label, id)
		return nil
	}
	keys := func(v map[string]any) string { return fmt.Sprint(v["imageKeys"]) }
	const allRed = "[products/red-1.jpg products/red-2.jpg products/red-3.jpg]"

	// Details only: variants untouched.
	if status, res := request("PATCH", "/api/v1/admin/products/"+pid, admin, `{"name":"Velvet Matte Lipstick","tags":["matte"]}`); status != 200 {
		t.Fatalf("rename: %d %v", status, res)
	}
	if v := variant("rename", red); keys(v) != allRed || v["videoKey"] != "products/red.mp4" {
		t.Fatalf("renaming lost media: %v", v)
	}

	// The old editor's payload: every variant resent without media. A price
	// change must keep photos, video, sale and stock.
	status, res = request("PATCH", "/api/v1/admin/products/"+pid, admin, `{"variants":[{"sku":"LIP-RED","price":950,"stock":99,"isActive":true,"attributes":[{"name":"Shade","value":"Red"}]},{"sku":"LIP-NUDE","price":900,"stock":3,"isActive":true,"attributes":[{"name":"Shade","value":"Nude"}]}]}`)
	if status != 200 {
		t.Fatalf("price change: %d %v", status, res)
	}
	v := variant("price change", red)
	if keys(v) != allRed || v["videoKey"] != "products/red.mp4" || v["price"].(float64) != 950 || v["compareAtPrice"].(float64) != 1200 || v["stock"].(float64) != 5 || v["lowStockThreshold"].(float64) != 2 {
		t.Fatalf("price change kept the wrong things: %v", v)
	}

	// Clearing is explicit; raising the price past the old compare-at drops it.
	request("PATCH", "/api/v1/admin/products/"+pid, admin, `{"variants":[{"id":"`+red+`","sku":"LIP-RED","price":1300},{"id":"`+nude+`","sku":"LIP-NUDE","price":900}]}`)
	if v := variant("price above compare", red); v["compareAtPrice"] != nil && v["compareAtPrice"].(float64) != 0 {
		t.Fatalf("a compare-at price under the price must go: %v", v["compareAtPrice"])
	}

	// Renaming a SKU, naming the variant by id, keeps the same variant.
	status, res = request("PATCH", "/api/v1/admin/products/"+pid, admin, `{"variants":[{"id":"`+red+`","sku":"LIP-RUBY","price":1300},{"id":"`+nude+`","sku":"LIP-NUDE","price":900}]}`)
	if status != 200 {
		t.Fatalf("rename SKU: %d %v", status, res)
	}
	if v := variant("rename SKU", red); v["sku"] != "LIP-RUBY" || keys(v) != allRed || v["stock"].(float64) != 5 {
		t.Fatalf("renamed SKU lost its variant: %v", v)
	}

	// Media: reorder and remove, scoped to one variant.
	media := func(id, body string) (int, map[string]any) {
		return request("PUT", "/api/v1/admin/products/"+pid+"/variants/"+id+"/media", admin, body)
	}
	if status, res := media(red, `{"imageKeys":["products/red-3.jpg","products/red-1.jpg"],"videoKey":"products/red.mp4","videoPosterKey":"products/red-poster.jpg"}`); status != 200 {
		t.Fatalf("reorder: %d %v", status, res)
	}
	if v := variant("reorder", red); keys(v) != "[products/red-3.jpg products/red-1.jpg]" || v["price"].(float64) != 1300 {
		t.Fatalf("reorder: %v", v)
	}
	if v := variant("other variant", nude); keys(v) != "[]" {
		t.Fatalf("media leaked to another variant: %v", keys(v))
	}
	status, res = request("GET", "/api/v1/products/velvet-matte-lipstick", "", "")
	if status != 200 || !strings.Contains(fmt.Sprint(data(res)["heroImageUrl"]), "products/red-3.jpg") {
		t.Fatalf("storefront cover follows the first photo: %d %v", status, data(res)["heroImageUrl"])
	}
	// A photo another variant already uses can be shared without re-uploading.
	if status, res := media(nude, `{"imageKeys":["products/red-1.jpg"]}`); status != 200 {
		t.Fatalf("share a photo: %d %v", status, res)
	}
	for label, body := range map[string]string{
		"never uploaded":       `{"imageKeys":["products/somewhere-else.jpg"]}`,
		"poster without video": `{"imageKeys":[],"videoPosterKey":"products/red-poster.jpg"}`,
		"too many":             `{"imageKeys":["a","b","c","d","e","f","g","h","i","j","k","l","m"]}`,
		"missing list":         `{}`,
	} {
		if status, res := media(red, body); status != 422 {
			t.Fatalf("%s must be refused: %d %v", label, status, res)
		}
	}
	if status, _ := media(bson.NewObjectID().Hex(), `{"imageKeys":[]}`); status != 404 {
		t.Fatalf("unknown variant: %d", status)
	}
	if status, res := media(red, `{"imageKeys":[]}`); status != 200 {
		t.Fatalf("remove all: %d %v", status, res)
	}
	// Browsers ask before sending a PUT from the admin's origin.
	preflight := httptest.NewRecorder()
	req := httptest.NewRequest("OPTIONS", "/api/v1/admin/products/"+pid+"/variants/"+red+"/media", nil)
	req.Header.Set("Access-Control-Request-Method", "PUT")
	r.ServeHTTP(preflight, req)
	if !strings.Contains(preflight.Header().Get("Access-Control-Allow-Methods"), "PUT") {
		t.Fatalf("CORS must allow PUT for the media editor: %q", preflight.Header().Get("Access-Control-Allow-Methods"))
	}
	if v := variant("removed", red); keys(v) != "[]" || v["videoKey"] != "" {
		t.Fatalf("remove all: %v", v)
	}
}
