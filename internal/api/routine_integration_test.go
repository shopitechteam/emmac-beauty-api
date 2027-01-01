package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
)

func TestRoutineChatPersistence(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	app, err := New(ctx, config.Config{
		Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Production: true,
		Database:  "emmac_routine_test_" + time.Now().Format("150405000000"),
		JWTSecret: strings.Repeat("s", 32), AccessTTL: time.Hour, RefreshTTL: time.Hour, BcryptCost: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close(ctx)
	defer app.store.Drop(ctx)
	router := app.Router()

	request := func(method, path, guest, token, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if guest != "" {
			req.Header.Set("X-Routine-Guest", guest)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, rec.Code, want, rec.Body)
		}
		return rec.Body.Bytes()
	}
	register := func(email string) string {
		t.Helper()
		data := request("POST", "/auth/register", "", "", `{"firstName":"Test","lastName":"Shopper","email":"`+email+`","password":"Password123"}`, 201)
		var result struct {
			Data struct {
				Tokens struct {
					AccessToken string `json:"accessToken"`
				} `json:"tokens"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &result); err != nil || result.Data.Tokens.AccessToken == "" {
			t.Fatalf("register session: %v", err)
		}
		return result.Data.Tokens.AccessToken
	}

	const chats = "/routine/chats"
	originalGuest := strings.Repeat("a", 64)
	otherGuest := strings.Repeat("b", 64)
	first := chats + "/a0000000-0000-4000-8000-000000000001"
	second := chats + "/a0000000-0000-4000-8000-000000000002"
	legacy := chats + "/a0000000-0000-4000-8000-000000000003"
	firstTurn := first + "/turns/question-1"
	firstQuestion := `{"text":"Build a simple routine","audience":"her","create":true}`

	request("GET", chats, "", "", "", 401)
	request("PUT", firstTurn, originalGuest, "", firstQuestion, 200)
	request("PUT", firstTurn, originalGuest, "", firstQuestion, 200)
	request("GET", first, otherGuest, "", "", 404)
	request("PUT", first+"/turns/another", originalGuest, "", `{"text":"Follow-up"}`, 409)
	pending := request("GET", first, originalGuest, "", "", 200)
	if strings.Count(string(pending), "Build a simple routine") != 2 || !strings.Contains(string(pending), `"pending":"question-1"`) {
		t.Fatalf("expected a title and one saved unanswered question: %s", pending)
	}
	request("PATCH", firstTurn, originalGuest, "", `{"message":"Bad link","products":[{"name":"unsafe","href":"javascript:alert(1)"}]}`, 422)
	request("PATCH", firstTurn, originalGuest, "", `{"message":"Use a simple routine.","products":[],"suggestions":[]}`, 200)
	duplicate := request("PATCH", firstTurn, originalGuest, "", `{"message":"Overwrite attempt"}`, 200)
	if !strings.Contains(string(duplicate), "Use a simple routine.") {
		t.Fatalf("retry did not return the stored reply: %s", duplicate)
	}

	request("PUT", second+"/turns/question-2", originalGuest, "", `{"text":"Help with beard care","create":true}`, 200)
	history := request("GET", chats+"?limit=1", originalGuest, "", "", 200)
	if !strings.Contains(string(history), "Help with beard care") || !strings.Contains(string(history), `"hasMore":true`) || strings.Contains(string(history), `"turns"`) {
		t.Fatalf("unexpected history page: %s", history)
	}
	request("GET", first, originalGuest, "broken-token", "", 401)

	owner := register("guide-owner@example.com")
	other := register("guide-other@example.com")
	request("GET", first, originalGuest, owner, "", 404)
	request("POST", chats+"/claim", originalGuest, owner, "", 200)
	request("GET", first, originalGuest, "", "", 404)
	request("GET", first, "", other, "", 404)
	stored := request("GET", first, "", owner, "", 200)
	if !strings.Contains(string(stored), "Use a simple routine.") {
		t.Fatalf("the account should see the same answer without the guest cookie: %s", stored)
	}

	data := `{"updatedAt":"2026-10-12T12:00:00Z","turns":[{"id":"import-0","text":"Old question","reply":{"message":"Old answer"}},{"id":"import-1","text":"Old unanswered question"}]}`
	request("POST", legacy+"/import", "", owner, data, 201)
	request("POST", legacy+"/import", "", owner, data, 200)
	imported := request("GET", legacy, "", owner, "", 200)
	if !strings.Contains(string(imported), "Old answer") || !strings.Contains(string(imported), `"pending":"import-1"`) {
		t.Fatalf("browser import lost history: %s", imported)
	}
}
