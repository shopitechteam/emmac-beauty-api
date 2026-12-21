package orders

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The till: sales rung up in the shop. A shop sale is an order like an online
// one, so it shares the stock ledger, the M-Pesa flow and the records:
//
//   - cash, or M-Pesa paid straight to the shop's till (the customer reads out
//     the code): paid at once, handed over, stock taken off the shelf.
//   - an M-Pesa prompt: the order waits as pending with its stock reserved;
//     when M-Pesa confirms, it is handed over and the stock leaves the shelf.
//     If the prompt fails, the sale is cancelled and the stock goes back.
//
// Prices are agreed at the counter: each line keeps the RRP it was listed at,
// the price the customer paid, and the buying price, for discount and profit.

var (
	mpesaCodePattern    = regexp.MustCompile(`^[A-Z0-9]{8,12}$`)
	receiptTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{20,64}$`)
)

const tillKeyPrefix = "till:"

type saleLineInput struct {
	ProductID string `json:"productId"`
	VariantID string `json:"variantId"`
	Quantity  int    `json:"quantity"`
	// UnitPrice is the price agreed with the customer; left out, it is the RRP.
	UnitPrice *int `json:"unitPrice"`
}

type saleInput struct {
	Lines    []saleLineInput `json:"lines"`
	Customer struct {
		Name  string `json:"name"`
		Phone string `json:"phone"`
		Email string `json:"email"`
	} `json:"customer"`
	Payment struct {
		Method   string `json:"method"`   // cash or mpesa
		Phone    string `json:"phone"`    // where the M-Pesa prompt goes
		Receipt  string `json:"receipt"`  // M-Pesa code, when the customer paid the till directly
		Tendered int    `json:"tendered"` // cash handed over, to work out change
	} `json:"payment"`
	Note string `json:"note"`
}

func newReceiptToken() (string, error) {
	buffer := make([]byte, 18)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func (a *Handler) previousSale(ctx context.Context, key string) (Order, bool, error) {
	var existing Order
	err := a.collection("orders").FindOne(ctx, bson.M{"user": bson.ObjectID{}, "checkoutKey": tillKeyPrefix + key}).Decode(&existing)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return Order{}, false, nil
	}
	return existing, err == nil, err
}

func (a *Handler) createSale(c *gin.Context) {
	key := c.GetHeader("Idempotency-Key")
	if !checkoutKeyPattern.MatchString(key) {
		bad(c, "Idempotency-Key must be 8–128 letters, numbers, dots, colons, underscores or hyphens")
		return
	}
	if existing, found, err := a.previousSale(c.Request.Context(), key); err != nil {
		internal(c, err)
		return
	} else if found {
		success(c, http.StatusOK, existing.admin())
		return
	}
	var in saleInput
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid sale")
		return
	}
	if len(in.Lines) == 0 || len(in.Lines) > 60 {
		bad(c, "Add between 1 and 60 items to the sale")
		return
	}

	// Who is buying. Everything is optional; a phone number is checked.
	name := strings.TrimSpace(in.Customer.Name)
	email := strings.ToLower(strings.TrimSpace(in.Customer.Email))
	if len(name) > 80 || len(email) > 120 || email != "" && !strings.Contains(email, "@") {
		bad(c, "Check the customer's name and email")
		return
	}
	phone := ""
	if raw := strings.TrimSpace(in.Customer.Phone); raw != "" {
		normal, ok := service.NormalizeKenyanPhone(raw)
		if !ok {
			bad(c, "Enter a valid Kenyan phone number for the customer")
			return
		}
		phone = normal
	}
	note := strings.TrimSpace(in.Note)
	if len(note) > 500 {
		bad(c, "Keep the note under 500 characters")
		return
	}

	// How they pay.
	method := in.Payment.Method
	tillCode := strings.ToUpper(strings.TrimSpace(in.Payment.Receipt))
	promptPhone := ""
	switch {
	case method == "cash":
		if in.Payment.Tendered < 0 {
			bad(c, "Cash given cannot be negative")
			return
		}
	case method == "mpesa" && tillCode != "":
		if !mpesaCodePattern.MatchString(tillCode) {
			bad(c, "Enter the M-Pesa code from the customer's message, like SLK4H7Q2XZ")
			return
		}
	case method == "mpesa":
		normal, ok := service.NormalizeKenyanPhone(in.Payment.Phone)
		if !ok {
			bad(c, "Enter the customer's M-Pesa phone number")
			return
		}
		if a.daraja == nil || !a.daraja.Ready() {
			failure(c, 503, "SERVICE_UNAVAILABLE", "M-Pesa prompts are not set up on this API. Take cash, or the M-Pesa code if the customer paid the till.")
			return
		}
		promptPhone = normal
		if phone == "" {
			phone = normal
		}
	default:
		bad(c, "Choose cash or M-Pesa")
		return
	}

	// What they buy, at what price.
	ids := []bson.ObjectID{}
	for _, line := range in.Lines {
		id, err := bson.ObjectIDFromHex(line.ProductID)
		if err != nil {
			bad(c, "Unknown product in the sale")
			return
		}
		ids = append(ids, id)
	}
	ctx := c.Request.Context()
	products, err := a.loadProducts(ctx, ids)
	if err != nil {
		internal(c, err)
		return
	}
	storage := service.NewStorage(a.cfg)
	items := []orderItem{}
	wanted := map[bson.ObjectID]int{}
	subtotal, saved := 0, 0
	for _, line := range in.Lines {
		pid, _ := bson.ObjectIDFromHex(line.ProductID)
		vid, err := bson.ObjectIDFromHex(line.VariantID)
		p, found := products[pid]
		v, hasVariant := p.variant(vid)
		if err != nil || !found || !hasVariant || !v.IsActive || p.Status == "archived" {
			failure(c, 409, "CONFLICT", "An item in the sale is no longer in the catalogue. Remove it and add it again.")
			return
		}
		if line.Quantity < 1 || line.Quantity > 999 {
			bad(c, fmt.Sprintf("Quantity for %s must be from 1 to 999", p.Name))
			return
		}
		price := v.Price
		if line.UnitPrice != nil {
			price = *line.UnitPrice
		}
		if price < 1 || price > 10_000_000 {
			bad(c, fmt.Sprintf("Enter a price of at least KES 1 for %s", p.Name))
			return
		}
		wanted[vid] += line.Quantity
		if wanted[vid] > v.Stock {
			label := p.Name
			if l := v.label(); l != "" {
				label += " (" + l + ")"
			}
			failure(c, 409, "CONFLICT", fmt.Sprintf("Only %d of %s in stock. If the shelf has more, update the count on the Inventory page first.", v.Stock, label))
			return
		}
		image := ""
		if len(v.ImageKeys) > 0 {
			image = storage.PublicURL(v.ImageKeys[0])
		}
		item := orderItem{ID: bson.NewObjectID(), Product: pid, Variant: vid, SKU: v.SKU, Name: p.Name, Brand: p.Brand, Slug: p.Slug, ImageURL: image, Attributes: v.Attributes, UnitPrice: price, ListPrice: v.Price, UnitCost: v.CostPrice, Quantity: line.Quantity, LineTotal: price * line.Quantity}
		if item.Attributes == nil {
			item.Attributes = []bson.M{}
		}
		if v.Price > price {
			saved += (v.Price - price) * line.Quantity
		}
		subtotal += item.LineTotal
		items = append(items, item)
	}
	total := subtotal
	if method == "cash" && in.Payment.Tendered > 0 && in.Payment.Tendered < total {
		bad(c, fmt.Sprintf("Cash given (%s) is less than the total (%s)", service.KES(in.Payment.Tendered), service.KES(total)))
		return
	}
	if tillCode != "" {
		var used Order
		err := a.collection("orders").FindOne(ctx, bson.M{"payment.receipt": tillCode, "status": bson.M{"$ne": "cancelled"}}).Decode(&used)
		if err == nil {
			failure(c, 409, "CONFLICT", "M-Pesa code "+tillCode+" is already recorded on "+used.Reference+". Check the code.")
			return
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			internal(c, err)
			return
		}
	}

	// From here the sale completes even if the till's connection drops.
	saleCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 55*time.Second)
	defer finish()
	orderID := bson.NewObjectID()
	if err := a.inventory.Reserve(saleCtx, orderID, stockLines(items)); err != nil {
		if errors.Is(err, service.ErrInsufficientStock) {
			failure(c, 409, "CONFLICT", "An item sold out while ringing up this sale. Check the quantities.")
			return
		}
		internal(c, err)
		return
	}
	release := func() {
		if err := a.inventory.Release(saleCtx, orderID, stockLines(items), "Sale did not complete"); err != nil {
			internal(c, err)
		}
	}
	reference, err := newReference()
	if err != nil {
		release()
		internal(c, err)
		return
	}
	token, err := newReceiptToken()
	if err != nil {
		release()
		internal(c, err)
		return
	}
	now := time.Now().UTC()
	seller := staffOf(c)
	o := Order{
		ID: orderID, Reference: reference, CheckoutKey: tillKeyPrefix + key, Email: email, Items: items,
		Totals:   orderTotals{Subtotal: subtotal, DiscountTotal: saved, Total: total, VATIncluded: vatIncluded(total)},
		Delivery: orderDelivery{OptionID: "in_store", Label: "Sold in shop", IsPickup: true, Address: bson.M{"firstName": name, "lastName": "", "phone": phone}},
		Status:   "pending", StockCommitted: true, Channel: channelShop, SoldBy: &person{ID: seller.ID, Name: seller.Name}, ReceiptToken: token,
		Timeline:  []orderEvent{{Status: "pending", At: now, Note: "Sale rung up at the till", By: seller.ID, ByName: seller.Name}},
		CreatedAt: now, UpdatedAt: now,
	}
	if note != "" {
		o.Activity = []activityEntry{{ID: bson.NewObjectID(), Kind: "note", Message: note, By: seller.ID, ByName: seller.Name, At: now}}
	}
	handOver := func(how string) {
		o.Status = "delivered"
		o.Payment.Status = "paid"
		o.Payment.PaidAt = &now
		o.Payment.ConfirmedVia = "till"
		o.Timeline = append(o.Timeline, orderEvent{Status: "delivered", At: now, Note: how, By: seller.ID, ByName: seller.Name})
	}
	switch {
	case method == "cash":
		o.Payment = orderPayment{Method: "cash", Tendered: in.Payment.Tendered}
		if in.Payment.Tendered > 0 {
			o.Payment.Change = in.Payment.Tendered - total
		}
		handOver("Paid in cash and handed over")
		o.Payment.Events = []paymentEvent{{Type: "paid", At: now, Message: "Paid " + service.KES(total) + " in cash.", Source: "till"}}
	case tillCode != "":
		o.Payment = orderPayment{Method: "mpesa", Phone: phone, Receipt: tillCode}
		handOver("Paid by M-Pesa to the shop and handed over")
		o.Payment.Events = []paymentEvent{{Type: "paid", At: now, Message: "Paid " + service.KES(total) + " by M-Pesa to the shop. Receipt " + tillCode + ".", Source: "till", Detail: "Code entered by " + seller.Name}}
	default:
		o.Payment = orderPayment{Method: "mpesa", Status: "pending", Phone: promptPhone}
	}
	if _, err := a.collection("orders").InsertOne(saleCtx, o); err != nil {
		release()
		if mongo.IsDuplicateKeyError(err) {
			if existing, found, lookupErr := a.previousSale(saleCtx, key); lookupErr == nil && found {
				success(c, http.StatusOK, existing.admin())
				return
			}
		}
		internal(c, err)
		return
	}
	a.recordSale(saleCtx, items, false)
	if o.Status == "delivered" {
		if err := a.finishFulfilment(saleCtx, o); err != nil {
			internal(c, err)
			return
		}
		o.StockFulfilled = true
	} else if o, err = a.promptPayment(saleCtx, o, promptPhone, "till"); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusCreated, o.admin())
}

// checkPayment asks M-Pesa about a pending prompt now, rather than waiting for
// its callback or the next reconciliation.
func (a *Handler) checkPayment(c *gin.Context) {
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
	if o.Payment.Method != "mpesa" || o.Payment.ProviderRef == "" || !autoSettles(o.Payment) {
		success(c, http.StatusOK, o.admin())
		return
	}
	result, err := a.daraja.Query(c.Request.Context(), o.Payment.ProviderRef)
	_, _ = a.collection("orders").UpdateByID(c.Request.Context(), o.ID, bson.M{"$set": bson.M{"payment.lastQueriedAt": time.Now().UTC()}})
	if err != nil {
		failure(c, 503, "PAYMENT_UNAVAILABLE", "M-Pesa could not be reached. Nothing has changed; try again in a moment.")
		return
	}
	if err := a.applyPaymentOutcome(c.Request.Context(), providerResult{CheckoutID: o.Payment.ProviderRef, State: result.State, Code: result.Code, Description: result.Description, Via: "query"}); err != nil {
		internal(c, err)
		return
	}
	if err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o); err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusOK, o.admin())
}

// receipt is the customer's copy of a shop sale, opened from the link sent by
// WhatsApp or SMS. It shows what was bought and paid, nothing staff-only.
func (a *Handler) receipt(c *gin.Context) {
	token := c.Param("token")
	if !receiptTokenPattern.MatchString(token) {
		notFound(c, "Receipt")
		return
	}
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"receiptToken": token}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Receipt")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	items := []gin.H{}
	for _, i := range o.Items {
		label := stockedVariant{Attributes: i.Attributes}.label()
		items = append(items, gin.H{"name": i.Name, "brand": i.Brand, "label": label, "quantity": i.Quantity, "unitPrice": i.UnitPrice, "listPrice": i.ListPrice, "lineTotal": i.LineTotal})
	}
	seller := ""
	if o.SoldBy != nil {
		seller = strings.Fields(o.SoldBy.Name + " ")[0]
	}
	success(c, http.StatusOK, gin.H{
		"reference": o.Reference, "status": o.Status, "createdAt": o.CreatedAt, "customerName": stringOf(o.Delivery.Address["firstName"]), "servedBy": seller,
		"items": items, "totals": o.Totals,
		"payment":       gin.H{"method": o.Payment.Method, "status": o.Payment.Status, "receipt": o.Payment.Receipt, "paidAt": o.Payment.PaidAt, "tendered": o.Payment.Tendered, "change": o.Payment.Change},
		"refundedTotal": o.Payment.RefundedTotal,
	})
}

// salesSummary is the record book: what was sold over a range of days, by
// channel and by how it was paid, with discounts given and profit made.
//
// A sale counts on the day it was paid. Units that came back are left out, so
// are their costs; a cancelled sale is not a sale. Profit is over lines with a
// buying price; lines without one are counted so staff can fill them in.
func (a *Handler) salesSummary(c *gin.Context) {
	today := time.Now().In(nairobi).Format("2006-01-02")
	from, errFrom := time.ParseInLocation("2006-01-02", c.DefaultQuery("from", today), nairobi)
	to, errTo := time.ParseInLocation("2006-01-02", c.DefaultQuery("to", today), nairobi)
	if errFrom != nil || errTo != nil || to.Before(from) || to.Sub(from) > 366*24*time.Hour {
		bad(c, "from and to must be dates (YYYY-MM-DD), from on or before to, at most a year apart")
		return
	}
	channel := c.DefaultQuery("channel", "all")
	if channel != "all" && channel != channelShop && channel != "online" {
		bad(c, "channel must be all, shop or online")
		return
	}
	filter := bson.M{"payment.status": "paid", "status": bson.M{"$ne": "cancelled"}, "payment.paidAt": bson.M{"$gte": from.UTC(), "$lt": to.AddDate(0, 0, 1).UTC()}}
	switch channel {
	case channelShop:
		filter["channel"] = channelShop
	case "online":
		filter["channel"] = bson.M{"$ne": channelShop}
	}
	cur, err := a.collection("orders").Find(c.Request.Context(), filter, options.Find().SetSort(bson.D{{Key: "payment.paidAt", Value: -1}}).SetLimit(5000))
	if err != nil {
		internal(c, err)
		return
	}
	var orders []Order
	if err := cur.All(c.Request.Context(), &orders); err != nil {
		internal(c, err)
		return
	}

	type tally struct {
		Orders     int `json:"orders"`
		Units      int `json:"units"`
		Sales      int `json:"sales"`      // goods sold, at the prices paid
		AtRRP      int `json:"atRrp"`      // the same goods at their RRP
		Discount   int `json:"discount"`   // given below RRP
		Delivery   int `json:"delivery"`   // delivery fees charged
		Received   int `json:"received"`   // money kept: paid less refunded
		Cost       int `json:"cost"`       // buying price of the goods with one
		Profit     int `json:"profit"`     // sales less cost, over goods with a buying price
		Uncosted   int `json:"uncosted"`   // units sold without a buying price
		CostedSale int `json:"costedSale"` // sales over goods with a buying price
	}
	add := func(t *tally, o tally) {
		t.Orders += o.Orders
		t.Units += o.Units
		t.Sales += o.Sales
		t.AtRRP += o.AtRRP
		t.Discount += o.Discount
		t.Delivery += o.Delivery
		t.Received += o.Received
		t.Cost += o.Cost
		t.Profit += o.Profit
		t.Uncosted += o.Uncosted
		t.CostedSale += o.CostedSale
	}
	total := tally{}
	byChannel := map[string]*tally{channelShop: {}, "online": {}}
	byMethod := map[string]*tally{"cash": {}, "mpesa": {}, "cod": {}}
	type missing struct {
		ProductID string `json:"productId"`
		SKU       string `json:"sku"`
		Name      string `json:"name"`
		Units     int    `json:"units"`
	}
	noCost := map[string]*missing{}
	sales := []gin.H{}
	for _, o := range orders {
		returned := map[bson.ObjectID]int{}
		for _, r := range o.Returns {
			for _, l := range r.Lines {
				returned[l.Item] += l.Quantity
			}
		}
		t := tally{Orders: 1, Received: o.Totals.Total - o.Payment.RefundedTotal}
		if o.Status != "returned" {
			t.Delivery = o.Totals.DeliveryFee
		}
		for _, i := range o.Items {
			kept := i.Quantity - returned[i.ID]
			if kept <= 0 {
				continue
			}
			list := i.ListPrice
			if list == 0 {
				list = i.UnitPrice
			}
			t.Units += kept
			t.Sales += i.UnitPrice * kept
			t.AtRRP += list * kept
			if list > i.UnitPrice {
				t.Discount += (list - i.UnitPrice) * kept
			}
			if i.UnitCost > 0 {
				t.Cost += i.UnitCost * kept
				t.CostedSale += i.UnitPrice * kept
			} else {
				t.Uncosted += kept
				m := noCost[i.Variant.Hex()]
				if m == nil {
					m = &missing{ProductID: i.Product.Hex(), SKU: i.SKU, Name: i.Name}
					noCost[i.Variant.Hex()] = m
				}
				m.Units += kept
			}
		}
		t.Profit = t.CostedSale - t.Cost
		add(&total, t)
		add(byChannel[o.channel()], t)
		if m := byMethod[o.Payment.Method]; m != nil {
			add(m, t)
		}
		if len(sales) < 300 {
			seller := ""
			if o.SoldBy != nil {
				seller = o.SoldBy.Name
			}
			var profit any
			if t.Uncosted == 0 && t.Units > 0 {
				profit = t.Profit
			}
			sales = append(sales, gin.H{"id": o.ID.Hex(), "reference": o.Reference, "channel": o.channel(), "method": o.Payment.Method, "status": o.Status, "paidAt": o.Payment.PaidAt, "customer": stringOf(o.Delivery.Address["firstName"]), "soldBy": seller, "units": t.Units, "received": t.Received, "discount": t.Discount, "profit": profit})
		}
	}
	missingCost := []missing{}
	for _, m := range noCost {
		missingCost = append(missingCost, *m)
	}
	sort.Slice(missingCost, func(i, j int) bool { return missingCost[i].Units > missingCost[j].Units })
	if len(missingCost) > 20 {
		missingCost = missingCost[:20]
	}
	success(c, http.StatusOK, gin.H{
		"from": from.Format("2006-01-02"), "to": to.Format("2006-01-02"), "channel": channel,
		"total": total, "byChannel": byChannel, "byMethod": byMethod,
		"missingCost": missingCost, "sales": sales, "truncated": len(orders) == 5000,
	})
}
