package orders

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"time"
)

type orderItem struct {
	ID         bson.ObjectID `bson:"_id"`
	Product    bson.ObjectID `bson:"product"`
	Variant    bson.ObjectID `bson:"variant"`
	SKU        string        `bson:"sku"`
	Name       string        `bson:"name"`
	Brand      string        `bson:"brand"`
	Slug       string        `bson:"slug"`
	ImageURL   string        `bson:"imageUrl"`
	Attributes []bson.M      `bson:"attributes"`
	UnitPrice  int           `bson:"unitPrice"` // what the customer paid per unit
	Quantity   int           `bson:"quantity"`
	LineTotal  int           `bson:"lineTotal"`
	// ListPrice is the variant's selling price (RRP) when sold; in the shop the
	// agreed UnitPrice can be lower. UnitCost is the buying price then, 0 when
	// none was recorded. Both are staff-only, for discount and profit records.
	ListPrice int  `bson:"listPrice,omitempty"`
	UnitCost  int  `bson:"unitCost,omitempty"`
	OnRequest bool `bson:"-"`
}
type orderTotals struct {
	Subtotal      int `bson:"subtotal" json:"subtotal"`
	DiscountTotal int `bson:"discountTotal" json:"discountTotal"`
	DeliveryFee   int `bson:"deliveryFee" json:"deliveryFee"`
	Total         int `bson:"total" json:"total"`
	VATIncluded   int `bson:"vatIncluded" json:"vatIncluded"`
}
type orderDelivery struct {
	OptionID       string `bson:"optionId" json:"optionId"`
	Label          string `bson:"label" json:"label"`
	ETA            string `bson:"eta" json:"eta"`
	Fee            int    `bson:"fee" json:"fee"`
	IsPickup       bool   `bson:"isPickup" json:"isPickup"`
	Address        bson.M `bson:"address" json:"address"`
	TrackingNumber string `bson:"trackingNumber" json:"trackingNumber,omitempty"`
	// Shipment says who is carrying a dispatched order; pickup orders have none.
	Shipment *shipment `bson:"shipment,omitempty" json:"shipment,omitempty"`
	// Attempts lists deliveries that did not reach the customer.
	Attempts []deliveryAttempt `bson:"attempts,omitempty" json:"attempts"`
}

type shipment struct {
	Carrier        string     `bson:"carrier" json:"carrier,omitempty"`
	RiderName      string     `bson:"riderName" json:"riderName,omitempty"`
	RiderPhone     string     `bson:"riderPhone" json:"riderPhone,omitempty"`
	TrackingNumber string     `bson:"trackingNumber" json:"trackingNumber,omitempty"`
	DispatchedAt   *time.Time `bson:"dispatchedAt,omitempty" json:"dispatchedAt,omitempty"`
}

type deliveryAttempt struct {
	At      time.Time `bson:"at" json:"at"`
	Reason  string    `bson:"reason" json:"reason"`
	Message string    `bson:"message" json:"message"`
	Note    string    `bson:"note,omitempty" json:"note,omitempty"`
}
type orderPayment struct {
	Method            string     `bson:"method" json:"method"`
	Status            string     `bson:"status" json:"status"`
	Phone             string     `bson:"phone" json:"phone,omitempty"`
	ProviderRef       string     `bson:"providerRef" json:"providerRef,omitempty"`
	MerchantRequestID string     `bson:"merchantRequestId" json:"-"`
	ConfirmedVia      string     `bson:"confirmedVia" json:"confirmedVia,omitempty"`
	ResultCode        string     `bson:"resultCode" json:"resultCode,omitempty"`
	Receipt           string     `bson:"receipt" json:"receipt,omitempty"`
	PaidAt            *time.Time `bson:"paidAt" json:"paidAt,omitempty"`
	PromptedAt        *time.Time `bson:"promptedAt,omitempty" json:"promptedAt,omitempty"`
	LastQueriedAt     *time.Time `bson:"lastQueriedAt,omitempty" json:"-"`
	// FailureReason is written for the buyer. It also explains a review.
	FailureReason string `bson:"failureReason" json:"failureReason,omitempty"`
	// ReviewKind says why a payment needs review: unconfirmed and push_unknown
	// can still settle automatically; mismatch and late wait for staff.
	ReviewKind string         `bson:"reviewKind,omitempty" json:"reviewKind,omitempty"`
	Events     []paymentEvent `bson:"events,omitempty" json:"-"`
	// Refunds are money sent back to the customer, recorded by staff once sent.
	Refunds       []refund `bson:"refunds,omitempty" json:"-"`
	RefundedTotal int      `bson:"refundedTotal" json:"-"`
	// Tendered and Change are the cash handed over at the till, and given back.
	Tendered int `bson:"tendered,omitempty" json:"-"`
	Change   int `bson:"change,omitempty" json:"-"`
}

