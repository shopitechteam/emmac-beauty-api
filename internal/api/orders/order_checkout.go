package orders

import (
	"context"
	"errors"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/cart"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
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
			message = "M-Pesa could not confirm the prompt. Please wait while we verify your payment."
		} else if o.Payment.Status == "failed" {
			message = "M-Pesa could not start this payment. Your cart is ready to retry."
		} else if o.Payment.Status == "paid" {
			message = "M-Pesa payment confirmed."
		}
		return gin.H{"accepted": accepted, "message": message, "isStubbed": false}
	}
	return gin.H{"accepted": true, "message": "Cash on delivery — pay when your order arrives", "isStubbed": false}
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
		i := orderItem{ID: bson.NewObjectID(), Product: pid, Variant: vid, SKU: line["sku"].(string), Name: line["name"].(string), Brand: line["brand"].(string), Slug: line["slug"].(string), ImageURL: line["imageUrl"].(string), Attributes: attrs, UnitPrice: price, Quantity: qty, LineTotal: price * qty, OnRequest: line["isOnRequest"].(bool)}
		subtotal += i.LineTotal
		items = append(items, i)
	}
	// Once stock is reserved, complete the order even if the buyer closes the
	// browser. Otherwise a cancelled request can leave a reservation behind.
	checkoutCtx, finishCheckout := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 55*time.Second)
	defer finishCheckout()
	if err = a.inventory.Reserve(checkoutCtx, stockLines(items)); err != nil {
		failure(c, 409, "CONFLICT", "An item sold out during checkout")
		return
	}
	reference, err := newReference()
	if err != nil {
		_ = a.inventory.Release(checkoutCtx, stockLines(items))
		internal(c, err)
		return
	}
	fee := deliveryFee(subtotal, option)
	now := time.Now().UTC()
	payment := orderPayment{Method: in.PaymentMethod, Status: "pending", Phone: in.MpesaPhone}
	o := Order{ID: bson.NewObjectID(), Reference: reference, CheckoutKey: checkoutKey, User: currentUser(c).ID, Email: currentUser(c).Email, Items: items, Totals: orderTotals{Subtotal: subtotal, DeliveryFee: fee, Total: subtotal + fee, VATIncluded: vatIncluded(subtotal + fee)}, Delivery: orderDelivery{OptionID: option.ID, Label: option.Label, ETA: option.ETA, Fee: fee, IsPickup: option.IsPickup, Address: in.Address}, Payment: payment, Status: "pending", Timeline: []orderEvent{{Status: "pending", At: now, Note: "Order placed"}}, StockCommitted: true, CreatedAt: now, UpdatedAt: now}
	if _, err = a.collection("orders").InsertOne(checkoutCtx, o); err != nil {
		_ = a.inventory.Release(checkoutCtx, stockLines(items))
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
	if in.PaymentMethod == "mpesa" {
		accepted, pushErr := a.daraja.Push(checkoutCtx, o.Totals.Total, in.MpesaPhone, o.Reference)
		if pushErr != nil {
			var gatewayErr *service.DarajaError
			uncertain := errors.As(pushErr, &gatewayErr) && gatewayErr.Ambiguous
			if uncertain {
				o.Payment.Status = "needs_review"
				o.Payment.FailureReason = "STK push result is unknown; verify before retrying"
				_, err = a.collection("orders").UpdateByID(checkoutCtx, o.ID, bson.M{"$set": bson.M{"payment.status": o.Payment.Status, "payment.failureReason": o.Payment.FailureReason}})
			} else {
				o.Payment.Status = "failed"
				o.Payment.FailureReason = "Daraja rejected the STK push"
				o.Status = "cancelled"
				_, err = a.collection("orders").UpdateByID(checkoutCtx, o.ID, bson.M{"$set": bson.M{"payment.status": o.Payment.Status, "payment.failureReason": o.Payment.FailureReason, "status": "cancelled", "cancelledAt": time.Now().UTC()}})
				if err == nil {
					err = a.finishRestock(checkoutCtx, o)
				}
			}
			if err != nil {
				internal(c, err)
				return
			}
		} else {
			o.Payment.ProviderRef = accepted.CheckoutRequestID
			o.Payment.MerchantRequestID = accepted.MerchantRequestID
			_, err = a.collection("orders").UpdateByID(checkoutCtx, o.ID, bson.M{"$set": bson.M{"payment.providerRef": accepted.CheckoutRequestID, "payment.merchantRequestId": accepted.MerchantRequestID}})
			if err != nil {
				internal(c, err)
				return
			}
			if err := a.applyStoredSTKCallback(checkoutCtx, accepted.CheckoutRequestID); err != nil {
				internal(c, err)
				return
			}
			_ = a.collection("orders").FindOne(checkoutCtx, bson.M{"_id": o.ID}).Decode(&o)
		}
	}
	if o.Payment.Status != "failed" {
		doc.Items = []cart.CartItem{}
		_, _ = a.collection("carts").UpdateByID(checkoutCtx, doc.ID, bson.M{"$set": bson.M{"items": bson.A{}, "updatedAt": time.Now().UTC()}})
	}
	success(c, http.StatusCreated, gin.H{"order": o.public(), "payment": paymentAcknowledgement(o)})
}
