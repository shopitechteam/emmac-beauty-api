package catalog

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func (a *Handler) refreshAvailability(ctx context.Context, id bson.ObjectID) error {
	return a.inventory.RefreshAvailability(ctx, id)
}
