package orders

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Fulfilment is the staff side of an order after it is placed: correcting
// delivery details, recording failed deliveries, taking returns, sending
// refunds, and notes. Every write is pinned to the order as it was read
// (its updatedAt), so a double click or two staff at once change it once and
// the second is told to reload.

func (a *Handler) loadOrder(c *gin.Context) (Order, bool) {
	id, ok := idParam(c)
	if !ok {
		return Order{}, false
	}
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Order")
		return o, false
	}
	if err != nil {
		internal(c, err)
		return o, false
	}
	return o, true
}

// asRead matches the order only if nobody changed it since it was read.
func asRead(o Order) bson.M {
	if o.UpdatedAt.IsZero() {
		return bson.M{"_id": o.ID, "updatedAt": bson.M{"$in": bson.A{nil}}}
	}
	return bson.M{"_id": o.ID, "updatedAt": o.UpdatedAt}
}

func activity(by staff, kind, message string, at time.Time) activityEntry {
	return activityEntry{ID: bson.NewObjectID(), Kind: kind, Message: message, By: by.ID, ByName: by.Name, At: at}
}

// save applies update to the order as it was read and returns it as it is now.
func (a *Handler) save(ctx context.Context, o Order, update bson.M) (Order, error) {
	res, err := a.collection("orders").UpdateOne(ctx, asRead(o), update)
	if err != nil {
		return o, err
	}
	if res.MatchedCount == 0 {
		return o, conflict("Order changed; reload and retry")
	}
	var fresh Order
	err = a.collection("orders").FindOne(ctx, bson.M{"_id": o.ID}).Decode(&fresh)
	return fresh, err
}

func (a *Handler) addNote(c *gin.Context) {
	o, ok := a.loadOrder(c)
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	_ = c.ShouldBindJSON(&in)
	body := strings.TrimSpace(in.Body)
	if body == "" || len(body) > 1000 {
		bad(c, "Write a note of up to 1000 characters")
		return
	}
	now := time.Now().UTC()
	// A note changes nothing about the order, so it is not pinned: staff
	// writing notes at once all keep theirs.
	_, err := a.collection("orders").UpdateByID(c.Request.Context(), o.ID, bson.M{"$push": bson.M{"activity": activity(staffOf(c), "note", body, now)}, "$set": bson.M{"updatedAt": now}})
	if err == nil {
		err = a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": o.ID}).Decode(&o)
	}
	a.respond(c, o, err)
}

type addressInput struct {
	FirstName   *string `json:"firstName"`
	LastName    *string `json:"lastName"`
	Phone       *string `json:"phone"`
	AddressLine *string `json:"addressLine"`
	Town        *string `json:"town"`
	County      *string `json:"county"`
	Notes       *string `json:"notes"`
}

var addressLabels = map[string]string{"firstName": "first name", "lastName": "last name", "phone": "phone", "addressLine": "address", "town": "town", "county": "county", "notes": "delivery notes"}

