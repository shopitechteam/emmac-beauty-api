package orders

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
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
	UnitPrice  int           `bson:"unitPrice"`
	Quantity   int           `bson:"quantity"`
	LineTotal  int           `bson:"lineTotal"`
	OnRequest  bool          `bson:"-"`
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
	StockFulfilled     bool       `bson:"stockFulfilled"`
	CancelledAt        *time.Time `bson:"cancelledAt"`
	CancellationReason string     `bson:"cancellationReason"`
	CreatedAt          time.Time  `bson:"createdAt"`
	UpdatedAt          time.Time  `bson:"updatedAt"`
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
	payment := gin.H{"method": o.Payment.Method, "status": o.Payment.Status, "phone": o.Payment.Phone, "receipt": o.Payment.Receipt, "paidAt": o.Payment.PaidAt, "promptedAt": o.Payment.PromptedAt, "failureReason": o.Payment.FailureReason, "reviewKind": o.Payment.ReviewKind, "confirmedVia": o.Payment.ConfirmedVia, "events": o.Payment.publicEvents(false), "isStubbed": false}
	return gin.H{"id": o.ID.Hex(), "reference": o.Reference, "status": o.Status, "items": items, "totals": o.Totals, "delivery": o.Delivery, "payment": payment, "timeline": httpx.NonNil(o.Timeline), "cancelledAt": o.CancelledAt, "cancellationReason": o.CancellationReason, "createdAt": o.CreatedAt, "updatedAt": o.UpdatedAt}
}

// admin adds what staff need to check a payment against the merchant record.
func (o Order) admin() gin.H {
	out := o.public()
	payment := out["payment"].(gin.H)
	payment["events"] = o.Payment.publicEvents(true)
	payment["providerRef"] = o.Payment.ProviderRef
	payment["resultCode"] = o.Payment.ResultCode
	payment["lastQueriedAt"] = o.Payment.LastQueriedAt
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
	return gin.H{"id": o.ID.Hex(), "reference": o.Reference, "status": o.Status, "paymentStatus": o.Payment.Status, "paymentMethod": o.Payment.Method, "total": o.Totals.Total, "itemCount": count, "previewImageUrl": first.ImageURL, "previewName": first.Name, "previewBrand": first.Brand, "trackingNumber": o.Delivery.TrackingNumber, "createdAt": o.CreatedAt}
}
