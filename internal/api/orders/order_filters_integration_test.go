package orders_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestShopperOrderFilters(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	cfg := config.Config{Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_order_filter_test_" + time.Now().Format("150405000000"), JWTSecret: strings.Repeat("s", 32), AccessTTL: time.Hour, RefreshTTL: time.Hour, BcryptCost: 4}
	a, err := api.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	store, err := repository.Open(ctx, uri, cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	defer store.Drop(ctx)
	router := a.Router()
	req := httptest.NewRequest("POST", "/api/v1/auth/register", strings.NewReader(`{"email":"filters@example.com","password":"Password123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var account struct {
		Data struct {
			User   struct{ ID string }
			Tokens struct{ AccessToken string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &account); err != nil || rec.Code != 201 {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	me, err := bson.ObjectIDFromHex(account.Data.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	order := func(ref, status, payment string, user bson.ObjectID) bson.M {
		return bson.M{"_id": bson.NewObjectID(), "reference": ref, "user": user, "status": status, "payment": bson.M{"method": "mpesa", "status": payment}, "idempotencyKey": ref, "createdAt": time.Now(),
			"delivery": bson.M{"shipment": bson.M{"trackingNumber": "TRK-" + ref}}}
	}
	if _, err := store.Collection("orders").InsertMany(ctx, []any{
		order("A", "pending", "pending", me), order("B", "processing", "paid", me), order("C", "delivered", "paid", me),
		order("D", "cancelled", "failed", me), order("E", "cancelled", "paid", me), order("F", "delivered", "failed", bson.NewObjectID()),
	}); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"": "ABCDE", "status=pending,processing": "AB", "status=delivered": "C", "status=cancelled": "DE", "paymentStatus=failed": "D", "status=shipped": ""} {
		req := httptest.NewRequest("GET", "/api/v1/orders?"+query, nil)
		req.Header.Set("Authorization", "Bearer "+account.Data.Tokens.AccessToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var list struct {
			Data struct {
				Items []struct{ Reference, TrackingNumber string }
				Meta  struct{ Total int }
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != 200 {
			t.Fatalf("%q: %d %s", query, rec.Code, rec.Body)
		}
		if len(list.Data.Items) != len(want) || list.Data.Meta.Total != len(want) {
			t.Fatalf("%q: want %s, got %s", query, want, rec.Body)
		}
		for _, item := range list.Data.Items {
			if !strings.Contains(want, item.Reference) || item.TrackingNumber != "TRK-"+item.Reference {
				t.Fatalf("%q: unexpected %+v", query, item)
			}
		}
	}
}
