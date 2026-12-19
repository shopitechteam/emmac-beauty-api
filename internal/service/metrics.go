package service

import (
	"context"
	"log/slog"

	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type SaleLine struct {
	ProductID bson.ObjectID
	Quantity  int
	Revenue   int
}

type Metrics struct{ repo repository.Metrics }

func NewMetrics(repo repository.Metrics) Metrics { return Metrics{repo: repo} }

func (s Metrics) RecordSale(ctx context.Context, lines []SaleLine, reverse bool) {
	multiplier := 1
	if reverse {
		multiplier = -1
	}
	for _, line := range lines {
		if err := s.repo.RecordSale(ctx, line.ProductID, line.Quantity, line.Revenue, multiplier); err != nil {
			slog.Warn("sale metric failed", "product", line.ProductID.Hex(), "error", err)
		}
	}
}
