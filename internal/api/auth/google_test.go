package auth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const testGoogleClient = "emmac-test.apps.googleusercontent.com"

func googleTestTokens(t *testing.T) (*oidc.IDTokenVerifier, func(jwt.MapClaims) string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	verifier := oidc.NewVerifier("https://accounts.google.com", &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}, &oidc.Config{ClientID: testGoogleClient})
	return verifier, func(overrides jwt.MapClaims) string {
		t.Helper()
		claims := jwt.MapClaims{
			"aud": testGoogleClient, "iss": "accounts.google.com", "exp": time.Now().Add(time.Hour).Unix(),
			"iat": time.Now().Unix(), "sub": "google-subject", "nonce": strings.Repeat("n", 43),
			"email": "shopper@example.com", "email_verified": true, "given_name": "Amina", "family_name": "Kimani",
		}
		for name, value := range overrides {
			claims[name] = value
		}
		token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
}

func TestGoogleTokenVerification(t *testing.T) {
	verifier, sign := googleTestTokens(t)
	for _, item := range []struct {
		name   string
		claims jwt.MapClaims
		valid  bool
	}{
		{"verified", nil, true},
		{"different audience", jwt.MapClaims{"aud": "other-client"}, false},
		{"different issuer", jwt.MapClaims{"iss": "https://other.example"}, false},
		{"expired", jwt.MapClaims{"exp": time.Now().Add(-time.Hour).Unix()}, false},
		{"wrong nonce", jwt.MapClaims{"nonce": strings.Repeat("x", 43)}, false},
		{"unverified email", jwt.MapClaims{"email_verified": false}, false},
		{"wrong authorized party", jwt.MapClaims{"azp": "other-client"}, false},
	} {
		t.Run(item.name, func(t *testing.T) {
			identity, err := verifyGoogleIdentity(context.Background(), verifier, testGoogleClient,
				googleCredential{IDToken: sign(item.claims), Nonce: strings.Repeat("n", 43)})
			if (err == nil) != item.valid || (item.valid && identity.subject != "google-subject") {
				t.Fatalf("unexpected identity %#v or error %v", identity, err)
			}
		})
	}
}

func TestGoogleAccountSignIn(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	store, err := repository.Open(ctx, uri, "emmac_google_test_"+bson.NewObjectID().Hex())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	defer store.Drop(ctx)
	cfg := config.Config{GoogleClientID: testGoogleClient, JWTSecret: strings.Repeat("s", 32),
		AccessTTL: time.Hour, RefreshTTL: time.Hour, BcryptCost: 4}
	handler := New(cfg, store)
	verifier, sign := googleTestTokens(t)
	handler.google = verifier
	router := gin.New()
	handler.Register(router.Group(""), func(string, int64, time.Duration) gin.HandlerFunc {
		return func(c *gin.Context) { c.Next() }
	}, nil)

	send := func(path, access string, payload any, want int) map[string]any {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if access != "" {
			req.Header.Set("Authorization", "Bearer "+access)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", path, rec.Code, want, rec.Body)
		}
		var result struct{ Data map[string]any }
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Data
	}

	in := googleCredential{IDToken: sign(nil), Nonce: strings.Repeat("n", 43)}
	first := send("/auth/google", "", in, 201)
	firstUser := first["user"].(map[string]any)
	if firstUser["hasPassword"] != false || firstUser["emailVerified"] != true {
		t.Fatalf("unexpected new Google user %v", firstUser)
	}
	access := first["tokens"].(map[string]any)["accessToken"].(string)
	later := send("/auth/google", "", in, 200)["user"].(map[string]any)
	if later["id"] != firstUser["id"] {
		t.Fatal("repeat Google login created a different account")
	}
	staleSession, err := store.Users().ByGoogleSubject(ctx, "google-subject")
	if err != nil {
		t.Fatal(err)
	}

	in.NewPassword = "Shopper12345"
	send("/auth/google-password", access, in, 200)
	if added, err := store.Users().AddRefresh(ctx, staleSession, refreshRecord{TokenHash: "revoked-session-fixture"}); err != nil || added {
		t.Fatalf("password change must prevent a revoked session from issuing another token: %t, %v", added, err)
	}
	send("/auth/login", "", authInput{Email: "shopper@example.com", Password: in.NewPassword}, 200)

	const email = "existing@example.com"
	const password = "Existing123"
	original := send("/auth/register", "", authInput{Email: email, Password: password}, 201)["user"].(map[string]any)
	link := googleCredential{IDToken: sign(jwt.MapClaims{"email": email, "sub": "other-subject"}), Nonce: in.Nonce}
	send("/auth/google", "", link, 409)
	link.Password = "wrong password"
	send("/auth/google", "", link, 401)
	link.Password = password
	linked := send("/auth/google", "", link, 200)["user"].(map[string]any)
	if linked["id"] != original["id"] || linked["hasPassword"] != true {
		t.Fatal("Google linking must preserve the customer account and its password")
	}
	hash, _ := service.NewAuth(cfg.JWTSecret, 4).HashPassword(password)
	if err := store.Users().CreateLocal(ctx, user{ID: bson.NewObjectID(), Email: "staff@example.com", PasswordHash: hash, Status: "active", Roles: []string{"attendant"}}); err != nil {
		t.Fatal(err)
	}
	link.IDToken = sign(jwt.MapClaims{"email": "staff@example.com", "sub": "staff-subject"})
	send("/auth/google", "", link, 403)
}
