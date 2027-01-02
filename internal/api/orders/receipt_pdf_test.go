package orders

import (
	"bytes"
	"os"
	"strconv"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestOrderDocument(t *testing.T) {
	paidAt := time.Now()
	for name, tc := range map[string]struct {
		order Order
		want  string
	}{
		"M-Pesa not paid yet":    {Order{Status: "pending", Payment: orderPayment{Method: "mpesa", Status: "pending"}}, ""},
		"M-Pesa failed":          {Order{Status: "cancelled", Payment: orderPayment{Method: "mpesa", Status: "failed"}}, ""},
		"M-Pesa paid":            {Order{Status: "processing", Payment: orderPayment{Method: "mpesa", Status: "paid", PaidAt: &paidAt}}, documentReceipt},
		"to pay at the shop":     {Order{Status: "pending", Payment: orderPayment{Method: "cod", Status: "pending"}}, documentConfirmation},
		"unpaid and cancelled":   {Order{Status: "cancelled", Payment: orderPayment{Method: "cod", Status: "pending"}}, ""},
		"paid at the shop":       {Order{Status: "delivered", Payment: orderPayment{Method: "cod", Status: "paid", PaidAt: &paidAt}}, documentReceipt},
		"paid, then cancelled":   {Order{Status: "cancelled", Payment: orderPayment{Method: "mpesa", Status: "paid", PaidAt: &paidAt}}, documentReceipt},
		"late payment, checking": {Order{Status: "cancelled", Payment: orderPayment{Method: "mpesa", Status: "needs_review"}}, ""},
	} {
		if got := tc.order.document(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// Set RECEIPT_DIR to keep the files and look at them.
func TestReceiptPDF(t *testing.T) {
	paidAt := time.Date(2027, 1, 2, 9, 5, 0, 0, time.UTC)
	order := func(items int) Order {
		o := Order{Reference: "EM-20270102-22e3a1", Email: "wanjiru.kamau@example.com", CreatedAt: paidAt, Status: "processing", Payment: orderPayment{Method: "mpesa", Status: "paid", PaidAt: &paidAt, Receipt: "TLJ4X8K2QP"},
			Delivery: orderDelivery{Address: bson.M{"firstName": "Wanjiru", "lastName": "Kamau", "phone": "+254712345678", "addressLine": "Kimathi Street, Blue Gate House, second floor", "town": "Nyeri", "county": "Nyeri"}}}
		for i := range items {
			name := "Crème Hydratante " + strconv.Itoa(i+1)
			if i%3 == 1 {
				name = "Pawpaw Glow Brightening Soap with Shea Butter, Turmeric and Vitamin C for Face and Body"
			}
			o.Items = append(o.Items, orderItem{Name: name, Brand: "Maison Kilele", Attributes: []bson.M{{"name": "Size", "value": "100", "unit": "ml"}}, UnitPrice: 1200, Quantity: 2, LineTotal: 2400})
			o.Totals.Subtotal += 2400
		}
		o.Totals.DeliveryFee = 300
		o.Totals.Total = o.Totals.Subtotal + 300
		o.Totals.VATIncluded = o.Totals.Total * 16 / 116
		return o
	}
	pickup := order(1)
	pickup.Delivery.IsPickup, pickup.Payment = true, orderPayment{Method: "cod", Status: "pending"}
	shop := order(2)
	shop.Status, shop.Delivery.IsPickup = "cancelled", true
	shop.Payment.RefundedTotal = shop.Totals.Total
	for name, o := range map[string]Order{"short": order(2), "long": order(40), "pickup": pickup, "cancelled": shop, "empty": {}} {
		kind := o.document()
		if kind == "" {
			kind = documentReceipt
		}
		out, err := o.pdf(kind)
		if err != nil || !bytes.HasPrefix(out, []byte("%PDF-")) {
			t.Fatalf("%s: %v", name, err)
		}
		if dir := os.Getenv("RECEIPT_DIR"); dir != "" {
			if err := os.WriteFile(dir+"/"+name+".pdf", out, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
