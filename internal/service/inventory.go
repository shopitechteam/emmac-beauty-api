package service

import (
	"context"
	"errors"
	"log/slog"

	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var ErrInsufficientStock = errors.New("insufficient stock")

type StockLine struct {
	ID        bson.ObjectID
	ProductID bson.ObjectID
	VariantID bson.ObjectID
	Quantity  int
	OnRequest bool
}

type Inventory struct{ repo repository.Inventory }

func NewInventory(repo repository.Inventory) Inventory { return Inventory{repo: repo} }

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

func (s Inventory) Reserve(ctx context.Context, lines []StockLine) error {
	applied := make([]StockLine, 0, len(lines))
	for _, line := range lines {
		if line.OnRequest {
			continue
		}
		matched, err := s.repo.ChangeStock(ctx, line.ProductID, line.VariantID, -line.Quantity, true)
		if err != nil || !matched {
			if len(applied) > 0 {
				if rollbackErr := s.Release(ctx, applied); rollbackErr != nil {
					slog.Error("checkout stock rollback failed", "error", rollbackErr)
				}
			}
			if err != nil {
				return err
			}
			return ErrInsufficientStock
		}
		applied = append(applied, line)
		if err := s.RefreshAvailability(ctx, line.ProductID); err != nil {
			slog.Warn("availability refresh failed", "product", line.ProductID.Hex(), "error", err)
		}
	}
	return nil
}

func (s Inventory) Release(ctx context.Context, lines []StockLine) error {
	for _, line := range lines {
		variants, err := s.repo.Variants(ctx, line.ProductID)
		if repository.IsMissingProduct(err) {
			continue
		}
		if err != nil {
			return err
		}
		if isOnRequest(variants, line.VariantID) {
			continue
		}
		matched, err := s.repo.ChangeStock(ctx, line.ProductID, line.VariantID, line.Quantity, false)
		if err != nil {
			return err
		}
		if !matched {
			return ErrInsufficientStock
		}
		if err := s.RefreshAvailability(ctx, line.ProductID); err != nil {
			slog.Warn("availability refresh failed", "product", line.ProductID.Hex(), "error", err)
		}
	}
	return nil
}

func (s Inventory) RestoreOrder(ctx context.Context, lines []StockLine) error {
	for _, line := range lines {
		variants, err := s.repo.Variants(ctx, line.ProductID)
		if repository.IsMissingProduct(err) {
			slog.Warn("cannot restock deleted product", "product", line.ProductID.Hex())
			continue
		}
		if err != nil {
			return err
		}
		if isOnRequest(variants, line.VariantID) {
			continue
		}
		modified, err := s.repo.RestoreLine(ctx, line.ProductID, line.VariantID, line.Quantity, line.ID.Hex())
		if err != nil {
			return err
		}
		if modified {
			if err := s.RefreshAvailability(ctx, line.ProductID); err != nil {
				slog.Warn("availability refresh failed", "product", line.ProductID.Hex(), "error", err)
			}
		}
	}
	return nil
}

func isOnRequest(variants []repository.VariantState, variantID bson.ObjectID) bool {
	for _, variant := range variants {
		if variant.ID == variantID {
			return variant.IsOnRequest
		}
	}
	return false
}
