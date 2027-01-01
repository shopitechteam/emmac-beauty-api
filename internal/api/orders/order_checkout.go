package orders

import (
	"context"
	"errors"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/cart"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"log/slog"
	"net/http"
	"regexp"
	"time"
)

var checkoutKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$`)

func paymentAcknowledgement(o Order) gin.H {
	if o.Payment.Method == "mpesa" {
		accepted := o.Payment.Status == "pending" || o.Payment.Status == "paid"
		message := "M-Pesa prompt sent. Complete it on your phone."
		if o.Payment.Status == "needs_review" {
			message = o.Payment.FailureReason
		} else if o.Payment.Status == "failed" {
			message = o.Payment.FailureReason + " Your bag is ready to try again."
		} else if o.Payment.Status == "paid" {
			message = "M-Pesa payment confirmed."
		}
		return gin.H{"accepted": accepted, "message": message, "isStubbed": false}
	}
	return gin.H{"accepted": true, "message": "Pay when you collect your order at our shop.", "isStubbed": false}
}

func (a *Handler) previousCheckout(c *gin.Context, key string) (Order, bool, error) {
	var existing Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"user": currentUser(c).ID, "checkoutKey": key}).Decode(&existing)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return Order{}, false, nil
	}
	return existing, err == nil, err
}

func stockLines(items []orderItem) []service.StockLine {
	lines := make([]service.StockLine, 0, len(items))
	for _, item := range items {
		lines = append(lines, service.StockLine{ID: item.ID, ProductID: item.Product, VariantID: item.Variant, Quantity: item.Quantity, OnRequest: item.OnRequest})
	}
	return lines
}

func (a *Handler) placeOrder(c *gin.Context) {
	checkoutKey := c.GetHeader("Idempotency-Key")
	if !checkoutKeyPattern.MatchString(checkoutKey) {
		bad(c, "Idempotency-Key must be 8–128 letters, numbers, dots, colons, underscores or hyphens")
		return
	}
	if existing, found, err := a.previousCheckout(c, checkoutKey); err != nil {
		internal(c, err)
		return
	} else if found {
		success(c, http.StatusOK, gin.H{"order": existing.public(), "payment": paymentAcknowledgement(existing)})
		return
	}
	var in placeOrderInput
	if c.ShouldBindJSON(&in) != nil || (in.PaymentMethod != "cod" && in.PaymentMethod != "mpesa") || in.PaymentMethod == "mpesa" && in.MpesaPhone == "" {
		bad(c, "Invalid order")
		return
	}
	if in.PaymentMethod == "mpesa" && (a.daraja == nil || !a.daraja.Ready()) {
		failure(c, 503, "SERVICE_UNAVAILABLE", "M-Pesa is not configured for this API")
		return
	}
	option, ok := findOption(in.DeliveryOptionID)
	if !ok {
		bad(c, "Unknown delivery option")
		return
	}
	for _, field := range []string{"firstName", "lastName", "phone", "addressLine", "town", "county"} {
		if stringValue(in.Address[field]) == "" {
			bad(c, "Delivery address is incomplete")
			return
		}
	}
	phone, valid := service.NormalizeKenyanPhone(stringValue(in.Address["phone"]))
	if !valid {
		bad(c, "Enter a valid Kenyan delivery phone number")
		return
	}
	in.Address["phone"] = phone
	if !service.DeliveryAvailable(option, stringValue(in.Address["county"])) {
		bad(c, "This delivery option is unavailable for the selected county")
		return
	}
	// Paying in person happens at the counter: delivered orders are paid by M-Pesa.
	if in.PaymentMethod == "cod" && option.ID != "pickup" {
		bad(c, "Pay at the shop is only for orders you pick up. Choose M-Pesa to have your order delivered.")
		return
	}
	if in.PaymentMethod == "mpesa" {
		phone, valid = service.NormalizeKenyanPhone(in.MpesaPhone)
		if !valid {
			bad(c, "Enter a valid Kenyan M-Pesa phone number")
			return
		}
		in.MpesaPhone = phone
	}
	doc, err := a.cart.FindCart(c, false)
	if err != nil {
		internal(c, err)
		return
	}
	if doc == nil || len(doc.Items) == 0 {
		failure(c, 409, "CONFLICT", "Cart is empty")
		return
	}
	priced, lines, err := a.cart.PricedCart(c, doc, in.DeliveryOptionID)
	if err != nil {
		internal(c, err)
		return
	}
	if priced["isCheckoutable"] != true {
		failure(c, 409, "CONFLICT", "Cart has unavailable items")
		return
	}
	items := []orderItem{}
	subtotal := 0
	for _, line := range lines {
		pid, _ := bson.ObjectIDFromHex(line["productId"].(string))
		vid, _ := bson.ObjectIDFromHex(line["variantId"].(string))
		price := line["unitPrice"].(int)
		qty := line["quantity"].(int)
		attrs := []bson.M{}
		for _, v := range line["attributes"].([]bson.M) {
			attrs = append(attrs, v)
		}
		i := orderItem{ID: bson.NewObjectID(), Product: pid, Variant: vid, SKU: line["sku"].(string), Name: line["name"].(string), Brand: line["brand"].(string), Slug: line["slug"].(string), ImageURL: line["imageUrl"].(string), Attributes: attrs, UnitPrice: price, ListPrice: price, Quantity: qty, LineTotal: price * qty, OnRequest: line["isOnRequest"].(bool)}
		subtotal += i.LineTotal
		items = append(items, i)
	}
	if !service.MeetsDeliveryMinimum(subtotal, option) {
		bad(c, service.DeliveryMinimumMessage(option))
		return
	}
	// The buying price at the time of sale, for profit records.
	if err = a.snapshotCosts(c.Request.Context(), items); err != nil {
		internal(c, err)
		return
	}
	// Once stock is reserved, complete the order even if the buyer closes the
	// browser. Otherwise a cancelled request can leave a reservation behind.
	checkoutCtx, finishCheckout := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 55*time.Second)
	defer finishCheckout()
	orderID := bson.NewObjectID()
	if err = a.inventory.Reserve(checkoutCtx, orderID, stockLines(items)); err != nil {
		if errors.Is(err, service.ErrInsufficientStock) {
			failure(c, 409, "CONFLICT", "An item sold out during checkout")
			return
		}
		internal(c, err)
		return
	}
	releaseCheckout := func() {
		if err := a.inventory.Release(checkoutCtx, orderID, stockLines(items), "Checkout did not complete"); err != nil {
			slog.Error("releasing stock of an unfinished checkout", "order", orderID.Hex(), "error", err)
		}
	}
	reference, err := newReference()
	if err != nil {
		releaseCheckout()
		internal(c, err)
		return
	}
	fee := deliveryFee(subtotal, option)
	now := time.Now().UTC()
	payment := orderPayment{Method: in.PaymentMethod, Status: "pending", Phone: in.MpesaPhone}
	o := Order{ID: orderID, Reference: reference, CheckoutKey: checkoutKey, User: currentUser(c).ID, Email: currentUser(c).Email, Items: items, Totals: orderTotals{Subtotal: subtotal, DeliveryFee: fee, Total: subtotal + fee, VATIncluded: vatIncluded(subtotal + fee)}, Delivery: orderDelivery{OptionID: option.ID, Label: option.Label, ETA: option.ETA, Fee: fee, IsPickup: option.IsPickup, Address: in.Address}, Payment: payment, Status: "pending", Timeline: []orderEvent{{Status: "pending", At: now, Note: "Order placed"}}, StockCommitted: true, CreatedAt: now, UpdatedAt: now}
	if _, err = a.collection("orders").InsertOne(checkoutCtx, o); err != nil {
		releaseCheckout()
		if mongo.IsDuplicateKeyError(err) {
			if existing, found, lookupErr := a.previousCheckout(c, checkoutKey); lookupErr == nil && found {
				success(c, http.StatusOK, gin.H{"order": existing.public(), "payment": paymentAcknowledgement(existing)})
				return
			}
			failure(c, 409, "CONFLICT", "Could not allocate order reference")
			return
		}
		internal(c, err)
		return
	}
	a.recordSale(checkoutCtx, items, false)
	// A convenience for next time: the order stands even if this fails.
	if err := a.identity.RememberAddress(checkoutCtx, o.User, in.Address); err != nil {
		slog.Error("saving the checkout address", "order", o.Reference, "error", err)
	}
	if in.PaymentMethod == "mpesa" {
		if o, err = a.promptPayment(checkoutCtx, o, in.MpesaPhone, "checkout"); err != nil {
			internal(c, err)
			return
		}
	}
	if o.Payment.Status != "failed" {
		doc.Items = []cart.CartItem{}
		_, _ = a.collection("carts").UpdateByID(checkoutCtx, doc.ID, bson.M{"$set": bson.M{"items": bson.A{}, "updatedAt": time.Now().UTC()}})
	}
	success(c, http.StatusCreated, gin.H{"order": o.public(), "payment": paymentAcknowledgement(o)})
}

// promptPayment sends the M-Pesa prompt for a placed order and records the
// outcome: the prompt's checkout ID, or a failure that cancels the order and
// returns its stock, or a review when the gateway's answer was ambiguous. It
// returns the order as stored afterwards. source names who asked, for the
// payment history: checkout or till.
func (a *Handler) promptPayment(ctx context.Context, o Order, phone, source string) (Order, error) {
	accepted, pushErr := a.daraja.Push(ctx, o.Totals.Total, phone, o.Reference)
	pushedAt := time.Now().UTC()
	var err error
	if pushErr != nil {
		var gatewayErr *service.DarajaError
		uncertain := errors.As(pushErr, &gatewayErr) && gatewayErr.Ambiguous
		// Only this request has seen the order, but the status condition keeps
		// a reconciler that ran unusually late from being overwritten.
		pending := bson.M{"_id": o.ID, "payment.status": "pending"}
		if uncertain {
			event := paymentEvent{Type: "needs_review", At: pushedAt, Message: pushUnknownReason, Source: source, Detail: pushErr.Error()}
			_, err = a.collection("orders").UpdateOne(ctx, pending, bson.M{"$set": bson.M{"payment.status": "needs_review", "payment.reviewKind": reviewPushUnknown, "payment.failureReason": pushUnknownReason, "updatedAt": pushedAt}, "$push": bson.M{"payment.events": event}})
		} else {
			reason := service.PushFailureMessage(pushErr)
			note := "Payment not completed: " + reason
			event := paymentEvent{Type: "prompt_failed", At: pushedAt, Message: reason, Source: source, Detail: pushErr.Error()}
			if gatewayErr != nil {
				event.Code = gatewayErr.Code
			}
			timeline := append(o.Timeline, orderEvent{Status: "cancelled", At: pushedAt, Note: note})
			_, err = a.collection("orders").UpdateOne(ctx, pending, bson.M{"$set": bson.M{"payment.status": "failed", "payment.failureReason": reason, "status": "cancelled", "cancelledAt": pushedAt, "cancellationReason": note, "timeline": timeline, "updatedAt": pushedAt}, "$push": bson.M{"payment.events": event}})
			if err == nil {
				err = a.finishRestock(ctx, o)
			}
		}
		if err != nil {
			return o, err
		}
	} else {
		event := paymentEvent{Type: "prompt_sent", At: pushedAt, Message: "M-Pesa prompt sent to " + phone + ".", Source: source, Detail: accepted.CustomerMessage}
		_, err = a.collection("orders").UpdateOne(ctx, bson.M{"_id": o.ID, "payment.providerRef": optional("")}, bson.M{"$set": bson.M{"payment.providerRef": accepted.CheckoutRequestID, "payment.merchantRequestId": accepted.MerchantRequestID, "payment.promptedAt": pushedAt}, "$push": bson.M{"payment.events": event}})
		if err != nil {
			return o, err
		}
		if err := a.applyStoredSTKCallback(ctx, accepted.CheckoutRequestID); err != nil {
			return o, err
		}
	}
	err = a.collection("orders").FindOne(ctx, bson.M{"_id": o.ID}).Decode(&o)
	return o, err
}
