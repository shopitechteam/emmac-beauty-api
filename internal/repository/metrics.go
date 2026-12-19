package repository

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type Metrics struct{ store *Store }

func (s *Store) Metrics() Metrics { return Metrics{store: s} }

func (r Metrics) RecordSale(ctx context.Context, productID bson.ObjectID, quantity, revenue, multiplier int) error {
	_, err := r.store.Collection("products").UpdateByID(ctx, productID, bson.M{"$inc": bson.M{"stats.unitsSold": multiplier * quantity, "stats.orderCount": multiplier, "stats.revenue": multiplier * revenue}})
	return err
}
