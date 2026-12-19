package orders

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Each line carries its own marker on the product. Retrying after a process
// interruption cannot increment the same variant's stock twice.
func (a *Handler) finishRestock(ctx context.Context, o Order) error {
	if err := a.inventory.RestoreOrder(ctx, stockLines(o.Items)); err != nil {
		return err
	}
	res, err := a.collection("orders").UpdateOne(ctx, bson.M{"_id": o.ID, "stockCommitted": true}, bson.M{"$set": bson.M{"stockCommitted": false}})
	if err != nil {
		return err
	}
	if res.ModifiedCount > 0 {
		a.recordSale(ctx, o.Items, true)
	}
	return nil
}

// A cancellation can be persisted before all product writes finish. This
// completes those writes when the API starts again.
func (a *Handler) ReconcilePendingRestocks(ctx context.Context) error {
	cur, err := a.collection("orders").Find(ctx, bson.M{"status": "cancelled", "stockCommitted": true})
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var o Order
		if err := cur.Decode(&o); err != nil {
			return err
		}
		if err := a.finishRestock(ctx, o); err != nil {
			return err
		}
	}
	return cur.Err()
}
