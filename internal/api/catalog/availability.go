package catalog

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func (a *Handler) refreshAvailability(ctx context.Context, id bson.ObjectID) error {
	return a.inventory.RefreshAvailability(ctx, id)
}

// waitingCustomers counts, by variant, who asked to be told when it is back.
func (a *Handler) waitingCustomers(ctx context.Context) (map[bson.ObjectID]int, error) {
	cur, err := a.collection("stock_alerts").Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"status": "waiting"}}},
		{{Key: "$group", Value: bson.M{"_id": "$variant", "waiting": bson.M{"$sum": 1}}}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID      bson.ObjectID `bson:"_id"`
		Waiting int           `bson:"waiting"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]int{}
	for _, row := range rows {
		out[row.ID] = row.Waiting
	}
	return out, nil
}
