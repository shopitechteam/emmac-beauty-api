package orders

import (
	"context"
	"errors"
	"fmt"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"strings"
	"time"
)

// actionError is a refusal an order action explains to the caller.
type actionError struct {
	status  int
	code    string
	message string
}

func (e *actionError) Error() string { return e.message }

func conflict(message string) *actionError { return &actionError{409, "CONFLICT", message} }
func invalid(message string) *actionError  { return &actionError{422, "VALIDATION_ERROR", message} }

// respond writes an action's result: the order as the caller may see it, or
// the reason it was refused.
func (a *Handler) respond(c *gin.Context, o Order, err error) {
	var refused *actionError
	switch {
	case errors.As(err, &refused):
		failure(c, refused.status, refused.code, refused.message)
	case err != nil:
		internal(c, err)
	case strings.Contains(c.FullPath(), "/admin/"):
		success(c, 200, a.staffView(c, o))
	default:
		success(c, 200, o.public())
	}
}

// staff is who is acting on an order, for its history. The zero value is the
// customer.
type staff struct {
	ID   bson.ObjectID
	Name string
}

func staffOf(c *gin.Context) staff {
	u := currentUser(c)
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		name = u.Email
	}
	return staff{ID: u.ID, Name: name}
}

type shipmentInput struct {
	Carrier        string `json:"carrier"`
	RiderName      string `json:"riderName"`
	RiderPhone     string `json:"riderPhone"`
	TrackingNumber string `json:"trackingNumber"`
}

// clean trims the dispatch details and checks the rider's phone.
func (in shipmentInput) clean() (shipment, error) {
	out := shipment{Carrier: strings.TrimSpace(in.Carrier), RiderName: strings.TrimSpace(in.RiderName), TrackingNumber: strings.TrimSpace(in.TrackingNumber)}
	if len(out.Carrier) > 80 || len(out.RiderName) > 80 || len(out.TrackingNumber) > 80 {
		return out, invalid("Keep carrier, rider and tracking details under 80 characters")
	}
	if phone := strings.TrimSpace(in.RiderPhone); phone != "" {
		normal, ok := service.NormalizeKenyanPhone(phone)
		if !ok {
			return out, invalid("Enter a valid Kenyan phone number for the rider")
		}
		out.RiderPhone = normal
	}
	return out, nil
}

type statusChange struct {
	To       string
	Note     string
	By       staff
	Shipment *shipmentInput
}

