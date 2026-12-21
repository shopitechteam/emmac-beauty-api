package orders

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// stockedProduct is the part of a catalogue product a sale needs: what it is,
// what it sells for, what it cost, and what is in stock.
type stockedProduct struct {
	ID       bson.ObjectID    `bson:"_id"`
	Name     string           `bson:"name"`
	Slug     string           `bson:"slug"`
	Brand    string           `bson:"brand"`
	Status   string           `bson:"status"`
	Variants []stockedVariant `bson:"variants"`
}

type stockedVariant struct {
	ID         bson.ObjectID `bson:"_id"`
	SKU        string        `bson:"sku"`
	Attributes []bson.M      `bson:"attributes"`
	Price      int           `bson:"price"`
	CostPrice  int           `bson:"costPrice"`
	Stock      int           `bson:"stock"`
	IsActive   bool          `bson:"isActive"`
	ImageKeys  []string      `bson:"imageKeys"`
}

func (v stockedVariant) label() string {
	parts := []string{}
	for _, a := range v.Attributes {
		if part := strings.TrimSpace(stringOf(a["value"]) + " " + stringOf(a["unit"])); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " / ")
}

// loadProducts reads the given products, keyed by id.
func (a *Handler) loadProducts(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]stockedProduct, error) {
	cur, err := a.collection("products").Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, options.Find().SetProjection(bson.M{"name": 1, "slug": 1, "brand": 1, "status": 1, "variants": 1}))
	if err != nil {
		return nil, err
	}
	var rows []stockedProduct
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := make(map[bson.ObjectID]stockedProduct, len(rows))
	for _, p := range rows {
		out[p.ID] = p
	}
	return out, nil
}

func (p stockedProduct) variant(id bson.ObjectID) (stockedVariant, bool) {
	for _, v := range p.Variants {
		if v.ID == id {
			return v, true
		}
	}
	return stockedVariant{}, false
}

// snapshotCosts copies each line's current buying price onto it, so profit
// stays right after the buying price changes.
func (a *Handler) snapshotCosts(ctx context.Context, items []orderItem) error {
	ids := []bson.ObjectID{}
	for _, item := range items {
		ids = append(ids, item.Product)
	}
	products, err := a.loadProducts(ctx, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if v, ok := products[items[i].Product].variant(items[i].Variant); ok {
			items[i].UnitCost = v.CostPrice
		}
	}
	return nil
}
