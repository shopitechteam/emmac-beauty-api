package orders

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// finishRestock returns a cancelled order's reserved stock to sale. Each line
// is released through the stock ledger, so retrying after an interruption
// cannot return the same units twice.
func (a *Handler) finishRestock(ctx context.Context, o Order) error {
	reason := o.CancellationReason
	if reason == "" {
		reason = "Order cancelled"
	}
	if err := a.inventory.Release(ctx, o.ID, stockLines(o.Items), reason); err != nil {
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

// finishFulfilment takes a shipped order's reserved units out of stock on hand.
func (a *Handler) finishFulfilment(ctx context.Context, o Order) error {
	if err := a.inventory.Fulfil(ctx, o.ID, stockLines(o.Items)); err != nil {
		return err
	}
	_, err := a.collection("orders").UpdateOne(ctx, bson.M{"_id": o.ID}, bson.M{"$set": bson.M{"stockFulfilled": true}})
	return err
}

// A status change is saved before its stock step runs. This finishes stock
// steps that an interruption left undone: releases for cancelled orders and
// fulfilments for shipped ones.
func (a *Handler) ReconcilePendingRestocks(ctx context.Context) error {
	pending := []struct {
		filter bson.M
		finish func(context.Context, Order) error
	}{
		{bson.M{"status": "cancelled", "stockCommitted": true}, a.finishRestock},
		{bson.M{"status": bson.M{"$in": bson.A{"shipped", "delivered"}}, "stockCommitted": true, "stockFulfilled": bson.M{"$ne": true}}, a.finishFulfilment},
	}
	// Returns staff chose to restock whose units are not back on sale yet.
	cur, err := a.collection("orders").Find(ctx, bson.M{"returns": bson.M{"$elemMatch": bson.M{"restock": true, "restocked": false}}})
	if err != nil {
		return err
	}
	var returned []Order
	if err := cur.All(ctx, &returned); err != nil {
		return err
	}
	for _, o := range returned {
		for _, ret := range o.Returns {
			if err := a.finishReturn(ctx, o, ret); err != nil {
				return err
			}
		}
	}
	for _, step := range pending {
		cur, err := a.collection("orders").Find(ctx, step.filter)
		if err != nil {
			return err
		}
		var orders []Order
		if err := cur.All(ctx, &orders); err != nil {
			return err
		}
		for _, o := range orders {
			if err := step.finish(ctx, o); err != nil {
				return err
			}
		}
	}
	return nil
}
