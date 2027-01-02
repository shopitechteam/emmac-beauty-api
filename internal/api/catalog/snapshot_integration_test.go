package catalog

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The snapshot must show every write at once, including writes that do not
// touch updatedAt, and must not download again when nothing changed.
func TestStockSnapshot(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(ctx)
	db := client.Database("emmac_snapshot_test_" + bson.NewObjectID().Hex())
	defer db.Drop(ctx)
	products := db.Collection("products")
	snap := stockSnapshot()
	stock := func() map[string]int {
		t.Helper()
		rows, err := snap.all(ctx, products)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, p := range rows {
			out[p.Name] = p.Variants[0].Stock
		}
		return out
	}
	if got := stock(); len(got) != 0 {
		t.Fatalf("empty shop: %v", got)
	}
	ids := make([]bson.ObjectID, 150) // more than one default batch
	for i := range ids {
		ids[i] = bson.NewObjectID()
		name := "p" + ids[i].Hex()
		if _, err := products.InsertOne(ctx, bson.M{"_id": ids[i], "name": name, "status": "active", "updatedAt": time.Now(), "variants": bson.A{bson.M{"_id": bson.NewObjectID(), "stock": i}}}); err != nil {
			t.Fatal(err)
		}
	}
	name := func(i int) string { return "p" + ids[i].Hex() }
	if got := stock(); len(got) != 150 || got[name(149)] != 149 {
		t.Fatalf("first load: %d products", len(got))
	}
	want, err := snap.current(ctx, products)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.held(want); !ok {
		t.Fatal("nothing changed, but the snapshot would download again")
	}
	change := func(i int, update bson.M) {
		t.Helper()
		if _, err := products.UpdateByID(ctx, ids[i], update); err != nil {
			t.Fatal(err)
		}
	}
	change(3, bson.M{"$inc": bson.M{"variants.0.stock": -1}})
	if got := stock(); got[name(3)] != 2 || len(got) != 150 {
		t.Fatalf("stock change not seen: %d", got[name(3)])
	}
	change(4, bson.M{"$set": bson.M{"status": "archived"}})
	if _, err := products.DeleteOne(ctx, bson.M{"_id": ids[5]}); err != nil {
		t.Fatal(err)
	}
	if got := stock(); len(got) != 148 {
		t.Fatalf("archived and deleted products: %d left", len(got))
	}
	// Requests reading while stock moves must each end on the final numbers.
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_, _ = products.UpdateByID(ctx, ids[10+i], bson.M{"$inc": bson.M{"variants.0.stock": 1000}})
			if _, err := snap.all(ctx, products); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got := stock()
	for i := range 20 {
		if got[name(10+i)] != 1010+i {
			t.Fatalf("product %d: %d", 10+i, got[name(10+i)])
		}
	}
}