type refund struct {
	ID        bson.ObjectID `bson:"_id"`
	Amount    int           `bson:"amount"`
	Method    string        `bson:"method"` // mpesa or cash
	Reference string        `bson:"reference,omitempty"`
	Note      string        `bson:"note,omitempty"`
	At        time.Time     `bson:"at"`
	By        bson.ObjectID `bson:"by"`
	ByName    string        `bson:"byName"`
}

// An orderReturn is units that came back: refused at the door, never
// collected, or returned after delivery.
type orderReturn struct {
	ID        bson.ObjectID `bson:"_id"`
	Lines     []returnLine  `bson:"lines"`
	Amount    int           `bson:"amount"`
	Reason    string        `bson:"reason"`
	Restock   bool          `bson:"restock"`
	Restocked bool          `bson:"restocked"`
	At        time.Time     `bson:"at"`
	By        bson.ObjectID `bson:"by"`
	ByName    string        `bson:"byName"`
}

type returnLine struct {
	Item     bson.ObjectID `bson:"item"`
	Quantity int           `bson:"quantity"`
	Amount   int           `bson:"amount"`
}

// An activityEntry is staff-only history: notes, edits, attempts, returns and
// refunds, with who did them.
type activityEntry struct {
	ID      bson.ObjectID `bson:"_id"`
	Kind    string        `bson:"kind"`
	Message string        `bson:"message"`
	By      bson.ObjectID `bson:"by,omitempty"`
	ByName  string        `bson:"byName,omitempty"`
	At      time.Time     `bson:"at"`
}

// A paymentEvent is appended only by the conditional update that makes the
// change it describes, so a repeated callback or query cannot record it twice.
type paymentEvent struct {
	Type    string    `bson:"type"`
	At      time.Time `bson:"at"`
	Message string    `bson:"message"`
	Code    string    `bson:"code,omitempty"`
	Source  string    `bson:"source"`
	Detail  string    `bson:"detail,omitempty"`
}

const (
	reviewUnconfirmed = "unconfirmed"
	reviewPushUnknown = "push_unknown"
	reviewMismatch    = "mismatch"
	reviewLate        = "late"
)

func (p orderPayment) publicEvents(staff bool) []gin.H {
	out := []gin.H{}
	for _, e := range p.Events {
		event := gin.H{"type": e.Type, "at": e.At, "message": e.Message}
		if staff {
			event["code"], event["source"], event["detail"] = e.Code, e.Source, e.Detail
		}
		out = append(out, event)
	}
	return out
}

