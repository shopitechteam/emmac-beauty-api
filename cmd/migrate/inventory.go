package main

import (
	"context"
	"log/slog"

	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type ledgerOrder struct {
	ID             bson.ObjectID `bson:"_id"`
	Status         string        `bson:"status"`
	StockFulfilled bool          `bson:"stockFulfilled"`
	Items          []struct {
		ID       bson.ObjectID `bson:"_id"`
		Product  bson.ObjectID `bson:"product"`
		Variant  bson.ObjectID `bson:"variant"`
		Quantity int           `bson:"quantity"`
	} `bson:"items"`
}

type inventoryReport struct {
	Reserved, AlreadyRestocked, Fulfilled, Skipped int
}

// migrateInventory moves orders placed before the stock ledger onto it.
// Those orders took units from stock without counting them as reserved:
//
//   - an open order (or a cancelled one not restocked yet) gets its units
//     counted as reserved, with a reserve movement, so on hand is right and a
//     later release or shipment settles it like any other order;
//   - a line already restocked under the old per-product markers gets reserve
//     and release movements that change nothing, so it is never restocked again;
//   - a shipped or delivered order is marked fulfilled: its units already left.
//
// It can run again safely: each line is keyed exactly as the API keys it.
func migrateInventory(ctx context.Context, store *repository.Store) (inventoryReport, error) {
	var report inventoryReport
	products, orders, inventory := store.Collection("products"), store.Collection("orders"), store.Inventory()
	if _, err := products.UpdateMany(ctx, bson.M{"variants": bson.M{"$elemMatch": bson.M{"reserved": bson.M{"$exists": false}}}},
		bson.M{"$set": bson.M{"variants.$[v].reserved": 0}},
		options.UpdateMany().SetArrayFilters([]any{bson.M{"v.reserved": bson.M{"$exists": false}}})); err != nil {
		return report, err
	}
	cur, err := orders.Find(ctx, bson.M{"stockCommitted": true})
	if err != nil {
		return report, err
	}
	var open []ledgerOrder
	if err := cur.All(ctx, &open); err != nil {
		return report, err
	}
	for _, o := range open {
		keys := []string{}
		for _, line := range o.Items {
			keys = append(keys, "reserve:"+line.ID.Hex())
		}
		ledgered, err := inventory.RecordedKeys(ctx, keys)
		if err != nil {
			return report, err
		}
		if o.Status == "shipped" || o.Status == "delivered" {
			// Shipped under the old rules, before any reservation existed.
			if len(ledgered) == 0 && !o.StockFulfilled {
				if _, err := orders.UpdateByID(ctx, o.ID, bson.M{"$set": bson.M{"stockFulfilled": true}}); err != nil {
					return report, err
				}
				report.Fulfilled++
			}
			continue
		}
		for _, line := range o.Items {
			if ledgered["reserve:"+line.ID.Hex()] {
				continue
			}
			var product struct {
				Variants  []repository.VariantState `bson:"variants"`
				Restocked []string                  `bson:"restockedOrderLines"`
			}
			if err := products.FindOne(ctx, bson.M{"_id": line.Product}).Decode(&product); repository.IsMissingProduct(err) {
				report.Skipped++
				continue
			} else if err != nil {
				return report, err
			}
			var variant *repository.VariantState
			for i := range product.Variants {
				if product.Variants[i].ID == line.Variant {
					variant = &product.Variants[i]
				}
			}
			if variant == nil || variant.IsOnRequest {
				report.Skipped++ // Never took stock, or nothing left to count it against.
				continue
			}
			restocked := false
			for _, marker := range product.Restocked {
				restocked = restocked || marker == line.ID.Hex()
			}
			note := "Backfilled for an order placed before the stock ledger"
			err := inventory.Transaction(ctx, func(ctx context.Context) error {
				if restocked {
					for _, step := range []string{"reserve", "release"} {
						m := repository.Movement{Key: step + ":" + line.ID.Hex(), Type: step, Product: line.Product, Variant: line.Variant, SKU: variant.SKU, AvailableAfter: variant.Stock, ReservedAfter: variant.Reserved, OnHandAfter: variant.Stock + variant.Reserved, Order: o.ID, OrderLine: line.ID, Note: note + "; already restocked"}
						if err := inventory.Record(ctx, &m); err != nil {
							return err
						}
					}
					return nil
				}
				// The units already left available stock; count them as reserved.
				m := repository.Movement{Key: "reserve:" + line.ID.Hex(), Type: "reserve", Product: line.Product, Variant: line.Variant, Reserved: line.Quantity, Order: o.ID, OrderLine: line.ID, Reason: "Order placed", Note: note}
				return inventory.Move(ctx, &m)
			})
			if err != nil {
				return report, err
			}
			if restocked {
				report.AlreadyRestocked++
			} else {
				report.Reserved++
			}
		}
	}
	if _, err := products.UpdateMany(ctx, bson.M{"restockedOrderLines": bson.M{"$exists": true}}, bson.M{"$unset": bson.M{"restockedOrderLines": ""}}); err != nil {
		return report, err
	}
	slog.Info("inventory ledger migration complete", "linesReserved", report.Reserved, "linesAlreadyRestocked", report.AlreadyRestocked, "ordersMarkedFulfilled", report.Fulfilled, "linesSkipped", report.Skipped)
	return report, nil
}
