package orders

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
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
	return a.applyPaymentOutcome(ctx, checkoutID, state, row.Result.ResultCode, row.Result.ResultDescription, row.Result.Receipt, row.Result.Amount, row.Result.Phone, "callback")
}

// All provider results pass through one conditional transition. Repeated
// callbacks and an STK query racing with a callback cannot settle twice.
func (a *Handler) applyPaymentOutcome(ctx context.Context, checkoutID, state, code, description, receipt string, amount float64, phone, via string) error {
	var o Order
	err := a.collection("orders").FindOne(ctx, bson.M{"payment.providerRef": checkoutID, "payment.method": "mpesa"}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil // A callback may arrive before the STK push response is stored.
	}
	if err != nil || state == "pending" {
		return err
	}
	now := time.Now().UTC()
	if state == "paid" {
		review := o.Status == "cancelled"
		reason := ""
		if review {
			reason = "Payment arrived after order cancellation"
		}
		if via == "callback" && (receipt == "" || amount != float64(o.Totals.Total) || strings.TrimPrefix(phone, "+") != strings.TrimPrefix(o.Payment.Phone, "+")) {
			review = true
			reason = "M-Pesa callback details do not match the order"
		}
		if o.Payment.Status == "paid" && !review {
			if receipt != "" && o.Payment.Receipt == "" {
				_, err := a.collection("orders").UpdateOne(ctx, bson.M{"_id": o.ID, "payment.status": "paid", "payment.receipt": ""}, bson.M{"$set": bson.M{"payment.receipt": receipt}})
				return err
			}
			return nil
		}
		patch := bson.M{"payment.resultCode": code, "payment.confirmedVia": via, "updatedAt": now}
		if receipt != "" {
			patch["payment.receipt"] = receipt
		}
		if review {
			patch["payment.status"] = "needs_review"
			patch["payment.failureReason"] = reason
		} else {
			patch["payment.status"] = "paid"
			patch["payment.paidAt"] = now
			patch["payment.failureReason"] = ""
			if o.Status == "pending" {
				patch["status"] = "processing"
				patch["timeline"] = append(o.Timeline, orderEvent{Status: "processing", At: now, Note: "M-Pesa payment confirmed"})
			}
		}
		filter := bson.M{"_id": o.ID, "payment.providerRef": checkoutID, "payment.status": o.Payment.Status}
		_, err = a.collection("orders").UpdateOne(ctx, filter, bson.M{"$set": patch})
		return err
	}
	if o.Payment.Status == "paid" || o.Payment.Status == "needs_review" || o.Status == "cancelled" {
		return nil
	}
	patch := bson.M{"payment.status": "failed", "payment.resultCode": code, "payment.failureReason": description, "status": "cancelled", "cancelledAt": now, "cancellationReason": "M-Pesa payment failed", "updatedAt": now, "timeline": append(o.Timeline, orderEvent{Status: "cancelled", At: now, Note: "M-Pesa payment failed"})}
	filter := bson.M{"_id": o.ID, "payment.providerRef": checkoutID, "payment.status": o.Payment.Status, "status": o.Status}
	res, err := a.collection("orders").UpdateOne(ctx, filter, bson.M{"$set": patch})
	if err != nil {
		return err
	}
	if res.ModifiedCount > 0 && o.StockCommitted {
		return a.finishRestock(ctx, o)
	}
	return nil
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
	if o.Payment.ProviderRef == "" || o.Payment.Status != "pending" {
		success(c, http.StatusOK, o.public())
		return
	}
	result, err := a.daraja.Query(c.Request.Context(), o.Payment.ProviderRef)
	if err != nil {
		failure(c, 503, "PAYMENT_UNAVAILABLE", "M-Pesa could not be reached; payment remains pending")
		return
	}
	_, _ = a.collection("orders").UpdateByID(c.Request.Context(), o.ID, bson.M{"$set": bson.M{"payment.lastQueriedAt": time.Now().UTC()}})
	if err := a.applyPaymentOutcome(c.Request.Context(), o.Payment.ProviderRef, result.State, result.Code, result.Description, "", 0, "", "query"); err != nil {
		internal(c, err)
		return
	}
	if err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": o.ID}).Decode(&o); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusOK, o.public())
}

// ReconcilePayments is run by a separate scheduler to settle prompts when
// Safaricom's callback was delayed or the API was temporarily unavailable.
func (a *Handler) ReconcilePayments(ctx context.Context) (int, error) {
	checkBefore := time.Now().Add(-2 * time.Minute)
	filter := bson.M{"payment.method": "mpesa", "payment.status": "pending", "payment.providerRef": bson.M{"$type": "string", "$ne": ""}, "createdAt": bson.M{"$lt": time.Now().Add(-time.Minute)}, "$or": bson.A{bson.M{"payment.lastQueriedAt": bson.M{"$exists": false}}, bson.M{"payment.lastQueriedAt": bson.M{"$lt": checkBefore}}}}
	cur, err := a.collection("orders").Find(ctx, filter, options.Find().SetLimit(100).SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return 0, err
	}
	defer cur.Close(ctx)
	checked := 0
	for cur.Next(ctx) {
		var o Order
		if err := cur.Decode(&o); err != nil {
			return checked, err
		}
		result, err := a.daraja.Query(ctx, o.Payment.ProviderRef)
		_, _ = a.collection("orders").UpdateByID(ctx, o.ID, bson.M{"$set": bson.M{"payment.lastQueriedAt": time.Now().UTC()}})
		if err != nil {
			slog.Warn("payment query unavailable", "order", o.Reference, "error", err)
			continue
		}
		if err := a.applyPaymentOutcome(ctx, o.Payment.ProviderRef, result.State, result.Code, result.Description, "", 0, "", "query"); err != nil {
			return checked, err
		}
		checked++
	}
	return checked, cur.Err()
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
	patch := bson.M{"payment.confirmedVia": "manual", "payment.failureReason": strings.TrimSpace(in.Note), "updatedAt": now}
	if in.Decision == "paid" {
		if o.Status == "cancelled" {
			failure(c, 409, "CONFLICT", "Cancelled order needs a refund review")
			return
		}
		patch["payment.status"] = "paid"
		patch["payment.receipt"] = strings.TrimSpace(in.Receipt)
		patch["payment.paidAt"] = now
		if o.Status == "pending" {
			patch["status"] = "processing"
			patch["timeline"] = append(o.Timeline, orderEvent{Status: "processing", At: now, Note: "Payment manually verified: " + in.Note, By: currentUser(c).ID})
		}
	} else {
		if o.Payment.PaidAt != nil || o.Status != "pending" {
			failure(c, 409, "CONFLICT", "A recorded payment cannot be failed without a refund workflow")
			return
		}
		patch["payment.status"] = "failed"
		patch["status"] = "cancelled"
		patch["cancelledAt"] = now
		patch["cancellationReason"] = in.Note
		patch["timeline"] = append(o.Timeline, orderEvent{Status: "cancelled", At: now, Note: "Payment manually verified as failed: " + in.Note, By: currentUser(c).ID})
	}
	res, err := a.collection("orders").UpdateOne(c.Request.Context(), bson.M{"_id": id, "payment.status": "needs_review", "status": o.Status}, bson.M{"$set": patch})
	if err != nil {
		internal(c, err)
		return
	}
	if res.ModifiedCount == 0 {
		failure(c, 409, "CONFLICT", "Order changed; reload and retry")
		return
	}
	if in.Decision == "failed" && o.StockCommitted {
		if err := a.finishRestock(c.Request.Context(), o); err != nil {
			internal(c, err)
			return
		}
	}
	if err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusOK, o.public())
}
