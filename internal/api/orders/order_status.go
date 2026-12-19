package orders

import (
	"errors"
	"fmt"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"time"
)

func (a *Handler) changeStatus(c *gin.Context, o Order, to, note, tracking string) {
	if o.Payment.Method == "mpesa" && to != "cancelled" && to != o.Status && o.Payment.Status != "paid" {
		failure(c, 409, "CONFLICT", "Confirm the M-Pesa payment before processing this order")
		return
	}
	if o.Payment.Method == "mpesa" && to == "cancelled" && o.Payment.Status == "paid" {
		failure(c, 409, "CONFLICT", "A paid M-Pesa order requires a refund workflow before cancellation")
		return
	}
	if !service.OrderStatusAllowed(o.Status, to) {
		failure(c, 409, "CONFLICT", fmt.Sprintf("An order cannot go from %s to %s", o.Status, to))
		return
	}
	now := time.Now().UTC()
	patch := bson.M{"status": to, "updatedAt": now}
	events := o.Timeline
	if o.Status != to {
		events = append(events, orderEvent{Status: to, At: now, Note: note, By: currentUser(c).ID})
		patch["timeline"] = events
	}
	if tracking != "" {
		o.Delivery.TrackingNumber = tracking
		patch["delivery.trackingNumber"] = tracking
	}
	if to == "cancelled" && o.StockCommitted {
		patch["cancelledAt"] = now
		patch["cancellationReason"] = note
	}
	if to == "delivered" && o.Payment.Method == "cod" {
		o.Payment.Status = "paid"
		o.Payment.PaidAt = &now
		patch["payment.status"] = "paid"
		patch["payment.paidAt"] = now
	}
	filter := bson.M{"_id": o.ID, "status": o.Status}
	res, err := a.collection("orders").UpdateOne(c.Request.Context(), filter, bson.M{"$set": patch})
	if err != nil {
		internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		failure(c, 409, "CONFLICT", "Order changed; reload and retry")
		return
	}
	if to == "cancelled" && o.StockCommitted {
		o.CancellationReason = note
		if err := a.finishRestock(c.Request.Context(), o); err != nil {
			internal(c, err)
			return
		}
	}
	if to == "shipped" && o.StockCommitted && !o.StockFulfilled {
		if err := a.finishFulfilment(c.Request.Context(), o); err != nil {
			internal(c, err)
			return
		}
		o.StockFulfilled = true
	}
	o.Status = to
	o.Timeline = events
	o.UpdatedAt = now
	if to == "cancelled" {
		o.StockCommitted = false
		o.CancelledAt = &now
		o.CancellationReason = note
	}
	success(c, 200, o.public())
}
func (a *Handler) cancelOwnOrder(c *gin.Context) {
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
	if o.Status != "pending" && o.Status != "processing" {
		failure(c, 409, "CONFLICT", "This order can no longer be cancelled")
		return
	}
	if o.Payment.Method == "mpesa" && (o.Payment.Status == "pending" || o.Payment.Status == "needs_review" || o.Payment.Status == "paid") {
		failure(c, 409, "CONFLICT", "M-Pesa payment must be resolved before this order can be cancelled")
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&in)
	a.changeStatus(c, o, "cancelled", in.Reason, "")
}
func (a *Handler) updateOrderStatus(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Status         string `json:"status"`
		Note           string `json:"note"`
		TrackingNumber string `json:"trackingNumber"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Status == "" {
		bad(c, "Status is required")
		return
	}
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Order")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	a.changeStatus(c, o, in.Status, in.Note, in.TrackingNumber)
}
func (a *Handler) markPaid(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Order")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	if o.Status == "cancelled" {
		failure(c, 409, "CONFLICT", "A cancelled order cannot be marked paid")
		return
	}
	if o.Payment.Method == "mpesa" {
		failure(c, 409, "CONFLICT", "Use Daraja verification to confirm an M-Pesa payment")
		return
	}
	if o.Payment.Status != "paid" {
		var in struct {
			Receipt string `json:"receipt"`
		}
		_ = c.ShouldBindJSON(&in)
		now := time.Now().UTC()
		o.Payment.Status = "paid"
		o.Payment.Receipt = in.Receipt
		o.Payment.PaidAt = &now
		_, err = a.collection("orders").UpdateByID(c.Request.Context(), id, bson.M{"$set": bson.M{"payment.status": "paid", "payment.receipt": in.Receipt, "payment.paidAt": now, "updatedAt": now}})
		if err != nil {
			internal(c, err)
			return
		}
	}
	success(c, 200, o.public())
}