type orderEvent struct {
	Status string        `bson:"status" json:"status"`
	At     time.Time     `bson:"at" json:"at"`
	Note   string        `bson:"note" json:"note,omitempty"`
	By     bson.ObjectID `bson:"by,omitempty" json:"-"`
	ByName string        `bson:"byName,omitempty" json:"-"`
}
type Order struct {
	ID          bson.ObjectID `bson:"_id"`
	Reference   string        `bson:"reference"`
	CheckoutKey string        `bson:"checkoutKey,omitempty"`
	User        bson.ObjectID `bson:"user"`
	Email       string        `bson:"email"`
	Items       []orderItem   `bson:"items"`
	Totals      orderTotals   `bson:"totals"`
	Delivery    orderDelivery `bson:"delivery"`
	Payment     orderPayment  `bson:"payment"`
	Status      string        `bson:"status"`
	Timeline    []orderEvent  `bson:"timeline"`
	// StockCommitted: the order holds reserved stock that was not released.
	StockCommitted bool `bson:"stockCommitted"`
	// StockFulfilled: shipping took the reserved units out of stock on hand.
	StockFulfilled     bool          `bson:"stockFulfilled"`
	CancelledAt        *time.Time    `bson:"cancelledAt"`
	CancellationReason string        `bson:"cancellationReason"`
	Returns            []orderReturn `bson:"returns,omitempty"`
	// RefundDue is money owed back to the customer and not yet sent.
	RefundDue int             `bson:"refundDue"`
	Activity  []activityEntry `bson:"activity,omitempty"`
	// Channel is "shop" for a sale at the till; online orders leave it empty.
	Channel string `bson:"channel,omitempty"`
	// SoldBy is the staff member who rang up a shop sale.
	SoldBy *person `bson:"soldBy,omitempty"`
	// ReceiptToken opens the sale's receipt page without signing in; it is
	// what a receipt link sent by WhatsApp or SMS carries.
	ReceiptToken string    `bson:"receiptToken,omitempty"`
	CreatedAt    time.Time `bson:"createdAt"`
	UpdatedAt    time.Time `bson:"updatedAt"`
}
type person struct {
	ID   bson.ObjectID `bson:"id"`
	Name string        `bson:"name"`
}

const channelShop = "shop"

func (o Order) channel() string {
	if o.Channel == channelShop {
		return channelShop
	}
	return "online"
}

type placeOrderInput struct {
	DeliveryOptionID string `json:"deliveryOptionId"`
	Address          bson.M `json:"address"`
	PaymentMethod    string `json:"paymentMethod"`
	MpesaPhone       string `json:"mpesaPhone"`
}

func (o Order) public() gin.H {
	items := []gin.H{}
	for _, i := range o.Items {
		items = append(items, gin.H{"id": i.ID.Hex(), "productId": i.Product.Hex(), "variantId": i.Variant.Hex(), "sku": i.SKU, "name": i.Name, "brand": i.Brand, "slug": i.Slug, "imageUrl": i.ImageURL, "attributes": httpx.NonNil(i.Attributes), "unitPrice": i.UnitPrice, "quantity": i.Quantity, "lineTotal": i.LineTotal})
	}
	refunds := []gin.H{}
	for _, r := range o.Payment.Refunds {
		refunds = append(refunds, gin.H{"id": r.ID.Hex(), "amount": r.Amount, "method": r.Method, "reference": r.Reference, "at": r.At})
	}
	payment := gin.H{"method": o.Payment.Method, "status": o.Payment.Status, "phone": o.Payment.Phone, "receipt": o.Payment.Receipt, "paidAt": o.Payment.PaidAt, "promptedAt": o.Payment.PromptedAt, "failureReason": o.Payment.FailureReason, "reviewKind": o.Payment.ReviewKind, "confirmedVia": o.Payment.ConfirmedVia, "events": o.Payment.publicEvents(false), "refunds": refunds, "refundedTotal": o.Payment.RefundedTotal, "isStubbed": false}
	returns := []gin.H{}
	for _, r := range o.Returns {
		lines := []gin.H{}
		for _, l := range r.Lines {
			lines = append(lines, gin.H{"itemId": l.Item.Hex(), "quantity": l.Quantity, "amount": l.Amount})
		}
		returns = append(returns, gin.H{"id": r.ID.Hex(), "lines": lines, "amount": r.Amount, "reason": r.Reason, "at": r.At})
	}
	delivery := o.Delivery
	delivery.Attempts = httpx.NonNil(delivery.Attempts)
	return gin.H{"id": o.ID.Hex(), "reference": o.Reference, "status": o.Status, "items": items, "totals": o.Totals, "delivery": delivery, "payment": payment, "timeline": httpx.NonNil(o.Timeline), "returns": returns, "document": o.document(), "refundDue": o.RefundDue, "cancelledAt": o.CancelledAt, "cancellationReason": o.CancellationReason, "createdAt": o.CreatedAt, "updatedAt": o.UpdatedAt}
}

