package notify

import (
	"fmt"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// order is the part of an order that notifications are written from.
type order struct {
	ID        bson.ObjectID `bson:"_id"`
	Reference string        `bson:"reference"`
	User      bson.ObjectID `bson:"user"`
	Email     string        `bson:"email"`
	Channel   string        `bson:"channel"`
	Items     []struct {
		Name     string `bson:"name"`
		ImageURL string `bson:"imageUrl"`
		Quantity int    `bson:"quantity"`
	} `bson:"items"`
	Totals struct {
		Total int `bson:"total"`
	} `bson:"totals"`
	Delivery struct {
		IsPickup bool   `bson:"isPickup"`
		ETA      string `bson:"eta"`
		Address  bson.M `bson:"address"`
		Shipment *struct {
			Carrier        string `bson:"carrier"`
			RiderName      string `bson:"riderName"`
			RiderPhone     string `bson:"riderPhone"`
			TrackingNumber string `bson:"trackingNumber"`
		} `bson:"shipment"`
		Attempts []struct {
			At      time.Time `bson:"at"`
			Message string    `bson:"message"`
		} `bson:"attempts"`
	} `bson:"delivery"`
	Payment struct {
		Method string `bson:"method"`
		Events []struct {
			Type    string    `bson:"type"`
			At      time.Time `bson:"at"`
			Message string    `bson:"message"`
		} `bson:"events"`
	} `bson:"payment"`
	Status   string `bson:"status"`
	Timeline []struct {
		Status string        `bson:"status"`
		At     time.Time     `bson:"at"`
		Note   string        `bson:"note"`
		By     bson.ObjectID `bson:"by"`
	} `bson:"timeline"`
	Returns []struct {
		ID     bson.ObjectID `bson:"_id"`
		Amount int           `bson:"amount"`
		At     time.Time     `bson:"at"`
	} `bson:"returns"`
	RefundDue int `bson:"refundDue"`
}

const paymentNotCompleted = "Payment not completed: "

// orderNotices is every notification an order's history calls for since the
// given time. It is derived from the order as stored, so it does not matter
// what changed the order, or whether this process was running at the time.
func orderNotices(o order, since time.Time) []notice {
	out := []notice{}
	online := o.Channel != "shop" && !o.User.IsZero()
	if !online {
		return out
	}
	image := ""
	if len(o.Items) > 0 {
		image = o.Items[0].ImageURL
	}
	phone, _ := o.Delivery.Address["phone"].(string)
	firstName, _ := o.Delivery.Address["firstName"].(string)
	lastName, _ := o.Delivery.Address["lastName"].(string)
	name := strings.TrimSpace(firstName + " " + lastName)
	customer := func(event string, at time.Time, title, body string) *notice {
		out = append(out, notice{
			Notification: Notification{Key: "order:" + o.ID.Hex() + ":" + event, Audience: AudienceCustomer, User: o.User, Type: "order." + strings.Split(event, ":")[0], Topic: TopicOrders, Title: title, Body: body, Href: "/orders/" + o.Reference, ImageURL: image},
			Email:        true, EmailTo: o.Email, Phone: phone, Action: "View your order", At: at,
		})
		return &out[len(out)-1]
	}
	staff := func(event string, at time.Time, title, body string) {
		out = append(out, notice{
			Notification: Notification{Key: "staff:order:" + o.ID.Hex() + ":" + event, Audience: AudienceStaff, Type: "order." + strings.Split(event, ":")[0], Topic: TopicOrders, Title: title, Body: body, Href: "/dashboard/orders?order=" + o.ID.Hex(), ImageURL: image},
			At:           at,
		})
	}
	units := 0
	for _, item := range o.Items {
		units += item.Quantity
	}
	summary := fmt.Sprintf("%s · %d item%s · %s", name, units, plural(units), service.KES(o.Totals.Total))

	for _, e := range o.Timeline {
		if e.At.Before(since) {
			continue
		}
		switch e.Status {
		case "pending":
			// An M-Pesa order is only worth announcing once it is paid.
			if o.Payment.Method == "mpesa" {
				continue
			}
			customer("placed", e.At, "Order received", "Thank you. We have your order "+o.Reference+" and will tell you when it is ready to collect.")
			staff("new", e.At, "New order "+o.Reference, summary+" · pay at the shop")
		case "processing":
			if o.Payment.Method == "mpesa" {
				customer("processing", e.At, "Payment received", "We received "+service.KES(o.Totals.Total)+" for order "+o.Reference+" and are preparing it now.")
				staff("new", e.At, "New order "+o.Reference, summary+" · paid by M-Pesa")
				continue
			}
			customer("processing", e.At, "We are preparing your order", "Order "+o.Reference+" is being packed.")
		case "shipped":
			if o.Delivery.IsPickup {
				n := customer("shipped", e.At, "Your order is ready to collect", "Order "+o.Reference+" is waiting for you at our shop in Mairo Inya, Nyahururu.")
				n.SMS = "Order " + o.Reference + " is ready to collect at our shop in Mairo Inya, Nyahururu."
				continue
			}
			body, short := "Order "+o.Reference+" has left our shop.", "Order "+o.Reference+" is on its way."
			if s := o.Delivery.Shipment; s != nil {
				who := strings.TrimSpace(strings.Join([]string{s.RiderName, s.RiderPhone}, " "))
				if who != "" {
					body += " Your rider is " + who + "."
					short += " Rider: " + who + "."
				} else if s.Carrier != "" {
					body += " It is with " + s.Carrier + "."
					short += " Sent with " + s.Carrier + "."
				}
				if s.TrackingNumber != "" {
					body += " Tracking number: " + s.TrackingNumber + "."
				}
			}
			customer("shipped", e.At, "Your order is on its way", body).SMS = short
		case "delivered":
			title, body := "Your order was delivered", "Order "+o.Reference+" has been delivered. We hope you love it."
			if o.Delivery.IsPickup {
				title, body = "Order collected", "Thank you for collecting order "+o.Reference+". We hope you love it."
			}
			customer("delivered", e.At, title, body)
		case "cancelled":
			reason, unpaid := strings.CutPrefix(e.Note, paymentNotCompleted)
			byStaff := !e.By.IsZero()
			switch {
			case unpaid:
				customer("cancelled", e.At, "Payment not completed", "Order "+o.Reference+" was not placed. "+sentence(reason))
			case strings.HasPrefix(e.Note, "Payment manually verified as failed"):
				// Staff notes on a payment are not for the customer.
				customer("cancelled", e.At, "Payment not received", "Order "+o.Reference+" was cancelled because we did not receive your payment.")
			case byStaff:
				body := "We had to cancel order " + o.Reference + ". " + sentence(reason)
				if o.RefundDue > 0 {
					body += " We will refund " + service.KES(o.RefundDue) + "."
				}
				customer("cancelled", e.At, "Your order was cancelled", strings.TrimSpace(body)).SMS = "We had to cancel order " + o.Reference + ". Open it to see why, or call us."
			default:
				customer("cancelled", e.At, "Order cancelled", "You cancelled order "+o.Reference+".")
				staff("cancelled", e.At, "Customer cancelled "+o.Reference, strings.TrimSuffix(summary+" · "+reason, " · "))
			}
		case "returned":
			customer("returned", e.At, "Return received", returnBody(o.Reference, o.RefundDue))
		}
	}
	for _, attempt := range o.Delivery.Attempts {
		if !attempt.At.Before(since) {
			n := customer(fmt.Sprintf("attempt:%d", attempt.At.UnixMilli()), attempt.At, "We missed you", attempt.Message+" Order "+o.Reference+" is still with us and we will try again.")
			n.SMS = attempt.Message + " We will try order " + o.Reference + " again."
		}
	}
	if o.Status != "returned" {
		for _, r := range o.Returns {
			if !r.At.Before(since) {
				customer("return:"+r.ID.Hex(), r.At, "Return received", returnBody(o.Reference, o.RefundDue))
			}
		}
	}
	for _, e := range o.Payment.Events {
		if e.At.Before(since) {
			continue
		}
		key := fmt.Sprintf("%d", e.At.UnixMilli())
		switch e.Type {
		case "needs_review":
			customer("review:"+key, e.At, "We are checking your payment", e.Message)
			staff("review:"+key, e.At, "Check the payment for "+o.Reference, summary+" · M-Pesa has not confirmed it")
		case "refund":
			customer("refund:"+key, e.At, "Refund sent", e.Message)
		}
	}
	return out
}

func returnBody(reference string, due int) string {
	body := "We received the items you returned from order " + reference + "."
	if due > 0 {
		body += " We will refund " + service.KES(due) + "."
	}
	return body
}

// sentence ends text with a full stop, if there is any text.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text[len(text)-1:], ".!?") {
		return text
	}
	return text + "."
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
