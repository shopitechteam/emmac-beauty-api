package repository

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (s *Store) EnsureIndexes(ctx context.Context) error {
	unique := func(collection, field string) error {
		_, err := s.Collection(collection).Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: field, Value: 1}}, Options: options.Index().SetUnique(true)})
		return err
	}
	for _, entry := range [][2]string{{"users", "email"}, {"products", "slug"}, {"orders", "reference"}, {"categories", "slug"}, {"brands", "slug"}} {
		if err := unique(entry[0], entry[1]); err != nil {
			return err
		}
	}
	var err error
	models := map[string][]mongo.IndexModel{
		"products": {{Keys: bson.D{{Key: "variants.sku", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)}, {Keys: bson.D{{Key: "status", Value: 1}, {Key: "category", Value: 1}, {Key: "minPrice", Value: 1}}}},
		"orders":   {{Keys: bson.D{{Key: "user", Value: 1}, {Key: "createdAt", Value: -1}}}, {Keys: bson.D{{Key: "status", Value: 1}, {Key: "createdAt", Value: -1}}}, {Keys: bson.D{{Key: "user", Value: 1}, {Key: "checkoutKey", Value: 1}}, Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"checkoutKey": bson.M{"$type": "string"}})}, {Keys: bson.D{{Key: "payment.providerRef", Value: 1}}}},
		// The unique key makes each stock movement apply at most once.
		"inventory_movements": {{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(true)}, {Keys: bson.D{{Key: "product", Value: 1}, {Key: "at", Value: -1}}}},
		"carts":               {{Keys: bson.D{{Key: "user", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)}, {Keys: bson.D{{Key: "token", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)}, {Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)}},
		"reviews":             {{Keys: bson.D{{Key: "product", Value: 1}, {Key: "status", Value: 1}, {Key: "createdAt", Value: -1}}}, {Keys: bson.D{{Key: "product", Value: 1}, {Key: "status", Value: 1}, {Key: "helpfulScore", Value: -1}}}, {Keys: bson.D{{Key: "product", Value: 1}, {Key: "user", Value: 1}}, Options: options.Index().SetUnique(true)}},
	}
	for name, indexes := range models {
		if _, err = s.Collection(name).Indexes().CreateMany(ctx, indexes); err != nil {
			return err
		}
	}
	return nil
}
