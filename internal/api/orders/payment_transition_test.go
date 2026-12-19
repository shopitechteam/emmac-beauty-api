package orders

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func pendingOrder() Order {
	return Order{ID: bson.NewObjectID(), Status: "pending", Totals: orderTotals{Total: 500}, StockCommitted: true, Payment: orderPayment{Method: "mpesa", Status: "pending", Phone: "+254712345678", ProviderRef: "ws_1"}}
}

func setOf(t *testing.T, update bson.M) bson.M {
	t.Helper()
	if update == nil {
		t.Fatal("expected an update")
	}
	return update["$set"].(bson.M)
}

func TestPaymentTransition(t *testing.T) {
	now := time.Now().UTC()
	paidCallback := providerResult{CheckoutID: "ws_1", State: "paid", Code: "0", Receipt: "REC1", Amount: 500, Phone: "254712345678", Via: "callback"}

	t.Run("failure cancels with the buyer's reason", func(t *testing.T) {
		_, update := paymentTransition(pendingOrder(), providerResult{CheckoutID: "ws_1", State: "failed", Code: "2001", Description: "The initiator information is invalid.", Via: "callback"}, now)
		set := setOf(t, update)
		if set["payment.failureReason"] != "The M-Pesa PIN entered was incorrect." || set["status"] != "cancelled" || set["cancellationReason"] != "Payment not completed: The M-Pesa PIN entered was incorrect." {
			t.Fatalf("unexpected failure update: %v", set)
		}
		if event := update["$push"].(bson.M)["payment.events"].(paymentEvent); event.Detail != "The initiator information is invalid." || event.Code != "2001" {
			t.Fatalf("raw provider detail must be kept for staff: %+v", event)
		}
	})

	t.Run("filter pins order status, so a staff cancellation is not overwritten", func(t *testing.T) {
		filter, update := paymentTransition(pendingOrder(), paidCallback, now)
		if filter["status"] != "pending" || filter["payment.status"] != "pending" || setOf(t, update)["status"] != "processing" {
			t.Fatalf("filter %v update %v", filter, update)
		}
	})

	t.Run("payment for a cancelled order goes to review", func(t *testing.T) {
		o := pendingOrder()
		o.Status, o.Payment.Status = "cancelled", "failed"
		set := setOf(t, func() bson.M { _, u := paymentTransition(o, paidCallback, now); return u }())
		if set["payment.status"] != "needs_review" || set["payment.reviewKind"] != reviewLate {
			t.Fatalf("late payment: %v", set)
		}
	})

	t.Run("a query cannot clear a mismatch review", func(t *testing.T) {
		o := pendingOrder()
		o.Payment.Status, o.Payment.ReviewKind = "needs_review", reviewMismatch
		if _, update := paymentTransition(o, providerResult{CheckoutID: "ws_1", State: "paid", Code: "0", Via: "query"}, now); update != nil {
			t.Fatalf("mismatch must wait for staff: %v", update)
		}
	})

	t.Run("an unconfirmed review settles from M-Pesa's answer", func(t *testing.T) {
		o := pendingOrder()
		o.Payment.Status, o.Payment.ReviewKind = "needs_review", reviewUnconfirmed
		filter, update := paymentTransition(o, paidCallback, now)
		if setOf(t, update)["payment.status"] != "paid" || filter["payment.reviewKind"] != reviewUnconfirmed {
			t.Fatalf("filter %v update %v", filter, update)
		}
	})

	t.Run("repeat results change nothing", func(t *testing.T) {
		o := pendingOrder()
		o.Status, o.Payment.Status, o.Payment.Receipt = "processing", "paid", "REC1"
		if _, update := paymentTransition(o, paidCallback, now); update != nil {
			t.Fatalf("duplicate paid callback: %v", update)
		}
		o.Status, o.Payment.Status = "cancelled", "failed"
		if _, update := paymentTransition(o, providerResult{CheckoutID: "ws_1", State: "failed", Code: "1032", Via: "query"}, now); update != nil {
			t.Fatalf("duplicate failure: %v", update)
		}
	})

	t.Run("late receipt is recorded once", func(t *testing.T) {
		o := pendingOrder()
		o.Status, o.Payment.Status = "processing", "paid"
		filter, update := paymentTransition(o, paidCallback, now)
		if setOf(t, update)["payment.receipt"] != "REC1" || filter["payment.receipt"] != "" {
			t.Fatalf("filter %v update %v", filter, update)
		}
	})
}
