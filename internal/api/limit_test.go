package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func TestRateLimitsWithoutRedis(t *testing.T) {
	app := &App{cfg: config.Config{
		Version: "v1", RateLimitMax: 2, RateLimitWindow: time.Hour,
		APIKeys: map[string]bool{"fixture-key": true}, CORSOrigins: map[string]bool{"https://shop.example": true},
	}}
	router := app.Router()
	request := func(remoteAddr, forwarded, key, path string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = remoteAddr
		req.Header.Set("X-Forwarded-For", forwarded)
		req.Header.Set("X-API-Key", key)
		req.Header.Set("Origin", "https://shop.example")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: got %d, want %d", path, rec.Code, want)
		}
		if want == 429 && (rec.Header().Get("Retry-After") == "" || rec.Header().Get("Access-Control-Expose-Headers") != "Retry-After") {
			t.Fatalf("missing retry information: %v", rec.Header())
		}
	}

	// Requests rejected by the key gate still use the global budget. An
	// untrusted sender cannot substitute a client address with a header.
	request("192.0.2.10:443", "203.0.113.1", "", "/api/v1/health-similar", 401)
	request("192.0.2.10:443", "203.0.113.2", "", "/api/v1/products", 401)
	request("192.0.2.10:443", "203.0.113.3", "fixture-key", "/api/v1/health", 429)
	request("192.0.2.11:443", "", "", "/api/v1/health", 200)
	request("192.0.2.12:443", "", "fixture-key", "/api/v1/auth/me", 401)
}

func TestTrustedProxyAndIPv6Buckets(t *testing.T) {
	app := &App{cfg: config.Config{
		Version: "v1", RateLimitMax: 1, RateLimitWindow: time.Hour, TrustedProxyCIDRs: []string{"192.0.2.10"},
	}}
	router := app.Router()
	request := func(peer, forwarded string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
		req.RemoteAddr = peer
		req.Header.Set("X-Forwarded-For", forwarded)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("peer %s: got %d, want %d", peer, rec.Code, want)
		}
	}
	request("192.0.2.10:443", "203.0.113.1", 200)
	request("192.0.2.10:443", "203.0.113.2", 200)
	request("192.0.2.10:443", "203.0.113.1", 429)
	request("[2001:db8:1:2::1]:443", "", 200)
	request("[2001:db8:1:2::2]:443", "", 429)
	request("[2001:db8:1:3::1]:443", "", 200)
}

func TestConcurrentLocalRateBudget(t *testing.T) {
	app := &App{}
	var wg sync.WaitGroup
	admitted := make(chan struct{}, 32)
	for range 32 {
		wg.Go(func() {
			if ok, _ := app.allowRate(context.Background(), "test", "same", 7, time.Hour); ok {
				admitted <- struct{}{}
			}
		})
	}
	wg.Wait()
	if got := len(admitted); got != 7 {
		t.Fatalf("admitted %d concurrent requests, want 7", got)
	}
}

func TestRedisRateBudgetSharedAndExpires(t *testing.T) {
	raw := os.Getenv("INTEGRATION_REDIS_URL")
	if raw == "" {
		t.Skip("set INTEGRATION_REDIS_URL for the shared limiter test")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	defer client.Close()
	first, second := &App{redis: client}, &App{redis: client}
	identity := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	ctx := context.Background()
	if ok, _ := first.allowRate(ctx, "integration", identity, 1, time.Hour); !ok {
		t.Fatal("first request was blocked")
	}
	if ok, _ := second.allowRate(ctx, "integration", identity, 1, time.Hour); ok {
		t.Fatal("a second API instance bypassed the shared budget")
	}
	pattern := "rl:v2:integration:*:" + identity
	keys, _, err := client.Scan(ctx, 0, pattern, 100).Result()
	if err != nil || len(keys) != 1 {
		t.Fatalf("could not find limiter key: %v", err)
	}
	if ttl, err := client.PTTL(ctx, keys[0]).Result(); err != nil || ttl <= 0 {
		t.Fatalf("limiter key has no expiration: %v, %v", ttl, err)
	}
	if err := client.Del(ctx, keys[0]).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := first.allowRate(ctx, "integration", identity, 1, time.Hour); ok {
		t.Fatal("Redis loss reopened this instance's used budget")
	}
}

func TestAccountAttemptsAreSharedAcrossSources(t *testing.T) {
	app := &App{}
	router := gin.New()
	router.POST("/login", func(c *gin.Context) {
		if app.loginAccountLimit(c, "same@example.test") {
			c.Status(http.StatusUnauthorized)
		}
	})
	for i := range 11 {
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = "192.0.2." + strconv.Itoa(i+1) + ":443"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if (i < 10 && rec.Code != 401) || (i == 10 && rec.Code != 429) {
			t.Fatalf("attempt %d got status %d", i+1, rec.Code)
		}
	}
}
