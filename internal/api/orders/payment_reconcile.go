package orders

import (
	"context"
	"log/slog"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	// The callback normally arrives within seconds; query only after that.
	queryAfter = 45 * time.Second
	// How often to ask M-Pesa again about a prompt that is still pending.
	requeryPending = time.Minute
	// A prompt expires within about a minute. A payment M-Pesa has still not
	// settled after this long goes to review, and is told as much to the buyer.
	unconfirmedAfter = 10 * time.Minute
	// Under review, M-Pesa is still asked now and then: a late answer settles it.
	requeryUnconfirmed = 10 * time.Minute
	stopQueryingAfter  = 24 * time.Hour
	// Checkout gives up on Daraja well before this; a pending order without a
	// checkout ID older than this lost its push response.
	pushUnknownAfter = 5 * time.Minute
)

const (
	unconfirmedReason = "M-Pesa has not confirmed this payment yet. We are still checking and will update this page."
	pushUnknownReason = "We could not confirm whether the M-Pesa prompt reached your phone. Please do not pay again until our team has checked."
)

// ReconcilePayments settles prompts whose callback was delayed or lost, and
// moves payments that M-Pesa cannot settle to review, so none stays pending.
// Several reconcilers may run at once: each order is claimed before a query.
func (a *Handler) ReconcilePayments(ctx context.Context) (int, error) {
	now := time.Now().UTC()
	checked, err := a.flagLostPrompts(ctx, now)
	if err != nil {
		return 0, err
	}
	filter := bson.M{"payment.method": "mpesa", "payment.providerRef": bson.M{"$type": "string", "$ne": ""}, "$or": bson.A{
		bson.M{"payment.status": "pending", "createdAt": bson.M{"$lt": now.Add(-queryAfter)}, "$or": lastQueriedBefore(now.Add(-requeryPending))},
		bson.M{"payment.status": "needs_review", "payment.reviewKind": reviewUnconfirmed, "createdAt": bson.M{"$gt": now.Add(-stopQueryingAfter)}, "$or": lastQueriedBefore(now.Add(-requeryUnconfirmed))},
	}}
	cur, err := a.collection("orders").Find(ctx, filter, options.Find().SetLimit(100).SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return checked, err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var o Order
		if err := cur.Decode(&o); err != nil {
			return checked, err
		}
		claimed, err := a.claimQuery(ctx, o)
		if err != nil {
			return checked, err
		}
		if !claimed {
			continue
		}
		checked++
		result, err := a.daraja.Query(ctx, o.Payment.ProviderRef)
		if err != nil {
			slog.Warn("payment query unavailable", "order", o.Reference, "error", err)
		} else if err := a.applyPaymentOutcome(ctx, providerResult{CheckoutID: o.Payment.ProviderRef, State: result.State, Code: result.Code, Description: result.Description, Via: "query"}); err != nil {
			return checked, err
		}
		if o.Payment.Status == "pending" && o.CreatedAt.Before(now.Add(-unconfirmedAfter)) {
			if err := a.markUnconfirmed(ctx, o); err != nil {
				return checked, err
			}
		}
	}
	return checked, cur.Err()
}

func lastQueriedBefore(t time.Time) bson.A {
	return bson.A{bson.M{"payment.lastQueriedAt": nil}, bson.M{"payment.lastQueriedAt": bson.M{"$lt": t}}}
}

// claimQuery records this query unless another reconciler got there first.
func (a *Handler) claimQuery(ctx context.Context, o Order) (bool, error) {
	var last any // null matches a payment never queried
	if o.Payment.LastQueriedAt != nil {
		last = *o.Payment.LastQueriedAt
	}
	res, err := a.collection("orders").UpdateOne(ctx, bson.M{"_id": o.ID, "payment.status": o.Payment.Status, "payment.lastQueriedAt": last}, bson.M{"$set": bson.M{"payment.lastQueriedAt": time.Now().UTC()}})
	if err != nil {
		return false, err
	}
	return res.MatchedCount > 0, nil
}

// markUnconfirmed moves a prompt M-Pesa has not settled to review. It changes
// nothing if the query just settled it.
func (a *Handler) markUnconfirmed(ctx context.Context, o Order) error {
	now := time.Now().UTC()
	event := paymentEvent{Type: "needs_review", At: now, Message: unconfirmedReason, Source: "system"}
	_, err := a.collection("orders").UpdateOne(ctx,
		bson.M{"_id": o.ID, "payment.status": "pending", "payment.providerRef": o.Payment.ProviderRef},
		bson.M{"$set": bson.M{"payment.status": "needs_review", "payment.reviewKind": reviewUnconfirmed, "payment.failureReason": unconfirmedReason, "updatedAt": now}, "$push": bson.M{"payment.events": event}})
	return err
}

// flagLostPrompts moves orders whose push response was never stored to
// review: without a checkout ID, M-Pesa cannot be asked about them.
func (a *Handler) flagLostPrompts(ctx context.Context, now time.Time) (int, error) {
	event := paymentEvent{Type: "needs_review", At: now, Message: pushUnknownReason, Source: "system"}
	res, err := a.collection("orders").UpdateMany(ctx,
		bson.M{"payment.method": "mpesa", "payment.status": "pending", "payment.providerRef": optional(""), "createdAt": bson.M{"$lt": now.Add(-pushUnknownAfter)}},
		bson.M{"$set": bson.M{"payment.status": "needs_review", "payment.reviewKind": reviewPushUnknown, "payment.failureReason": pushUnknownReason, "updatedAt": now}, "$push": bson.M{"payment.events": event}})
	if err != nil {
		return 0, err
	}
	return int(res.ModifiedCount), nil
}
