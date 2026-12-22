package service

import (
	"context"
	"errors"
	"log/slog"

	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	ErrInsufficientStock = repository.ErrInsufficientStock
	ErrMissingVariant    = repository.ErrMissingVariant
)

// StockLine is one order line as inventory sees it.
type StockLine struct {
	ID        bson.ObjectID
	ProductID bson.ObjectID
	VariantID bson.ObjectID
	Quantity  int
	OnRequest bool
}

// Inventory keeps each variant's counts and its ledger in step:
//
//	available (stock)  what shoppers can still buy
//	reserved           units in orders placed but not yet shipped
//	on hand            available + reserved: what is on the shelf
//
// An order reserves stock when it is placed, releases it when cancelled or
// unpaid, and fulfils it when shipped. Each step for each order line is one
// ledger movement with a unique key, so it applies at most once however often
// it is retried. A cart holds no stock.
type Inventory struct{ repo repository.Inventory }

func NewInventory(repo repository.Inventory) Inventory { return Inventory{repo: repo} }

func lineKey(step string, line StockLine) string { return step + ":" + line.ID.Hex() }

// Reserve takes stock for every line of an order, or for none: if one line is
// short, nothing is reserved and ErrInsufficientStock is returned.
func (s Inventory) Reserve(ctx context.Context, orderID bson.ObjectID, lines []StockLine) error {
	err := s.repo.Transaction(ctx, func(ctx context.Context) error {
		keys := []string{}
		for _, line := range lines {
			keys = append(keys, lineKey("reserve", line))
		}
		done, err := s.repo.RecordedKeys(ctx, keys)
		if err != nil {
			return err
		}
		for _, line := range lines {
			if line.OnRequest || done[lineKey("reserve", line)] {
				continue
			}
			m := repository.Movement{Key: lineKey("reserve", line), Type: "reserve", Product: line.ProductID, Variant: line.VariantID, Available: -line.Quantity, Reserved: line.Quantity, Order: orderID, OrderLine: line.ID, Reason: "Order placed"}
			if err := s.repo.Move(ctx, &m); err != nil {
				if errors.Is(err, ErrMissingVariant) {
					return ErrInsufficientStock
				}
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.refresh(ctx, lines)
	}
	return err
}

// Release returns an unshipped order's reserved stock to sale.
func (s Inventory) Release(ctx context.Context, orderID bson.ObjectID, lines []StockLine, reason string) error {
	return s.settle(ctx, "release", orderID, lines, reason)
}

// Fulfil takes a shipped order's reserved units out of stock on hand.
func (s Inventory) Fulfil(ctx context.Context, orderID bson.ObjectID, lines []StockLine) error {
	return s.settle(ctx, "fulfil", orderID, lines, "Order shipped")
}

// settle releases or fulfils each line that was reserved and is not settled
// yet. Lines never reserved (made to order) are skipped; so is a line whose
// product was deleted, as there is nothing to return the stock to.
func (s Inventory) settle(ctx context.Context, step string, orderID bson.ObjectID, lines []StockLine, reason string) error {
	err := s.repo.Transaction(ctx, func(ctx context.Context) error {
		keys := []string{}
		for _, line := range lines {
			keys = append(keys, lineKey("reserve", line), lineKey("release", line), lineKey("fulfil", line))
		}
		done, err := s.repo.RecordedKeys(ctx, keys)
		if err != nil {
			return err
		}
		for _, line := range lines {
			if !done[lineKey("reserve", line)] || done[lineKey("release", line)] || done[lineKey("fulfil", line)] {
				continue
			}
			m := repository.Movement{Key: lineKey(step, line), Type: step, Product: line.ProductID, Variant: line.VariantID, Reserved: -line.Quantity, Order: orderID, OrderLine: line.ID, Reason: reason}
			if step == "release" {
				m.Available = line.Quantity
			}
			err := s.repo.Move(ctx, &m)
			if errors.Is(err, ErrMissingVariant) {
				slog.Warn("stock not "+step+"d: product or variant was deleted", "product", line.ProductID.Hex(), "variant", line.VariantID.Hex())
				continue
			}
			if err != nil {
				return err
			}
			if m.Note != "" {
				slog.Warn("reserved stock was short", "product", line.ProductID.Hex(), "variant", line.VariantID.Hex(), "note", m.Note)
			}
		}
		return nil
	})
	if err == nil {
		s.refresh(ctx, lines)
	}
	return err
}

// Restock puts returned units back on sale. Each line is keyed by its return,
// so replaying a return adds its units once; a line whose product or variant
// was deleted is skipped.
func (s Inventory) Restock(ctx context.Context, orderID, returnID bson.ObjectID, lines []StockLine, reason string) error {
	err := s.repo.Transaction(ctx, func(ctx context.Context) error {
		key := func(line StockLine) string { return "return:" + returnID.Hex() + ":" + line.ID.Hex() }
		keys := []string{}
		for _, line := range lines {
			keys = append(keys, key(line))
		}
		done, err := s.repo.RecordedKeys(ctx, keys)
		if err != nil {
			return err
		}
		for _, line := range lines {
			if done[key(line)] || line.Quantity <= 0 {
				continue
			}
			m := repository.Movement{Key: key(line), Type: "return", Product: line.ProductID, Variant: line.VariantID, Available: line.Quantity, Order: orderID, OrderLine: line.ID, Reason: reason}
			if err := s.repo.Move(ctx, &m); errors.Is(err, ErrMissingVariant) {
				slog.Warn("returned stock not restocked: product or variant was deleted", "product", line.ProductID.Hex(), "variant", line.VariantID.Hex())
			} else if err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.refresh(ctx, lines)
	}
	return err
}

// Adjust changes what is on the shelf: a delivery received, a damaged or
// miscounted unit. key makes a resubmitted adjustment apply once.
func (s Inventory) Adjust(ctx context.Context, key string, productID, variantID bson.ObjectID, delta int, reason string, by bson.ObjectID) (repository.Movement, error) {
	var m repository.Movement
	err := s.repo.Transaction(ctx, func(ctx context.Context) error {
		done, err := s.repo.RecordedKeys(ctx, []string{"adjust:" + key})
		if err != nil || done["adjust:"+key] {
			return err
		}
		m = repository.Movement{Key: "adjust:" + key, Type: "adjust", Product: productID, Variant: variantID, Available: delta, Reason: reason, By: by}
		return s.repo.Move(ctx, &m)
	})
	if err == nil {
		s.refresh(ctx, []StockLine{{ProductID: productID}})
	}
	return m, err
}

func (s Inventory) refresh(ctx context.Context, lines []StockLine) {
	seen := map[bson.ObjectID]bool{}
	for _, line := range lines {
		if seen[line.ProductID] {
			continue
		}
		seen[line.ProductID] = true
		if err := s.RefreshAvailability(ctx, line.ProductID); err != nil && !repository.IsMissingProduct(err) {
			slog.Warn("availability refresh failed", "product", line.ProductID.Hex(), "error", err)
		}
	}
}

func (s Inventory) RefreshAvailability(ctx context.Context, productID bson.ObjectID) error {
	variants, err := s.repo.Variants(ctx, productID)
	if err != nil {
		return err
	}
	available := false
	for _, variant := range variants {
		if variant.IsActive && (variant.Stock > 0 || variant.IsOnRequest) {
			available = true
			break
		}
	}
	return s.repo.SetAvailability(ctx, productID, available)
}

func (s Inventory) Movements(ctx context.Context, productID, variantID bson.ObjectID, skip, limit int64) ([]repository.Movement, int64, error) {
	return s.repo.Movements(ctx, productID, variantID, skip, limit)
}

// Transaction and Record let the catalog write a product together with the
// ledger entries for stock it adds (opening) or drops (removed variants).
func (s Inventory) Transaction(ctx context.Context, fn func(ctx context.Context) error) error {
	return s.repo.Transaction(ctx, fn)
}

func (s Inventory) Record(ctx context.Context, m *repository.Movement) error {
	return s.repo.Record(ctx, m)
}

// Move applies one ledger movement; call it inside Transaction. Deliveries
// and stock counts use it to change many variants in one transaction.
func (s Inventory) Move(ctx context.Context, m *repository.Movement) error {
	return s.repo.Move(ctx, m)
}

// Variants reads a product's stock counts; inside Transaction it reads the
// transaction's own view.
func (s Inventory) Variants(ctx context.Context, productID bson.ObjectID) ([]repository.VariantState, error) {
	return s.repo.Variants(ctx, productID)
}

// Refresh updates whether each product can be bought, after its stock moved.
func (s Inventory) Refresh(ctx context.Context, productIDs []bson.ObjectID) {
	lines := make([]StockLine, 0, len(productIDs))
	for _, id := range productIDs {
		lines = append(lines, StockLine{ProductID: id})
	}
	s.refresh(ctx, lines)
}
