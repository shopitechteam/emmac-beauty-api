package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var (
	ErrInsufficientStock = errors.New("insufficient stock")
	ErrMissingVariant    = errors.New("product variant not found")
)

// A variant's stock field is what can still be sold. Reserved counts units in
// orders that are placed but not yet shipped. On hand is the two together.
type VariantState struct {
	ID          bson.ObjectID `bson:"_id"`
	SKU         string        `bson:"sku"`
	Stock       int           `bson:"stock"`
	Reserved    int           `bson:"reserved"`
	IsActive    bool          `bson:"isActive"`
	IsOnRequest bool          `bson:"isOnRequest"`
}

// Movement is one entry in the stock ledger. It is written in the same
// transaction as the change it records, and its unique key makes a retried
// change (a repeated callback, a replay after a crash) apply at most once.
type Movement struct {
	ID        bson.ObjectID `bson:"_id" json:"id"`
	Key       string        `bson:"key" json:"-"`
	Type      string        `bson:"type" json:"type"` // reserve, release, fulfil, return, adjust, opening, removed
	Product   bson.ObjectID `bson:"product" json:"productId"`
	Variant   bson.ObjectID `bson:"variant" json:"variantId"`
	SKU       string        `bson:"sku" json:"sku"`
	Available int           `bson:"available" json:"available"` // change to what can be sold
	Reserved  int           `bson:"reserved" json:"reserved"`   // change to units held by open orders
	OnHand    int           `bson:"onHand" json:"onHand"`       // change to units physically in stock
	// Balances after the movement.
	AvailableAfter int           `bson:"availableAfter" json:"availableAfter"`
	ReservedAfter  int           `bson:"reservedAfter" json:"reservedAfter"`
	OnHandAfter    int           `bson:"onHandAfter" json:"onHandAfter"`
	Order          bson.ObjectID `bson:"order,omitempty" json:"orderId,omitempty"`
	OrderLine      bson.ObjectID `bson:"orderLine,omitempty" json:"-"`
	Reason         string        `bson:"reason,omitempty" json:"reason,omitempty"`
	Note           string        `bson:"note,omitempty" json:"note,omitempty"`
	By             bson.ObjectID `bson:"by,omitempty" json:"by,omitempty"`
	At             time.Time     `bson:"at" json:"at"`
}

type Inventory struct{ store *Store }

func (s *Store) Inventory() Inventory { return Inventory{store: s} }

func (r Inventory) products() *mongo.Collection  { return r.store.Collection("products") }
func (r Inventory) movements() *mongo.Collection { return r.store.Collection("inventory_movements") }

// Transaction runs fn in a transaction. Two writers racing to record the same
// movement both pass their key check; the loser fails on the unique index, so
// fn runs again and now finds the key.
func (r Inventory) Transaction(ctx context.Context, fn func(ctx context.Context) error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = r.store.WithTransaction(ctx, fn); !mongo.IsDuplicateKeyError(err) {
			return err
		}
	}
	return err
}

func (r Inventory) Variants(ctx context.Context, productID bson.ObjectID) ([]VariantState, error) {
	var product struct {
		Variants []VariantState `bson:"variants"`
	}
	err := r.products().FindOne(ctx, bson.M{"_id": productID}).Decode(&product)
	if err != nil {
		return nil, err
	}
	return product.Variants, nil
}

// RecordedKeys reports which of keys already have a movement.
func (r Inventory) RecordedKeys(ctx context.Context, keys []string) (map[string]bool, error) {
	done := map[string]bool{}
	if len(keys) == 0 {
		return done, nil
	}
	cur, err := r.movements().Find(ctx, bson.M{"key": bson.M{"$in": keys}}, options.Find().SetProjection(bson.M{"key": 1}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var row struct {
			Key string `bson:"key"`
		}
		if err := cur.Decode(&row); err != nil {
			return nil, err
		}
		done[row.Key] = true
	}
	return done, cur.Err()
}

// Move applies m to its variant and records it. Call it inside Transaction:
// the read and both writes must commit together. Available can never go below
// zero. Reserved is clamped at zero instead, so releasing an order whose
// reservation predates the ledger cannot fail; m.Note says when it was.
func (r Inventory) Move(ctx context.Context, m *Movement) error {
	variants, err := r.Variants(ctx, m.Product)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ErrMissingVariant
	}
	if err != nil {
		return err
	}
	var current *VariantState
	for i := range variants {
		if variants[i].ID == m.Variant {
			current = &variants[i]
		}
	}
	if current == nil {
		return ErrMissingVariant
	}
	if current.Stock+m.Available < 0 {
		return ErrInsufficientStock
	}
	if short := -(current.Reserved + m.Reserved); short > 0 {
		m.Reserved += short
		m.Note = fmt.Sprintf("Reserved count was %d short; clamped at zero", short)
	}
	res, err := r.products().UpdateOne(ctx, bson.M{"_id": m.Product, "variants._id": m.Variant}, bson.M{"$inc": bson.M{"variants.$.stock": m.Available, "variants.$.reserved": m.Reserved}})
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrMissingVariant
	}
	m.SKU = current.SKU
	m.OnHand = m.Available + m.Reserved
	m.AvailableAfter = current.Stock + m.Available
	m.ReservedAfter = current.Reserved + m.Reserved
	m.OnHandAfter = m.AvailableAfter + m.ReservedAfter
	return r.Record(ctx, m)
}

// Record writes a movement whose change was made by the caller in the same
// transaction, such as the opening stock of a new product.
func (r Inventory) Record(ctx context.Context, m *Movement) error {
	if m.ID.IsZero() {
		m.ID = bson.NewObjectID()
	}
	if m.At.IsZero() {
		m.At = time.Now().UTC()
	}
	_, err := r.movements().InsertOne(ctx, m)
	return err
}

// Movements lists a product's ledger, newest first.
func (r Inventory) Movements(ctx context.Context, productID, variantID bson.ObjectID, skip, limit int64) ([]Movement, int64, error) {
	filter := bson.M{"product": productID}
	if !variantID.IsZero() {
		filter["variant"] = variantID
	}
	total, err := r.movements().CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	cur, err := r.movements().Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "at", Value: -1}, {Key: "_id", Value: -1}}).SetSkip(skip).SetLimit(limit))
	if err != nil {
		return nil, 0, err
	}
	out := []Movement{}
	return out, total, cur.All(ctx, &out)
}

func (r Inventory) SetAvailability(ctx context.Context, productID bson.ObjectID, available bool) error {
	_, err := r.products().UpdateByID(ctx, productID, bson.M{"$set": bson.M{"inStock": available}})
	return err
}

func IsMissingProduct(err error) bool { return errors.Is(err, mongo.ErrNoDocuments) }