// editDelivery corrects who receives an order and where, before it leaves the
// shop, and the dispatch details while it is out. The delivery fee stays what
// the customer was charged.
func (a *Handler) editDelivery(c *gin.Context) {
	o, ok := a.loadOrder(c)
	if !ok {
		return
	}
	var in struct {
		Address  *addressInput  `json:"address"`
		Shipment *shipmentInput `json:"shipment"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Address == nil && in.Shipment == nil {
		bad(c, "Send the address or shipment details to change")
		return
	}
	set := bson.M{}
	changes := []string{}
	if in.Address != nil {
		open := o.Status == "pending" || o.Status == "processing"
		fields := map[string]*string{"firstName": in.Address.FirstName, "lastName": in.Address.LastName, "phone": in.Address.Phone, "addressLine": in.Address.AddressLine, "town": in.Address.Town, "county": in.Address.County, "notes": in.Address.Notes}
		for _, field := range []string{"firstName", "lastName", "phone", "addressLine", "town", "county", "notes"} {
			value := fields[field]
			if value == nil {
				continue
			}
			next := strings.TrimSpace(*value)
			if next == stringOf(o.Delivery.Address[field]) {
				continue
			}
			// Once an order is out, only what helps the rider reach the customer
			// can change.
			if !open && !(o.Status == "shipped" && (field == "phone" || field == "notes")) {
				failure(c, 409, "CONFLICT", "The "+addressLabels[field]+" cannot change once the order has left the shop")
				return
			}
			switch field {
			case "notes":
				if len(next) > 500 {
					bad(c, "Keep delivery notes under 500 characters")
					return
				}
			case "phone":
				normal, valid := service.NormalizeKenyanPhone(next)
				if !valid {
					bad(c, "Enter a valid Kenyan phone number")
					return
				}
				next = normal
				if next == stringOf(o.Delivery.Address[field]) {
					continue
				}
			default:
				if next == "" || len(next) > 120 {
					bad(c, "The "+addressLabels[field]+" is required and must be under 120 characters")
					return
				}
			}
			if field == "county" && !o.Delivery.IsPickup {
				option, found := findOption(o.Delivery.OptionID)
				if found && !service.DeliveryAvailable(option, next) {
					bad(c, o.Delivery.Label+" does not deliver to "+next+". Cancel and ask the customer to order again with another option.")
					return
				}
			}
			set["delivery.address."+field] = next
			changes = append(changes, fmt.Sprintf("%s from %q to %q", addressLabels[field], stringOf(o.Delivery.Address[field]), next))
		}
	}
	if in.Shipment != nil {
		if o.Status != "shipped" || o.Delivery.IsPickup {
			failure(c, 409, "CONFLICT", "Dispatch details can change only while a delivery is on its way")
			return
		}
		next, err := in.Shipment.clean()
		if err != nil {
			a.respond(c, o, err)
			return
		}
		current := shipment{}
		if o.Delivery.Shipment != nil {
			current = *o.Delivery.Shipment
		}
		next.DispatchedAt = current.DispatchedAt
		if next != current {
			set["delivery.shipment"] = next
			set["delivery.trackingNumber"] = next.TrackingNumber
			changes = append(changes, "dispatch details to "+describeShipment(next))
		}
	}
	if len(changes) == 0 {
		bad(c, "Nothing to change")
		return
	}
	now := time.Now().UTC()
	set["updatedAt"] = now
	entry := activity(staffOf(c), "edit", "Changed "+strings.Join(changes, "; ")+".", now)
	o, err := a.save(c.Request.Context(), o, bson.M{"$set": set, "$push": bson.M{"activity": entry}})
	a.respond(c, o, err)
}

func describeShipment(s shipment) string {
	parts := []string{}
	for _, p := range []string{s.Carrier, s.RiderName, s.RiderPhone} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if s.TrackingNumber != "" {
		parts = append(parts, "tracking "+s.TrackingNumber)
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// Failed delivery reasons, worded for the customer.
var attemptReasons = map[string]string{
	"unreachable":   "Our rider could not reach you on the phone.",
	"not_home":      "Nobody was available to receive the order.",
	"wrong_address": "Our rider could not find the delivery address.",
	"refused":       "The order was refused at delivery.",
	"rescheduled":   "Delivery was moved to another time at your request.",
	"other":         "We could not complete the delivery.",
}

// recordAttempt notes a delivery that did not reach the customer. The order
// stays out for delivery: staff try again, or take it back as a return.
func (a *Handler) recordAttempt(c *gin.Context) {
	o, ok := a.loadOrder(c)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}
	_ = c.ShouldBindJSON(&in)
	message, known := attemptReasons[in.Reason]
	note := strings.TrimSpace(in.Note)
	if !known || in.Reason == "other" && note == "" || len(note) > 500 {
		bad(c, "Choose why the delivery failed, and describe it when the reason is other")
		return
	}
	if o.Status != "shipped" || o.Delivery.IsPickup {
		failure(c, 409, "CONFLICT", "Only an order out for delivery can have a failed delivery")
		return
	}
	now := time.Now().UTC()
	attempt := deliveryAttempt{At: now, Reason: in.Reason, Message: message, Note: note}
	log := fmt.Sprintf("Delivery attempt %d failed: %s", len(o.Delivery.Attempts)+1, strings.TrimSuffix(message, "."))
	if note != "" {
		log += " (" + note + ")"
	}
	entry := activity(staffOf(c), "attempt", log+".", now)
	o, err := a.save(c.Request.Context(), o, bson.M{"$set": bson.M{"updatedAt": now}, "$push": bson.M{"delivery.attempts": attempt, "activity": entry}})
	a.respond(c, o, err)
}

// recordReturn takes back units of an order that left the shop: refused at
// the door, never collected, or brought back after delivery. When every unit
// is back the order is returned. Money the customer paid for returned units
// becomes a refund due; restocked units go back on sale through the ledger.
func (a *Handler) recordReturn(c *gin.Context) {
	o, ok := a.loadOrder(c)
	if !ok {
		return
	}
	var in struct {
		Lines []struct {
			ItemID   string `json:"itemId"`
			Quantity int    `json:"quantity"`
		} `json:"lines"`
		Reason  string `json:"reason"`
		Restock bool   `json:"restock"`
	}
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid return")
		return
	}
	reason := strings.TrimSpace(in.Reason)
	if len(reason) < 3 || len(reason) > 500 {
		bad(c, "Say why the items came back")
		return
	}
	if o.Status != "shipped" && o.Status != "delivered" {
		failure(c, 409, "CONFLICT", "Only an order that left the shop can be returned; cancel it instead")
		return
	}
	returned := map[bson.ObjectID]int{}
	for _, r := range o.Returns {
		for _, l := range r.Lines {
			returned[l.Item] += l.Quantity
		}
	}
	byID := map[string]orderItem{}
	for _, item := range o.Items {
		byID[item.ID.Hex()] = item
	}
	ret := orderReturn{ID: bson.NewObjectID(), Reason: reason, Restock: in.Restock}
	if len(in.Lines) == 0 {
		// No lines: everything not yet returned.
		for _, item := range o.Items {
			if left := item.Quantity - returned[item.ID]; left > 0 {
				ret.Lines = append(ret.Lines, returnLine{Item: item.ID, Quantity: left, Amount: left * item.UnitPrice})
			}
		}
	}
	seen := map[string]bool{}
	for _, line := range in.Lines {
		item, found := byID[line.ItemID]
		if !found || seen[line.ItemID] {
			bad(c, "Each returned item must be a line of this order, listed once")
			return
		}
		seen[line.ItemID] = true
		if line.Quantity < 1 || line.Quantity > item.Quantity-returned[item.ID] {
			bad(c, fmt.Sprintf("%s: return between 1 and %d", item.Name, item.Quantity-returned[item.ID]))
			return
		}
		ret.Lines = append(ret.Lines, returnLine{Item: item.ID, Quantity: line.Quantity, Amount: line.Quantity * item.UnitPrice})
	}
	if len(ret.Lines) == 0 {
		failure(c, 409, "CONFLICT", "Everything in this order is already returned")
		return
	}
	for _, l := range ret.Lines {
		ret.Amount += l.Amount
		returned[l.Item] += l.Quantity
	}
	all := true
	for _, item := range o.Items {
		if returned[item.ID] < item.Quantity {
			all = false
		}
	}
	// Units must have left stock before they can come back into it.
	if o.StockCommitted && !o.StockFulfilled {
		if err := a.finishFulfilment(c.Request.Context(), o); err != nil {
			internal(c, err)
			return
		}
	}
	now := time.Now().UTC()
	by := staffOf(c)
	ret.At, ret.By, ret.ByName = now, by.ID, by.Name
	set := bson.M{"updatedAt": now}
	push := bson.M{"returns": ret}
	owed := 0
	if o.Payment.Status == "paid" {
		owed = ret.Amount
		// An order that never reached the customer owes back its delivery fee too.
		if all && o.Status == "shipped" {
			owed += o.Totals.DeliveryFee
		}
		if most := o.Totals.Total - o.Payment.RefundedTotal - o.RefundDue; owed > most {
			owed = max(most, 0)
		}
		set["refundDue"] = o.RefundDue + owed
	}
	units := 0
	for _, l := range ret.Lines {
		units += l.Quantity
	}
	log := fmt.Sprintf("%d unit%s returned (%s): %s.", units, plural(units), service.KES(ret.Amount), reason)
	if in.Restock {
		log += " Put back on the shelf."
	} else {
		log += " Not restocked."
	}
	if owed > 0 {
		log += " Refund of " + service.KES(owed) + " due."
	}
	push["activity"] = activity(by, "return", log, now)
	if all {
		set["status"] = "returned"
		push["timeline"] = orderEvent{Status: "returned", At: now, Note: reason, By: by.ID, ByName: by.Name}
	}
	saved, err := a.save(c.Request.Context(), o, bson.M{"$set": set, "$push": push})
	if err != nil {
		a.respond(c, o, err)
		return
	}
	if err := a.finishReturn(c.Request.Context(), saved, ret); err != nil {
		internal(c, err)
		return
	}
	err = a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": o.ID}).Decode(&saved)
	a.respond(c, saved, err)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// finishReturn puts a return's units back on sale, if staff chose to, and
// takes them out of the product's sales. It runs after the return is saved;
// ReconcilePendingRestocks finishes one an interruption left undone.
func (a *Handler) finishReturn(ctx context.Context, o Order, ret orderReturn) error {
	if !ret.Restock || ret.Restocked {
		return nil
	}
	items := map[bson.ObjectID]orderItem{}
	for _, item := range o.Items {
		items[item.ID] = item
	}
	lines := []service.StockLine{}
	sold := []orderItem{}
	for _, l := range ret.Lines {
		item := items[l.Item]
		lines = append(lines, service.StockLine{ID: item.ID, ProductID: item.Product, VariantID: item.Variant, Quantity: l.Quantity})
		item.Quantity, item.LineTotal = l.Quantity, l.Amount
		sold = append(sold, item)
	}
	if err := a.inventory.Restock(ctx, o.ID, ret.ID, lines, "Returned: "+ret.Reason); err != nil {
		return err
	}
	res, err := a.collection("orders").UpdateOne(ctx, bson.M{"_id": o.ID, "returns": bson.M{"$elemMatch": bson.M{"_id": ret.ID, "restocked": false}}}, bson.M{"$set": bson.M{"returns.$.restocked": true}})
	if err == nil && res.ModifiedCount > 0 {
		a.recordSale(ctx, sold, true)
	}
	return err
}

// recordRefund records money sent back to the customer. Emmac sends M-Pesa
// refunds from the business account (or cash at the counter) and records them
// here with the transaction code, so the customer sees the refund on their
// order and the amount still due goes down.
func (a *Handler) recordRefund(c *gin.Context) {
	o, ok := a.loadOrder(c)
	if !ok {
		return
	}
	var in struct {
		Amount    int    `json:"amount"`
		Method    string `json:"method"`
		Reference string `json:"reference"`
		Note      string `json:"note"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Method != "mpesa" && in.Method != "cash" {
		bad(c, "Choose how the refund was sent: M-Pesa or cash")
		return
	}
	reference := strings.ToUpper(strings.TrimSpace(in.Reference))
	note := strings.TrimSpace(in.Note)
	if in.Method == "mpesa" && (len(reference) < 8 || len(reference) > 20) {
		bad(c, "Enter the M-Pesa transaction code of the refund")
		return
	}
	if len(reference) > 40 || len(note) > 500 {
		bad(c, "Keep the reference under 40 and the note under 500 characters")
		return
	}
	if o.RefundDue <= 0 {
		failure(c, 409, "CONFLICT", "No refund is due on this order")
		return
	}
	if in.Amount < 1 || in.Amount > o.RefundDue {
		bad(c, "Refund between KES 1 and "+service.KES(o.RefundDue))
		return
	}
	now := time.Now().UTC()
	by := staffOf(c)
	r := refund{ID: bson.NewObjectID(), Amount: in.Amount, Method: in.Method, Reference: reference, Note: note, At: now, By: by.ID, ByName: by.Name}
	message := "Refund of " + service.KES(in.Amount) + " sent to your M-Pesa. Transaction " + reference + "."
	if in.Method == "cash" {
		message = "Refund of " + service.KES(in.Amount) + " paid to you in cash at our shop."
	}
	event := paymentEvent{Type: "refund", At: now, Message: message, Source: "staff:" + by.ID.Hex(), Detail: note}
	log := "Refund of " + service.KES(in.Amount) + " recorded (" + map[string]string{"mpesa": "M-Pesa " + reference, "cash": "cash"}[in.Method] + ")."
	if left := o.RefundDue - in.Amount; left > 0 {
		log += " " + service.KES(left) + " still due."
	}
	o, err := a.save(c.Request.Context(), o, bson.M{
		"$set":  bson.M{"updatedAt": now},
		"$inc":  bson.M{"refundDue": -in.Amount, "payment.refundedTotal": in.Amount},
		"$push": bson.M{"payment.refunds": r, "payment.events": event, "activity": activity(by, "refund", log, now)},
	})
	a.respond(c, o, err)
}

// bulkStatus moves several orders at once, such as everything packed this
// morning to out for delivery. Each order is changed or refused on its own.
func (a *Handler) bulkStatus(c *gin.Context) {
	var in struct {
		IDs    []string `json:"ids"`
		Status string   `json:"status"`
		Note   string   `json:"note"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.IDs) == 0 || len(in.IDs) > 50 {
		bad(c, "Choose between 1 and 50 orders")
		return
	}
	switch in.Status {
	case "processing", "shipped", "delivered", "cancelled":
	default:
		bad(c, "Choose a status: processing, shipped, delivered or cancelled")
		return
	}
	by := staffOf(c)
	results := []gin.H{}
	succeeded := 0
	seen := map[string]bool{}
	for _, raw := range in.IDs {
		if seen[raw] {
			continue
		}
		seen[raw] = true
		result := gin.H{"id": raw, "ok": false}
		results = append(results, result)
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			result["error"] = "Not an order id"
			continue
		}
		var o Order
		if err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o); err != nil {
			result["error"] = "Order not found"
			continue
		}
		result["reference"] = o.Reference
		if o.Status == in.Status {
			result["ok"], result["status"] = true, o.Status
			succeeded++
			continue
		}
		o, err = a.applyStatus(c.Request.Context(), o, statusChange{To: in.Status, Note: in.Note, By: by})
		if err != nil {
			var refused *actionError
			if !errors.As(err, &refused) {
				internal(c, err)
				return
			}
			result["error"] = refused.message
			continue
		}
		result["ok"], result["status"] = true, o.Status
		succeeded++
	}
	success(c, 200, gin.H{"results": results, "succeeded": succeeded, "failed": len(results) - succeeded})
}
