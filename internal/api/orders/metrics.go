package orders

import (
	"context"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
)

func (a *Handler) recordSale(ctx context.Context, items []orderItem, reverse bool) {
	lines := make([]service.SaleLine, 0, len(items))
	for _, item := range items {
		lines = append(lines, service.SaleLine{ProductID: item.Product, Quantity: item.Quantity, Revenue: item.LineTotal})
	}
	a.metrics.RecordSale(ctx, lines, reverse)
}
