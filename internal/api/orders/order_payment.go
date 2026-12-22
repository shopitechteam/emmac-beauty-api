package orders

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (a *Handler) mpesaCallback(c *gin.Context) {
	expected, supplied := a.cfg.Mpesa.CallbackToken, c.Param("token")
	if expected == "" || len(expected) != len(supplied) || subtle.ConstantTimeCompare([]byte(expected), []byte(supplied)) != 1 {
		c.Status(http.StatusNotFound)
		return
	}
	if len(a.cfg.Mpesa.CallbackIPs) > 0 {
		peer, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			peer = c.Request.RemoteAddr
		}
		if !a.cfg.Mpesa.CallbackIPs[peer] {
			c.Status(http.StatusForbidden)
			return
		}
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		bad(c, "Invalid callback body")
		return
	}
	callback, err := service.ParseSTKCallback(body)
	if err != nil {
		bad(c, "Invalid STK callback")
		return
	}
	_, err = a.collection("stkcallbacks").UpdateOne(c.Request.Context(), bson.M{"_id": callback.CheckoutRequestID}, bson.M{"$set": bson.M{"result": callback, "receivedAt": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		internal(c, err)
		return
	}
	if err := a.applyStoredSTKCallback(c.Request.Context(), callback.CheckoutRequestID); err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ResultCode": 0, "ResultDesc": "Accepted"})
}

func (a *Handler) applyStoredSTKCallback(ctx context.Context, checkoutID string) error {
	var row struct {
		Result service.STKCallback `bson:"result"`
	}
	err := a.collection("stkcallbacks").FindOne(ctx, bson.M{"_id": checkoutID}).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return err
	}
	state := "failed"
	if row.Result.ResultCode == "0" {
		state = "paid"
	}
	return a.applyPaymentOutcome(ctx, providerResult{CheckoutID: checkoutID, State: state, Code: row.Result.ResultCode, Description: row.Result.ResultDescription, Receipt: row.Result.Receipt, Amount: row.Result.Amount, Phone: row.Result.Phone, Via: "callback"})
}

// providerResult is one answer from M-Pesa about a prompt, from its callback
// or from an STK query.
type providerResult struct {
	CheckoutID  string
	State       string // paid, failed or pending
	Code        string
	Description string
	Receipt     string
	Amount      float64
	Phone       string
	Via         string // callback or query
}

// All provider results pass through one conditional transition. Repeated
// callbacks, and a query racing a callback or a staff change, cannot settle a
// payment twice: when another writer changes the order first, the result is
// decided again against the order's new state.
func (a *Handler) applyPaymentOutcome(ctx context.Context, r providerResult) error {
	if r.State != "paid" && r.State != "failed" {
		return nil
	}
	for attempt := 0; attempt < 3; attempt++ {
		var o Order
		err := a.collection("orders").FindOne(ctx, bson.M{"payment.providerRef": r.CheckoutID, "payment.method": "mpesa"}).Decode(&o)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil // A callback may arrive before the STK push response is stored.
		}
		if err != nil {
			return err
		}
		filter, update := paymentTransition(o, r, time.Now().UTC())
		if update == nil {
			return nil
		}
		res, err := a.collection("orders").UpdateOne(ctx, filter, update)
		if err != nil {
			return err
		}
		if res.MatchedCount > 0 {
			if r.State == "failed" && o.Status != "cancelled" && o.StockCommitted {
				return a.finishRestock(ctx, o)
			}
			if r.State == "paid" && o.Channel == channelShop && o.Status == "pending" {
				return a.finishFulfilment(ctx, o)
			}
			return nil
		}
	}
	return errors.New("payment state kept changing; the next reconciliation will retry")
}

// autoSettles reports whether M-Pesa's own answer may still settle a payment
// under review. Mismatched or late payments wait for staff.
func autoSettles(p orderPayment) bool {
	return p.Status == "pending" || p.Status == "needs_review" && (p.ReviewKind == reviewUnconfirmed || p.ReviewKind == reviewPushUnknown)
}

