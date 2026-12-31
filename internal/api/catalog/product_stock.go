package catalog

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Stock is never set by saving a product: only the stock ledger changes it,
// through orders and adjustments. A product save copies each kept variant's
// current counts inside its transaction, so it cannot undo a sale that happened
// while the form was open.

var adjustKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$`)

type variantInUse struct{ sku string }

func (e variantInUse) Error() string {
	return fmt.Sprintf("Variant %s has units reserved for open orders; ship or cancel them before removing it", e.sku)
}

// openingMovement records the stock a new variant starts with.
func openingMovement(productID bson.ObjectID, v map[string]any, by bson.ObjectID) *repository.Movement {
	stock := int(number(v["stock"]))
	id, _ := v["_id"].(bson.ObjectID)
	if stock <= 0 || id.IsZero() {
		return nil
	}
	return &repository.Movement{Key: "opening:" + id.Hex(), Type: "opening", Product: productID, Variant: id, SKU: stringValue(v["sku"]), Available: stock, OnHand: stock, AvailableAfter: stock, OnHandAfter: stock, Reason: "Opening stock", By: by}
}

// newVariantsStartEmpty drops client-sent reserved counts: only orders reserve.
func newVariantsStartEmpty(row bson.M) {
	raw, _ := row["variants"].([]any)
	for _, item := range raw {
		if v, ok := item.(map[string]any); ok {
			v["reserved"] = 0
			delete(v, "nextExpiryDate")
		}
	}
	delete(row, "restockedOrderLines")
}

// mergeStock gives every kept variant in raw its current stock and reserved
// counts, and returns the ledger entries for variants added or removed.
func mergeStock(current Product, raw []any, by bson.ObjectID) ([]*repository.Movement, error) {
	kept := map[bson.ObjectID]bool{}
	moves := []*repository.Movement{}
	for _, item := range raw {
		v, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := v["_id"].(bson.ObjectID)
		var existing *Variant
		for i := range current.Variants {
			if current.Variants[i].ID == id {
				existing = &current.Variants[i]
			}
		}
		if existing != nil {
			kept[id] = true
			v["stock"], v["reserved"] = existing.Stock, existing.Reserved
			if existing.NextExpiryDate != "" {
				v["nextExpiryDate"] = existing.NextExpiryDate
			} else {
				delete(v, "nextExpiryDate")
			}
			continue
		}
		v["reserved"] = 0
		delete(v, "nextExpiryDate")
		if m := openingMovement(current.ID, v, by); m != nil {
			moves = append(moves, m)
		}
	}
	for _, v := range current.Variants {
		if kept[v.ID] {
			continue
		}
		if v.Reserved > 0 {
			return nil, variantInUse{sku: v.SKU}
		}
		if v.Stock > 0 {
			moves = append(moves, &repository.Movement{Key: "removed:" + v.ID.Hex(), Type: "removed", Product: current.ID, Variant: v.ID, SKU: v.SKU, Available: -v.Stock, OnHand: -v.Stock, Reason: "Variant removed from product", By: by})
		}
	}
	return moves, nil
}

func (a *Handler) record(ctx context.Context, moves []*repository.Movement) error {
	for _, m := range moves {
		if err := a.inventory.Record(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

// adjustStock changes what is on the shelf: positive for stock received,
// negative for damaged, lost or miscounted units. Units reserved for open
// orders cannot be adjusted away. A repeated Idempotency-Key applies once.
func (a *Handler) adjustStock(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		VariantID string `json:"variantId"`
		Delta     int    `json:"delta"`
		Reason    string `json:"reason"`
	}
	if c.ShouldBindJSON(&in) != nil || in.VariantID == "" || in.Delta == 0 {
		bad(c, "variantId and nonzero delta are required")
		return
	}
	vid, err := bson.ObjectIDFromHex(in.VariantID)
	if err != nil {
		bad(c, "Invalid variantId")
		return
	}
	key := c.GetHeader("Idempotency-Key")
	if key == "" {
		key = bson.NewObjectID().Hex()
	} else if !adjustKeyPattern.MatchString(key) {
		bad(c, "Idempotency-Key must be 8–128 letters, numbers, dots, colons, underscores or hyphens")
		return
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		reason = "Manual adjustment"
	}
	_, err = a.inventory.Adjust(c.Request.Context(), key, id, vid, in.Delta, reason, auth.CurrentUser(c).ID)
	if errors.Is(err, service.ErrMissingVariant) {
		notFound(c, "Variant")
		return
	}
	if errors.Is(err, service.ErrInsufficientStock) {
		failure(c, 409, "CONFLICT", "Not enough available stock: units reserved for open orders cannot be adjusted away")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	a.getProductByID(c)
}

// listStockMovements returns a product's stock history, newest first.
func (a *Handler) listStockMovements(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var variantID bson.ObjectID
	if raw := c.Query("variantId"); raw != "" {
		parsed, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			bad(c, "Invalid variantId")
			return
		}
		variantID = parsed
	}
	page, limit := pageLimit(c)
	items, total, err := a.inventory.Movements(c.Request.Context(), id, variantID, (page-1)*limit, limit)
	if err != nil {
		internal(c, err)
		return
	}
	pageResponse(c, items, total, page, limit)
}
