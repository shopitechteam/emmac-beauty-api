package repository

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type VariantState struct {
	ID          bson.ObjectID `bson:"_id"`
	Stock       int           `bson:"stock"`
	IsActive    bool          `bson:"isActive"`
	IsOnRequest bool          `bson:"isOnRequest"`
}

type Inventory struct{ store *Store }

func (s *Store) Inventory() Inventory { return Inventory{store: s} }

func (r Inventory) Variants(ctx context.Context, productID bson.ObjectID) ([]VariantState, error) {
	var product struct {
		Variants []VariantState `bson:"variants"`
	}
	err := r.store.Collection("products").FindOne(ctx, bson.M{"_id": productID}).Decode(&product)
	if err != nil {
		return nil, err
	}
	return product.Variants, nil
}

func (r Inventory) ChangeStock(ctx context.Context, productID, variantID bson.ObjectID, delta int, requireStock bool) (bool, error) {
	filter := bson.M{"_id": productID, "variants._id": variantID}
	if requireStock {
		filter = bson.M{"_id": productID, "variants": bson.M{"$elemMatch": bson.M{"_id": variantID, "stock": bson.M{"$gte": -delta}}}}
	}
	res, err := r.store.Collection("products").UpdateOne(ctx, filter, bson.M{"$inc": bson.M{"variants.$.stock": delta}})
	return err == nil && res.MatchedCount > 0, err
}

func (r Inventory) RestoreLine(ctx context.Context, productID, variantID bson.ObjectID, quantity int, marker string) (bool, error) {
	filter := bson.M{"_id": productID, "variants._id": variantID, "restockedOrderLines": bson.M{"$ne": marker}}
	update := bson.M{"$inc": bson.M{"variants.$.stock": quantity}, "$addToSet": bson.M{"restockedOrderLines": marker}}
	res, err := r.store.Collection("products").UpdateOne(ctx, filter, update)
	return err == nil && res.ModifiedCount > 0, err
}

func (r Inventory) SetAvailability(ctx context.Context, productID bson.ObjectID, available bool) error {
	_, err := r.store.Collection("products").UpdateByID(ctx, productID, bson.M{"$set": bson.M{"inStock": available}})
	return err
}

func IsMissingProduct(err error) bool { return errors.Is(err, mongo.ErrNoDocuments) }