// paymentTransition returns the conditional update that applies r to o, or a
// nil update when r changes nothing.
func paymentTransition(o Order, r providerResult, now time.Time) (bson.M, bson.M) {
	p := o.Payment
	filter := bson.M{"_id": o.ID, "payment.providerRef": r.CheckoutID, "payment.status": p.Status, "status": o.Status, "payment.reviewKind": optional(p.ReviewKind)}
	detail := strings.TrimSpace(r.Description)
	if r.State == "failed" {
		if !autoSettles(p) {
			return nil, nil
		}
		reason := service.MpesaResultMessage(r.Code)
		set := bson.M{"payment.status": "failed", "payment.resultCode": r.Code, "payment.failureReason": reason, "payment.reviewKind": "", "updatedAt": now}
		if o.Status != "cancelled" {
			note := "Payment not completed: " + reason
			set["status"] = "cancelled"
			set["cancelledAt"] = now
			set["cancellationReason"] = note
			set["timeline"] = append(o.Timeline, orderEvent{Status: "cancelled", At: now, Note: note})
		}
		event := paymentEvent{Type: "failed", At: now, Message: reason, Code: r.Code, Source: r.Via, Detail: detail}
		return filter, bson.M{"$set": set, "$push": bson.M{"payment.events": event}}
	}

	kind, reason := "", ""
	switch {
	case o.Status == "cancelled":
		kind, reason = reviewLate, "We received your M-Pesa payment after this order was cancelled. Our team will contact you about a refund."
	case r.Via == "callback" && (r.Receipt == "" || r.Amount != float64(o.Totals.Total) || strings.TrimPrefix(r.Phone, "+") != strings.TrimPrefix(p.Phone, "+")):
		kind, reason = reviewMismatch, "The payment details from M-Pesa did not match this order. Our team is checking it."
	}
	if kind != "" {
		if p.Status == "needs_review" && !autoSettles(p) {
			return nil, nil // Already waiting for staff.
		}
		set := bson.M{"payment.status": "needs_review", "payment.reviewKind": kind, "payment.failureReason": reason, "payment.resultCode": r.Code, "updatedAt": now}
		if r.Receipt != "" {
			set["payment.receipt"] = r.Receipt
		}
		event := paymentEvent{Type: "needs_review", At: now, Message: reason, Code: r.Code, Source: r.Via, Detail: detail}
		return filter, bson.M{"$set": set, "$push": bson.M{"payment.events": event}}
	}

	if p.Status == "paid" {
		// A query can confirm a payment before its callback brings the receipt.
		if r.Receipt == "" || p.Receipt != "" {
			return nil, nil
		}
		filter["payment.receipt"] = ""
		event := paymentEvent{Type: "receipt", At: now, Message: "M-Pesa receipt " + r.Receipt + " recorded.", Code: r.Code, Source: r.Via, Detail: detail}
		return filter, bson.M{"$set": bson.M{"payment.receipt": r.Receipt, "updatedAt": now}, "$push": bson.M{"payment.events": event}}
	}
	if !autoSettles(p) {
		return nil, nil
	}
	message := "M-Pesa confirmed your payment of " + service.KES(o.Totals.Total) + "."
	set := bson.M{"payment.status": "paid", "payment.paidAt": now, "payment.resultCode": r.Code, "payment.confirmedVia": r.Via, "payment.failureReason": "", "payment.reviewKind": "", "updatedAt": now}
	if r.Receipt != "" {
		set["payment.receipt"] = r.Receipt
		message = "Payment of " + service.KES(o.Totals.Total) + " received. M-Pesa receipt " + r.Receipt + "."
	}
	if o.Status == "pending" {
		set["status"], set["timeline"] = paidStatus(o, orderEvent{At: now, Note: "M-Pesa payment confirmed"})
	}
	event := paymentEvent{Type: "paid", At: now, Message: message, Code: r.Code, Source: r.Via, Detail: detail}
	return filter, bson.M{"$set": set, "$push": bson.M{"payment.events": event}}
}

// paidStatus is where a pending order goes once its payment is confirmed: an
// online order starts being prepared; a shop sale is handed over at once, so
// its stock leaves the shelf. It returns the status and the new timeline.
func paidStatus(o Order, event orderEvent) (string, []orderEvent) {
	event.Status = "processing"
	if o.Channel == channelShop {
		event.Status = "delivered"
		event.Note += "; handed over in the shop"
	}
	return event.Status, append(o.Timeline, event)
}

// optional matches a string field that may be empty, null or not yet written.
func optional(value string) any {
	if value == "" {
		return bson.M{"$in": bson.A{nil, ""}}
	}
	return value
}

