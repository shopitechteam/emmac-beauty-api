package api

import (
	"encoding/json"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRouterPublicHealthAndAdminGuard(t *testing.T) {
	a := &App{cfg: config.Config{Version: "v1", JWTSecret: strings.Repeat("x", 32), CORSOrigins: map[string]bool{"http://localhost:3000": true}, APIKeys: map[string]bool{}}, started: time.Now()}
	r := a.Router()
	for _, tc := range []struct {
		method, path string
		status       int
	}{{"GET", "/api/v1/health", 200}, {"GET", "/api/v1/admin/products", 401}, {"GET", "/api/v1/does-not-exist", 404}} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.status {
			t.Fatalf("%s %s: got %d, want %d: %s", tc.method, tc.path, rec.Code, tc.status, rec.Body.String())
		}
		if rec.Code != 404 {
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if _, ok := body["success"]; !ok {
				t.Fatalf("missing response envelope: %s", rec.Body.String())
			}
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/products", nil)
	req.Header.Set("Origin", "https://evil.example")
	r.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("CORS: got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/orders", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	r.ServeHTTP(rec, req)
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Idempotency-Key") {
		t.Fatalf("checkout CORS preflight: %d %v", rec.Code, rec.Header())
	}
}
