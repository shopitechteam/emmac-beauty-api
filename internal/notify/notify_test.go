package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// decode builds an order the way MongoDB returns one.
func decode(t *testing.T, doc bson.M) order {
	t.Helper()
	raw, err := bson.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var o order
	if err := bson.Unmarshal(raw, &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestOrderNotices(t *testing.T) {
	now := time.Now().UTC()
	staff := bson.NewObjectID()
	event := func(status, note string, by any) bson.M {
		e := bson.M{"status": status, "at": now, "note": note}
		if by != nil {
			e["by"] = by
		}
		return e
	}
	base := func(method string, pickup bool, timeline ...bson.M) bson.M {
		return bson.M{"_id": bson.NewObjectID(), "reference": "EM-1", "user": bson.NewObjectID(), "totals": bson.M{"total": 1500}, "delivery": bson.M{"isPickup": pickup, "address": bson.M{"firstName": "Amina", "phone": "+254700000000"}}, "payment": bson.M{"method": method}, "timeline": timeline}
	}
	titles := func(doc bson.M, since time.Time) string {
		out := []string{}
		for _, n := range orderNotices(decode(t, doc), since) {
			line := n.Audience[:1] + ":" + n.Title
			if n.SMS != "" {
				line += "+sms"
			}
			out = append(out, line)
		}
		return strings.Join(out, "|")
	}
	past := now.Add(-time.Hour)
	shop := base("cash", true, event("delivered", "", nil))
	shop["channel"] = "shop"
	refund := base("mpesa", false)
	refund["payment"] = bson.M{"method": "mpesa", "events": bson.A{bson.M{"type": "refund", "at": now, "message": "Refund sent"}, bson.M{"type": "needs_review", "at": now, "message": "Checking"}, bson.M{"type": "paid", "at": now, "message": "Paid"}}}
	missed := base("mpesa", false)
	missed["delivery"] = bson.M{"attempts": bson.A{bson.M{"at": now, "message": "Nobody was available."}}}
	for name, tc := range map[string]struct {
		doc  bson.M
		want string
	}{
		"unpaid M-Pesa order is not announced": {base("mpesa", false, event("pending", "", nil)), ""},
		"paid M-Pesa order":                    {base("mpesa", false, event("pending", "", nil), event("processing", "", nil)), "c:Payment received|s:New order EM-1"},
		"pickup order":                         {base("cod", true, event("pending", "", nil)), "c:Order received|s:New order EM-1"},
		"sent":                                 {base("mpesa", false, event("shipped", "", staff)), "c:Your order is on its way+sms"},
		"ready":                                {base("cod", true, event("shipped", "", staff)), "c:Your order is ready to collect+sms"},
		"failed payment":                       {base("mpesa", false, event("cancelled", "Payment not completed: You cancelled the prompt.", nil)), "c:Payment not completed"},
		"cancelled by staff":                   {base("cod", true, event("cancelled", "Damaged", staff)), "c:Your order was cancelled+sms"},
		"cancelled by the customer":            {base("cod", true, event("cancelled", "", nil)), "c:Order cancelled|s:Customer cancelled EM-1"},
		"till sale":                            {shop, ""},
		"payment events":                       {refund, "c:Refund sent|c:We are checking your payment|s:Check the payment for EM-1"},
		"failed delivery":                      {missed, "c:We missed you+sms"},
	} {
		if got := titles(tc.doc, past); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if got := titles(base("cod", true, event("delivered", "", staff)), now.Add(time.Hour)); got != "" {
		t.Errorf("old events were announced: %q", got)
	}
	// What staff write about a payment stays with staff.
	for _, n := range orderNotices(decode(t, base("mpesa", false, event("cancelled", "Payment manually verified as failed: looks like fraud", staff))), past) {
		if strings.Contains(n.Body+n.SMS, "fraud") {
			t.Errorf("staff note shown to the customer: %s", n.Body)
		}
	}
}

func TestEmailAndSMSBodies(t *testing.T) {
	e := &Engine{cfg: config.Config{StorefrontURL: "https://shop.example"}}
	n := notice{Notification: Notification{Title: "Back in stock", Body: "Crème <b>& more</b>", Href: "/products/creme"}, SMS: "Crème – “rich” 🌸 is back.", Action: "Shop now"}
	_, html := e.emailBody(n, "<script>")
	if strings.Contains(html, "<script>") || strings.Contains(html, "<b>&") || !strings.Contains(html, `href="https://shop.example/products/creme"`) {
		t.Fatalf("email html: %s", html)
	}
	if got, want := e.smsBody(n), `Emmac Beauty: Creme - "rich"  is back. https://shop.example/products/creme`; got != want {
		t.Fatalf("sms: %q", got)
	}
	raw, err := buildEmail(&mail.Address{Name: "Emmac", Address: "a@x.co"}, &mail.Address{Address: "b@x.co"}, "id@x.co", Delivery{Subject: "Hi\r\nBcc: evil@x.co", Text: "t", HTML: html})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil || parsed.Header.Get("Bcc") != "" {
		t.Fatalf("header injected: %v %v", parsed, err)
	}
}

// Only a text that certainly was not sent may be tried again.
func TestSMSRetries(t *testing.T) {
	status, body := 0, ""
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status); _, _ = w.Write([]byte(body)) }))
	s := smsSender{cfg: config.SMSConfig{BaseURL: gateway.URL, Username: "u", APIKey: "k"}, client: gateway.Client()}
	recipient := func(code string) string {
		return `{"SMSMessageData":{"Recipients":[{"statusCode":` + code + `,"status":"X","messageId":"m"}]}}`
	}
	for _, tc := range []struct {
		status       int
		body         string
		ok, mayRetry bool
	}{
		{201, recipient("101"), true, false}, {201, recipient("405"), false, true}, {201, recipient("403"), false, false},
		{401, "", false, false}, {429, "", false, true}, {500, "", false, false}, {201, "oops", false, false},
	} {
		status, body = tc.status, tc.body
		_, err := s.Send(context.Background(), Delivery{To: "+254700000000", Text: "hi"})
		failed, _ := err.(*sendError)
		if (err == nil) != tc.ok || failed != nil && failed.retry != tc.mayRetry {
			t.Errorf("%d %s: %v", tc.status, tc.body, err)
		}
	}
	gateway.Close()
	_, err := s.Send(context.Background(), Delivery{})
	if failed, _ := err.(*sendError); failed == nil || !failed.retry {
		t.Errorf("unreachable gateway: %v", err)
	}
}
