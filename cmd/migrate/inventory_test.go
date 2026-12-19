package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMigrateInventory(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	store, err := repository.Open(ctx, uri, "emmac_ledger_test_"+time.Now().Format("150405000000"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	defer store.Drop(ctx)

	// Before the ledger: stock 5 is what is left after every order below took
	// its units; one cancelled line was restocked, marked on the product.
	pid, vid := bson.NewObjectID(), bson.NewObjectID()
	open, restocked, pendingRestock, shipped := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	if _, err := store.Collection("products").InsertOne(ctx, bson.M{"_id": pid, "slug": "legacy", "variants": bson.A{bson.M{"_id": vid, "sku": "LEG-1", "stock": 5, "isActive": true}}, "restockedOrderLines": bson.A{restocked.Hex()}}); err != nil {
		t.Fatal(err)
	}
	order := func(status string, line bson.ObjectID, qty int) bson.ObjectID {
		id := bson.NewObjectID()
		if _, err := store.Collection("orders").InsertOne(ctx, bson.M{"_id": id, "reference": "EM-" + id.Hex(), "status": status, "stockCommitted": true, "items": bson.A{bson.M{"_id": line, "product": pid, "variant": vid, "quantity": qty}}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	order("pending", open, 2)
	order("cancelled", restocked, 1)
	waiting := order("cancelled", pendingRestock, 1)
	shippedOrder := order("shipped", shipped, 3)

	for run := 0; run < 2; run++ {
		report, err := migrateInventory(ctx, store)
		if err != nil {
			t.Fatal(err)
		}
		if run == 0 && (report.Reserved != 2 || report.AlreadyRestocked != 1 || report.Fulfilled != 1) {
			t.Fatalf("first run: %+v", report)
		}
		if run == 1 && (report.Reserved != 0 || report.AlreadyRestocked != 0 || report.Fulfilled != 0) {
			t.Fatalf("a second run must change nothing: %+v", report)
		}
	}
	variant := func() repository.VariantState {
		variants, err := store.Inventory().Variants(ctx, pid)
		if err != nil {
			t.Fatal(err)
		}
		return variants[0]
	}
	// The open order (2) and the cancelled one awaiting restock (1) hold stock.
	if v := variant(); v.Stock != 5 || v.Reserved != 3 {
		t.Fatalf("after migration: stock %d reserved %d, want 5 and 3", v.Stock, v.Reserved)
	}
	var product bson.M
	if err := store.Collection("products").FindOne(ctx, bson.M{"_id": pid}).Decode(&product); err != nil || product["restockedOrderLines"] != nil {
		t.Fatalf("old markers must be gone: %v %v", product["restockedOrderLines"], err)
	}
	var o struct {
		StockFulfilled bool `bson:"stockFulfilled"`
	}
	if err := store.Collection("orders").FindOne(ctx, bson.M{"_id": shippedOrder}).Decode(&o); err != nil || !o.StockFulfilled {
		t.Fatalf("shipped order must be marked fulfilled: %v", err)
	}

	// Settling the migrated orders works like any other order, and the line
	// restocked before the ledger is not restocked again.
	inventory := service.NewInventory(store.Inventory())
	line := func(id bson.ObjectID, qty int) []service.StockLine {
		return []service.StockLine{{ID: id, ProductID: pid, VariantID: vid, Quantity: qty}}
	}
	if err := inventory.Release(ctx, waiting, line(pendingRestock, 1), "Order cancelled"); err != nil {
		t.Fatal(err)
	}
	if err := inventory.Release(ctx, bson.NewObjectID(), line(restocked, 1), "Order cancelled"); err != nil {
		t.Fatal(err)
	}
	if v := variant(); v.Stock != 6 || v.Reserved != 2 {
		t.Fatalf("after release: stock %d reserved %d, want 6 and 2", v.Stock, v.Reserved)
	}
}
