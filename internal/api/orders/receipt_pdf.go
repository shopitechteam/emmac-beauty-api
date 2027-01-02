package orders

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/go-pdf/fpdf"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const (
	documentReceipt      = "receipt"
	documentConfirmation = "confirmation"
)

// document says what the customer can download for an order: a receipt once
// money was received, a confirmation while an order waits to be paid at the
// shop, and nothing ("") for an order that was never paid.
func (o Order) document() string {
	switch {
	case o.Payment.Status == "paid" || o.Payment.PaidAt != nil || o.Payment.RefundedTotal > 0:
		return documentReceipt
	case o.Payment.Method == "cod" && o.Payment.Status == "pending" && o.Status != "cancelled" && o.Status != "returned":
		return documentConfirmation
	}
	return ""
}

// downloadReceipt sends the customer's own order as a PDF to keep.
func (a *Handler) downloadReceipt(c *gin.Context) {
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
	kind := o.document()
	if kind == "" {
		failure(c, http.StatusConflict, "NOT_PAID", "A receipt is available once the order is paid")
		return
	}
	pdf, err := o.pdf(kind)
	if err != nil {
		internal(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="Emmac-`+kind+`-`+o.Reference+`.pdf"`)
	c.Header("Cache-Control", "private, no-store")
	c.Data(http.StatusOK, "application/pdf", pdf)
}

// pdf lays the order out like the till's 80mm receipt (ReceiptPrint in the
// admin): one narrow page, as long as it needs to be.
func (o Order) pdf(kind string) ([]byte, error) {
	height := o.drawReceipt(newReceiptPage(2000), kind) // Measured first, then drawn to size.
	pdf := newReceiptPage(height)
	title := "Receipt "
	if kind == documentConfirmation {
		title = "Order confirmation "
	}
	pdf.SetTitle(title+o.Reference, true)
	pdf.SetAuthor("Emmac Beauty", true)
	o.drawReceipt(pdf, kind)
	var out bytes.Buffer
	err := pdf.Output(&out)
	return out.Bytes(), err
}

const (
	receiptWidth  = 80.0
	receiptMargin = 5.0
	receiptInner  = receiptWidth - 2*receiptMargin
)

func newReceiptPage(height float64) *fpdf.Fpdf {
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "mm", Size: fpdf.SizeType{Wd: receiptWidth, Ht: height}})
	pdf.SetMargins(receiptMargin, 7, receiptMargin)
	pdf.SetCellMargin(0)
	pdf.SetAutoPageBreak(false, 0)
	pdf.AddPage()
	return pdf
}

// drawReceipt writes the receipt and returns the page height it needs. The PDF
// built-in fonts cover Western European letters; others print as a dot.
func (o Order) drawReceipt(pdf *fpdf.Fpdf, kind string) float64 {
	encode := pdf.UnicodeTranslatorFromDescriptor("")
	font := func(style string, size float64) { pdf.SetFont("Courier", style, size) }
	// wrap writes text over as many lines as it needs.
	wrap := func(value, align string, lineHeight float64) {
		// SplitText breaks on accents; SplitLines works on the encoded bytes.
		for _, line := range pdf.SplitLines([]byte(encode(value)), receiptInner) {
			pdf.CellFormat(receiptInner, lineHeight, string(line), "", 1, align, false, 0, "")
		}
	}
	// row puts a name on the left and its value on the right, moving a value
	// that does not fit beside the name to the next line.
	row := func(name, value string, lineHeight float64) {
		if value = strings.TrimSpace(value); value == "" {
			return
		}
		nameWidth := pdf.GetStringWidth(encode(name))
		if nameWidth+pdf.GetStringWidth(encode(value))+2 > receiptInner {
			wrap(name, "L", lineHeight)
			wrap(value, "R", lineHeight)
			return
		}
		pdf.CellFormat(nameWidth, lineHeight, encode(name), "", 0, "L", false, 0, "")
		pdf.CellFormat(receiptInner-nameWidth, lineHeight, encode(value), "", 1, "R", false, 0, "")
	}
	rule := func() {
		pdf.Ln(2)
		pdf.SetLineWidth(0.2)
		pdf.SetDashPattern([]float64{1, 0.8}, 0)
		pdf.Line(receiptMargin, pdf.GetY(), receiptWidth-receiptMargin, pdf.GetY())
		pdf.Ln(2)
	}
	amount := func(n int) string { return strings.TrimPrefix(service.KES(n), "KSh ") }
	unpaid := kind == documentConfirmation

	pdf.SetFont("Helvetica", "B", 15)
	wrap("Emmac Beauty", "C", 7)
	font("", 8)
	wrap("Mairo Inya, near the 4NTE and tuktuk stages, Nyahururu", "C", 3.6)
	rule()
	font("B", 10)
	if unpaid {
		wrap("ORDER CONFIRMATION", "C", 4.5)
		wrap("*** NOT PAID YET ***", "C", 4.5)
	} else {
		wrap("RECEIPT", "C", 4.5)
	}
	pdf.Ln(1)

	font("", 9)
	date := o.CreatedAt
	if !unpaid && o.Payment.PaidAt != nil {
		date = *o.Payment.PaidAt
	}
	address := o.Delivery.Address
	field := func(name string) string { return strings.TrimSpace(stringOf(address[name])) }
	row("Order", o.Reference, 4.2)
	row("Date", date.In(nairobi).Format("2 Jan 2006, 3:04 PM"), 4.2)
	row("Customer", field("firstName")+" "+field("lastName"), 4.2)
	row("Phone", field("phone"), 4.2)
	if o.Delivery.IsPickup {
		row("Collect at", "Our shop", 4.2)
	} else {
		row("Deliver to", strings.Trim(field("town")+", "+field("county"), ", "), 4.2)
	}
	rule()

	units := 0
	for i, item := range o.Items {
		if i > 0 {
			pdf.Ln(1.5)
		}
		units += item.Quantity
		font("B", 9)
		wrap(item.Name, "L", 4)
		if size := (stockedVariant{Attributes: item.Attributes}).label(); size != "" {
			font("", 8)
			wrap(size, "L", 3.6)
		}
		font("", 9)
		row(strconv.Itoa(item.Quantity)+" x "+amount(item.UnitPrice), amount(item.LineTotal), 4.2)
	}
	rule()

	row("Items", strconv.Itoa(units), 4.2)
	row("Subtotal", amount(o.Totals.Subtotal), 4.2)
	if o.Totals.DiscountTotal > 0 {
		row("Discount", amount(-o.Totals.DiscountTotal), 4.2)
	}
	if !o.Delivery.IsPickup {
		fee := "Free"
		if o.Totals.DeliveryFee > 0 {
			fee = amount(o.Totals.DeliveryFee)
		}
		row("Delivery", fee, 4.2)
	}
	pdf.Ln(1)
	font("B", 13)
	if unpaid {
		row("TO PAY", service.KES(o.Totals.Total), 6.5)
	} else {
		row("TOTAL", service.KES(o.Totals.Total), 6.5)
	}
	pdf.Ln(1)
	font("", 9)
	if !unpaid {
		row("Paid by", map[string]string{"mpesa": "M-Pesa", "cash": "Cash", "cod": "At the shop"}[o.Payment.Method], 4.2)
		code := "Payment code"
		if o.Payment.Method == "mpesa" {
			code = "M-Pesa code"
		}
		row(code, o.Payment.Receipt, 4.2)
	}
	if o.Payment.RefundedTotal > 0 {
		row("Refunded", amount(-o.Payment.RefundedTotal), 4.2)
	}
	if o.Totals.VATIncluded > 0 {
		font("", 8)
		wrap("Prices include VAT ("+service.KES(o.Totals.VATIncluded)+").", "L", 4)
	}
	rule()

	font("", 9)
	switch {
	case o.Status == "cancelled":
		font("B", 9)
		wrap("*** ORDER CANCELLED ***", "C", 4.2)
	case o.Status == "returned":
		font("B", 9)
		wrap("*** ORDER RETURNED ***", "C", 4.2)
	case unpaid:
		wrap("This is not a receipt. Pay by M-Pesa or cash when you collect your order.", "C", 4.2)
	default:
		wrap("Thank you for shopping with Emmac!", "C", 4.2)
	}
	return pdf.GetY() + 8
}