// admin adds what staff need to check a payment against the merchant record.
func (o Order) admin() gin.H {
	out := o.public()
	payment := out["payment"].(gin.H)
	payment["events"] = o.Payment.publicEvents(true)
	payment["providerRef"] = o.Payment.ProviderRef
	payment["resultCode"] = o.Payment.ResultCode
	payment["lastQueriedAt"] = o.Payment.LastQueriedAt
	refunds := []gin.H{}
	for _, r := range o.Payment.Refunds {
		refunds = append(refunds, gin.H{"id": r.ID.Hex(), "amount": r.Amount, "method": r.Method, "reference": r.Reference, "note": r.Note, "at": r.At, "byName": r.ByName})
	}
	payment["refunds"] = refunds
	returns := out["returns"].([]gin.H)
	for i, r := range o.Returns {
		returns[i]["restock"], returns[i]["restocked"], returns[i]["byName"] = r.Restock, r.Restocked, r.ByName
	}
	timeline := []gin.H{}
	for _, e := range o.Timeline {
		timeline = append(timeline, gin.H{"status": e.Status, "at": e.At, "note": e.Note, "byName": e.ByName})
	}
	out["timeline"] = timeline
	activity := []gin.H{}
	for _, e := range o.Activity {
		activity = append(activity, gin.H{"id": e.ID.Hex(), "kind": e.Kind, "message": e.Message, "byName": e.ByName, "at": e.At})
	}
	out["activity"] = activity
	out["customer"] = o.adminCard()["customer"]
	for i, item := range out["items"].([]gin.H) {
		item["listPrice"], item["unitCost"] = o.Items[i].ListPrice, o.Items[i].UnitCost
	}
	payment["tendered"], payment["change"] = o.Payment.Tendered, o.Payment.Change
	out["channel"] = o.channel()
	if o.SoldBy != nil {
		out["soldBy"] = o.SoldBy.Name
	}
	out["receiptToken"] = o.ReceiptToken
	return out
}
func (o Order) card() gin.H {
	count := 0
	for _, i := range o.Items {
		count += i.Quantity
	}
	first := orderItem{}
	if len(o.Items) > 0 {
		first = o.Items[0]
	}
	tracking := o.Delivery.TrackingNumber
	if tracking == "" && o.Delivery.Shipment != nil {
		tracking = o.Delivery.Shipment.TrackingNumber
	}
	return gin.H{"id": o.ID.Hex(), "reference": o.Reference, "status": o.Status, "paymentStatus": o.Payment.Status, "paymentMethod": o.Payment.Method, "total": o.Totals.Total, "itemCount": count, "previewImageUrl": first.ImageURL, "previewName": first.Name, "previewBrand": first.Brand, "trackingNumber": tracking, "createdAt": o.CreatedAt}
}

// adminCard is the order list row staff work from: who, how it reaches them,
// and whether it is paid.
func (o Order) adminCard() gin.H {
	out := o.card()
	address := o.Delivery.Address
	name := strings.TrimSpace(stringOf(address["firstName"]) + " " + stringOf(address["lastName"]))
	out["customer"] = gin.H{"name": name, "phone": stringOf(address["phone"]), "email": o.Email}
	out["delivery"] = gin.H{"label": o.Delivery.Label, "isPickup": o.Delivery.IsPickup, "town": stringOf(address["town"]), "county": stringOf(address["county"])}
	out["paymentReviewKind"] = o.Payment.ReviewKind
	out["refundDue"] = o.RefundDue
	out["channel"] = o.channel()
	return out
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

// staffView is an order as the signed-in staff member may see it: an
// attendant gets everything but the buying price of each line.
func (a *Handler) staffView(c *gin.Context, o Order) gin.H {
	out := o.admin()
	if !auth.SeesCosts(c) {
		if items, ok := out["items"].([]gin.H); ok {
			for _, item := range items {
				delete(item, "unitCost")
			}
		}
	}
	return out
}