func (a *Handler) verifyOwnPayment(c *gin.Context) {
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"reference": c.Param("reference"), "user": currentUser(c).ID}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Order")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	if o.Payment.Method != "mpesa" {
		bad(c, "This order does not use M-Pesa")
		return
	}
	if o.Payment.ProviderRef == "" || !autoSettles(o.Payment) {
		success(c, http.StatusOK, o.public())
		return
	}
	result, err := a.daraja.Query(c.Request.Context(), o.Payment.ProviderRef)
	_, _ = a.collection("orders").UpdateByID(c.Request.Context(), o.ID, bson.M{"$set": bson.M{"payment.lastQueriedAt": time.Now().UTC()}})
	if err != nil {
		failure(c, 503, "PAYMENT_UNAVAILABLE", "M-Pesa could not be reached. Your payment status has not changed; we will keep checking.")
		return
	}
	if err := a.applyPaymentOutcome(c.Request.Context(), providerResult{CheckoutID: o.Payment.ProviderRef, State: result.State, Code: result.Code, Description: result.Description, Via: "query"}); err != nil {
		internal(c, err)
		return
	}
	if err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": o.ID}).Decode(&o); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusOK, o.public())
}

func (a *Handler) resolvePaymentReview(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Receipt  string `json:"receipt"`
		Note     string `json:"note"`
	}
	if c.ShouldBindJSON(&in) != nil || (in.Decision != "paid" && in.Decision != "failed") || strings.TrimSpace(in.Note) == "" || in.Decision == "paid" && strings.TrimSpace(in.Receipt) == "" {
		bad(c, "Decision, note, and a receipt for paid decisions are required")
		return
	}
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id, "payment.method": "mpesa"}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Order")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	if o.Payment.Status != "needs_review" {
		failure(c, 409, "CONFLICT", "This payment is not awaiting review")
		return
	}
	now := time.Now().UTC()
	note := strings.TrimSpace(in.Note)
	staff := currentUser(c).ID
	set := bson.M{"payment.confirmedVia": "manual", "payment.reviewKind": "", "updatedAt": now}
	event := paymentEvent{At: now, Source: "staff:" + staff.Hex(), Detail: note}
	if in.Decision == "paid" {
		receipt := strings.TrimSpace(in.Receipt)
		set["payment.status"] = "paid"
		set["payment.receipt"] = receipt
		set["payment.paidAt"] = now
		set["payment.failureReason"] = ""
		event.Type, event.Message = "paid", "Our team confirmed your payment. M-Pesa receipt "+receipt+"."
		switch o.Status {
		case "pending":
			set["status"], set["timeline"] = paidStatus(o, orderEvent{At: now, Note: "Payment manually verified: " + note, By: staff})
		case "cancelled":
			// Money that arrived after the order was cancelled goes back.
			set["refundDue"] = o.Totals.Total - o.Payment.RefundedTotal
			event.Message = "Our team confirmed your payment (M-Pesa receipt " + receipt + "). As this order was cancelled, we will refund " + service.KES(o.Totals.Total-o.Payment.RefundedTotal) + "."
		}
	} else {
		if o.Payment.PaidAt != nil || o.Status != "pending" {
			failure(c, 409, "CONFLICT", "A recorded payment cannot be failed without a refund workflow")
			return
		}
		reason := "Our team confirmed that this payment was not received."
		set["payment.status"] = "failed"
		set["payment.failureReason"] = reason
		set["status"] = "cancelled"
		set["cancelledAt"] = now
		set["cancellationReason"] = "Payment not completed: " + reason
		set["timeline"] = append(o.Timeline, orderEvent{Status: "cancelled", At: now, Note: "Payment manually verified as failed: " + note, By: staff})
		event.Type, event.Message = "failed", reason
	}
	filter := bson.M{"_id": id, "payment.status": "needs_review", "status": o.Status, "payment.reviewKind": optional(o.Payment.ReviewKind)}
	res, err := a.collection("orders").UpdateOne(c.Request.Context(), filter, bson.M{"$set": set, "$push": bson.M{"payment.events": event}})
	if err != nil {
		internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		failure(c, 409, "CONFLICT", "Order changed; reload and retry")
		return
	}
	if in.Decision == "failed" && o.StockCommitted {
		if err := a.finishRestock(c.Request.Context(), o); err != nil {
			internal(c, err)
			return
		}
	}
	if in.Decision == "paid" && o.Channel == channelShop && o.Status == "pending" {
		if err := a.finishFulfilment(c.Request.Context(), o); err != nil {
			internal(c, err)
			return
		}
	}
	if err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusOK, a.staffView(c, o))
}
