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
	for _, entry := range [][2]string{{"users", "email"}, {"products", "slug"}, {"orders", "reference"}, {"categories", "slug"}, {"brands", "slug"}, {"collections", "slug"}, {"subscribers", "email"}} {
		if err := unique(entry[0], entry[1]); err != nil {
			return err
		}
	}
	var err error
	models := map[string][]mongo.IndexModel{
		"users": {{Keys: bson.D{{Key: "googleSubject", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)}},
		"products": {
			{Keys: bson.D{{Key: "variants.sku", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)},
			// The admin lists all statuses by default. Storefront queries pin status to active.
			{Keys: bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
			{Keys: bson.D{{Key: "category", Value: 1}, {Key: "status", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "brandSlug", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
			{Keys: bson.D{{Key: "inStock", Value: 1}, {Key: "status", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "tags", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}, Options: options.Index().SetPartialFilterExpression(bson.M{"tags": bson.M{"$exists": true}})},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "isOnSale", Value: 1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}, Options: options.Index().SetPartialFilterExpression(bson.M{"isOnSale": true})},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "isFeatured", Value: -1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "minPrice", Value: 1}, {Key: "_id", Value: 1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "category", Value: 1}, {Key: "minPrice", Value: 1}, {Key: "_id", Value: 1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "ratingAverage", Value: -1}, {Key: "reviewCount", Value: -1}, {Key: "_id", Value: -1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "stats.unitsSold", Value: -1}, {Key: "_id", Value: -1}}},
		},
		"categories":    {{Keys: bson.D{{Key: "parent", Value: 1}, {Key: "isActive", Value: 1}, {Key: "_id", Value: 1}}}},
		"routine_chats": {{Keys: bson.D{{Key: "owner", Value: 1}, {Key: "updatedAt", Value: -1}, {Key: "_id", Value: -1}}}},
		"orders": {{Keys: bson.D{{Key: "user", Value: 1}, {Key: "createdAt", Value: -1}}}, {Keys: bson.D{{Key: "status", Value: 1}, {Key: "createdAt", Value: -1}}}, {Keys: bson.D{{Key: "user", Value: 1}, {Key: "checkoutKey", Value: 1}}, Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"checkoutKey": bson.M{"$type": "string"}})}, {Keys: bson.D{{Key: "payment.providerRef", Value: 1}}},
			// Shop receipts open by token; sales reports read by the day paid; a
			// till M-Pesa code is checked against earlier sales.
			{Keys: bson.D{{Key: "receiptToken", Value: 1}}, Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"receiptToken": bson.M{"$type": "string"}})},
			{Keys: bson.D{{Key: "payment.paidAt", Value: -1}}},
			{Keys: bson.D{{Key: "updatedAt", Value: -1}}},
			{Keys: bson.D{{Key: "payment.receipt", Value: 1}}}},
		// The unique key makes each stock movement apply at most once.
		"stock_deliveries":    {{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(true)}, {Keys: bson.D{{Key: "receivedAt", Value: -1}}}, {Keys: bson.D{{Key: "lines.variant", Value: 1}, {Key: "receivedAt", Value: -1}}}},
		"stock_counts":        {{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(true)}, {Keys: bson.D{{Key: "countedAt", Value: -1}}}},
		"expenses":            {{Keys: bson.D{{Key: "date", Value: -1}, {Key: "createdAt", Value: -1}}}},
		"inventory_movements": {{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(true)}, {Keys: bson.D{{Key: "product", Value: 1}, {Key: "at", Value: -1}}}, {Keys: bson.D{{Key: "at", Value: -1}}}},
		"carts":               {{Keys: bson.D{{Key: "user", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)}, {Keys: bson.D{{Key: "token", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)}, {Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)}},
		// The unique keys make each event announced, and each message queued, once.
		"notifications": {{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "user", Value: 1}, {Key: "createdAt", Value: -1}}},
			{Keys: bson.D{{Key: "audience", Value: 1}, {Key: "createdAt", Value: -1}}},
			{Keys: bson.D{{Key: "createdAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(180 * 24 * 60 * 60)}},
		"notification_deliveries": {{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "nextAttemptAt", Value: 1}}},
			{Keys: bson.D{{Key: "user", Value: 1}}},
			{Keys: bson.D{{Key: "createdAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(90 * 24 * 60 * 60)}},
		"stock_alerts": {{Keys: bson.D{{Key: "user", Value: 1}, {Key: "variant", Value: 1}}, Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"status": "waiting"})},
			{Keys: bson.D{{Key: "product", Value: 1}, {Key: "status", Value: 1}, {Key: "createdAt", Value: 1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "variant", Value: 1}}}},
		"banners":     {{Keys: bson.D{{Key: "placement", Value: 1}, {Key: "position", Value: 1}}}},
		"subscribers": {{Keys: bson.D{{Key: "unsubscribeToken", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)}, {Keys: bson.D{{Key: "isActive", Value: 1}, {Key: "subscribedAt", Value: -1}}}},
		"reviews":     {{Keys: bson.D{{Key: "status", Value: 1}, {Key: "createdAt", Value: -1}}}, {Keys: bson.D{{Key: "product", Value: 1}, {Key: "status", Value: 1}, {Key: "createdAt", Value: -1}}}, {Keys: bson.D{{Key: "product", Value: 1}, {Key: "status", Value: 1}, {Key: "helpfulScore", Value: -1}}}, {Keys: bson.D{{Key: "product", Value: 1}, {Key: "user", Value: 1}}, Options: options.Index().SetUnique(true)}},
	}
	for name, indexes := range models {
		if _, err = s.Collection(name).Indexes().CreateMany(ctx, indexes); err != nil {
			return err
		}
	}
	return nil
}