// applyStatus moves an order to a new status and does the stock step that
// goes with it. The write is pinned to the status that was read, so two staff
// pressing the same button change the order once.
func (a *Handler) applyStatus(ctx context.Context, o Order, ch statusChange) (Order, error) {
	to, note := ch.To, strings.TrimSpace(ch.Note)
	if o.Payment.Method == "mpesa" && to != "cancelled" && to != o.Status && o.Payment.Status != "paid" {
		return o, conflict("Confirm the M-Pesa payment before processing this order")
	}
	if to == "cancelled" && o.Payment.Status == "paid" && ch.By.ID.IsZero() {
		return o, conflict("A paid order can only be cancelled by our team, so the refund is arranged")
	}
	if !service.OrderStatusAllowed(o.Status, to) {
		return o, conflict(fmt.Sprintf("An order cannot go from %s to %s", o.Status, to))
	}
	if to == "cancelled" && o.Status != to && !ch.By.ID.IsZero() && len(note) < 3 {
		return o, invalid("Say why the order is cancelled; the customer sees it")
	}
	now := time.Now().UTC()
	patch := bson.M{"status": to, "updatedAt": now}
	events := o.Timeline
	if o.Status != to {
		events = append(events, orderEvent{Status: to, At: now, Note: note, By: ch.By.ID, ByName: ch.By.Name})
		patch["timeline"] = events
	}
	if to == "shipped" && o.Status != to && !o.Delivery.IsPickup {
		var in shipmentInput
		if ch.Shipment != nil {
			in = *ch.Shipment
		}
		sent, err := in.clean()
		if err != nil {
			return o, err
		}
		sent.DispatchedAt = &now
		o.Delivery.Shipment = &sent
		patch["delivery.shipment"] = sent
		if sent.TrackingNumber != "" {
			o.Delivery.TrackingNumber = sent.TrackingNumber
			patch["delivery.trackingNumber"] = sent.TrackingNumber
		}
	}
	if to == "cancelled" && o.Status != to {
		patch["cancelledAt"] = now
		patch["cancellationReason"] = note
		if o.Payment.Status == "paid" {
			o.RefundDue = o.Totals.Total - o.Payment.RefundedTotal
			patch["refundDue"] = o.RefundDue
		}
	}
	if to == "delivered" && o.Payment.Method == "cod" && o.Payment.Status != "paid" {
		o.Payment.Status = "paid"
		o.Payment.PaidAt = &now
		patch["payment.status"] = "paid"
		patch["payment.paidAt"] = now
	}
	filter := bson.M{"_id": o.ID, "status": o.Status}
	res, err := a.collection("orders").UpdateOne(ctx, filter, bson.M{"$set": patch})
	if err != nil {
		return o, err
	}
	if res.MatchedCount == 0 {
		return o, conflict("Order changed; reload and retry")
	}
	if to == "cancelled" && o.StockCommitted {
		o.CancellationReason = note
		if err := a.finishRestock(ctx, o); err != nil {
			return o, err
		}
	}
	if to == "shipped" && o.StockCommitted && !o.StockFulfilled {
		if err := a.finishFulfilment(ctx, o); err != nil {
			return o, err
		}
		o.StockFulfilled = true
	}
	if o.Status != to {
		o.Timeline = events
	}
	o.Status = to
	o.UpdatedAt = now
	if to == "cancelled" {
		o.StockCommitted = false
		o.CancelledAt = &now
		o.CancellationReason = note
	}
	return o, nil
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
	o, err = a.applyStatus(c.Request.Context(), o, statusChange{To: "cancelled", Note: in.Reason})
	a.respond(c, o, err)
}
func (a *Handler) updateOrderStatus(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Status         string         `json:"status"`
		Note           string         `json:"note"`
		TrackingNumber string         `json:"trackingNumber"`
		Shipment       *shipmentInput `json:"shipment"`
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
	if in.Shipment == nil && in.TrackingNumber != "" {
		in.Shipment = &shipmentInput{TrackingNumber: in.TrackingNumber}
	}
	o, err = a.applyStatus(c.Request.Context(), o, statusChange{To: in.Status, Note: in.Note, By: staffOf(c), Shipment: in.Shipment})
	a.respond(c, o, err)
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
	if o.Status == "cancelled" || o.Status == "returned" {
		failure(c, 409, "CONFLICT", "A cancelled or returned order cannot be marked paid")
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
		receipt := strings.TrimSpace(in.Receipt)
		now := time.Now().UTC()
		staff := currentUser(c).ID
		message := "Paid at the shop."
		if receipt != "" {
			message = "Paid at the shop. Receipt " + receipt + "."
		}
		event := paymentEvent{Type: "paid", At: now, Message: message, Source: "staff:" + staff.Hex()}
		// Pinned to the payment state that was read, so a double click records
		// one payment and one event.
		res, err := a.collection("orders").UpdateOne(c.Request.Context(),
			bson.M{"_id": id, "payment.status": o.Payment.Status, "status": bson.M{"$ne": "cancelled"}},
			bson.M{"$set": bson.M{"payment.status": "paid", "payment.receipt": receipt, "payment.paidAt": now, "payment.confirmedVia": "manual", "updatedAt": now}, "$push": bson.M{"payment.events": event}})
		if err != nil {
			internal(c, err)
			return
		}
		if res.MatchedCount == 0 {
			failure(c, 409, "CONFLICT", "Order changed; reload and retry")
			return
		}
		if err = a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o); err != nil {
			internal(c, err)
			return
		}
	}
	success(c, 200, a.staffView(c, o))
}
