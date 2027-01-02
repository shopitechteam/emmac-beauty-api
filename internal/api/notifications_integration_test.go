package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// mailbox is a minimal SMTP server that keeps what it is sent.
type mailbox struct {
	mu   sync.Mutex
	mail []string
}

func (m *mailbox) listen(t *testing.T) (host, port string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go m.serve(conn)
		}
	}()
	host, port, _ = net.SplitHostPort(l.Addr().String())
	return host, port
}

func (m *mailbox) serve(conn net.Conn) {
	defer conn.Close()
	in := bufio.NewReader(conn)
	fmt.Fprint(conn, "220 test\r\n")
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		switch {
		case strings.HasPrefix(line, "DATA"):
			fmt.Fprint(conn, "354 go\r\n")
			var body strings.Builder
			for {
				line, err := in.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				body.WriteString(line)
			}
			m.mu.Lock()
			m.mail = append(m.mail, body.String())
			m.mu.Unlock()
			fmt.Fprint(conn, "250 kept\r\n")
		case strings.HasPrefix(line, "QUIT"):
			fmt.Fprint(conn, "221 bye\r\n")
			return
		default:
			fmt.Fprint(conn, "250 ok\r\n")
		}
	}
}

func (m *mailbox) matching(text string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, mail := range m.mail {
		if strings.Contains(mail, text) {
			n++
		}
	}
	return n
}

// TestNotifications follows a shopper who waits for a sold-out item, is told
// when it returns, and orders it: in the app, by email and by SMS, live, and
// once each although two API instances are watching.
func TestNotifications(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	inbox := &mailbox{}
	smtpHost, smtpPort := inbox.listen(t)
	var smsMu sync.Mutex
	var texts []string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("apiKey") != "test-key" || r.FormValue("username") != "shop" || r.URL.Path != "/version1/messaging" {
			w.WriteHeader(401)
			return
		}
		smsMu.Lock()
		texts = append(texts, r.FormValue("to")+" "+r.FormValue("message"))
		smsMu.Unlock()
		w.WriteHeader(201)
		fmt.Fprint(w, `{"SMSMessageData":{"Message":"Sent to 1/1","Recipients":[{"statusCode":101,"number":"x","status":"Success","cost":"KES 0.8","messageId":"ATXid_1"}]}}`)
	}))
	defer gateway.Close()
	sent := func(text string) int {
		smsMu.Lock()
		defer smsMu.Unlock()
		n := 0
		for _, s := range texts {
			if strings.Contains(s, text) {
				n++
			}
		}
		return n
	}
	cfg := config.Config{Host: "127.0.0.1", Port: "0", Version: "v1", MongoURI: uri, RedisURL: "redis://127.0.0.1:1", Database: "emmac_notify_test_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""), JWTSecret: strings.Repeat("s", 32), AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour, BcryptCost: 4, CORSOrigins: map[string]bool{}, APIKeys: map[string]bool{},
		StorefrontURL: "https://shop.example", SMTP: config.SMTPConfig{Host: smtpHost, Port: smtpPort, From: "Emmac Beauty <hello@shop.example>"}, SMS: config.SMSConfig{BaseURL: gateway.URL, Username: "shop", APIKey: "test-key"}}
	a, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	defer a.store.Drop(ctx)
	second, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close(ctx)
	server := httptest.NewUnstartedServer(a.Router())
	// The stream must outlive the API's own request timeouts.
	server.Config.ReadTimeout, server.Config.WriteTimeout = time.Second, 2*time.Second
	server.Start()
	defer server.Close()
	second.Router()
	running, stop := context.WithCancel(ctx)
	defer stop()

	request := func(method, path, token, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, server.URL+"/api/v1"+path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", "test-"+bson.NewObjectID().Hex())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return res.StatusCode, out
	}
	must := func(want int, method, path, token, body string) map[string]any {
		t.Helper()
		status, res := request(method, path, token, body)
		if status != want {
			t.Fatalf("%s %s: %d %v", method, path, status, res)
		}
		data, _ := res["data"].(map[string]any)
		return data
	}
	eventually := func(what string, check func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			if check() {
				return
			}
		}
		t.Fatalf("never happened: %s", what)
	}
	token := func(data map[string]any) string { return data["tokens"].(map[string]any)["accessToken"].(string) }
	register := func(email string) string {
		t.Helper()
		return token(must(201, "POST", "/auth/register", "", `{"email":"`+email+`","password":"Password123","firstName":"Wanjiru","lastName":"Kamau","phone":"+254712345678"}`))
	}
	register("admin@example.com")
	if _, err := a.store.Collection("users").UpdateOne(ctx, bson.M{"email": "admin@example.com"}, bson.M{"$set": bson.M{"roles": bson.A{"customer", "admin"}}}); err != nil {
		t.Fatal(err)
	}
	admin := token(must(200, "POST", "/auth/admin/login", "", `{"email":"admin@example.com","password":"Password123"}`))
	buyer, quiet := register("buyer@example.com"), register("quiet@example.com")
	category := bson.NewObjectID()
	if _, err := a.store.Collection("categories").InsertOne(ctx, bson.M{"_id": category, "name": "Skin", "slug": "skin"}); err != nil {
		t.Fatal(err)
	}
	product := must(201, "POST", "/admin/products", admin, `{"name":"Pawpaw Soap","description":"Soap","brand":"Emmac","categoryId":"`+category.Hex()+`","status":"active","variants":[{"sku":"PAW-1","price":400,"stock":0},{"sku":"PAW-2","price":900,"stock":3}]}`)
	pid := product["id"].(string)
	vid := product["variants"].([]any)[0].(map[string]any)["id"].(string)
	inStock := product["variants"].([]any)[1].(map[string]any)["id"].(string)

	// Waiting: once per person, never for something in stock.
	ask := `{"productId":"` + pid + `","variantId":"` + vid + `"}`
	if status, _ := request("POST", "/stock-alerts", "", ask); status != 401 {
		t.Fatalf("signed-out alert: %d", status)
	}
	if status, _ := request("POST", "/stock-alerts", buyer, `{"productId":"`+pid+`","variantId":"`+inStock+`"}`); status != 409 {
		t.Fatalf("alert for stocked item: %d", status)
	}
	must(201, "POST", "/stock-alerts", buyer, ask)
	reach := must(201, "POST", "/stock-alerts", buyer, ask)["reach"].(map[string]any)
	if reach["email"] != "buyer@example.com" || reach["sms"] != "+254712345678" {
		t.Fatalf("reach: %v", reach)
	}
	must(200, "PUT", "/notifications/preferences", quiet, `{"sms":{"stock":false}}`)
	must(201, "POST", "/stock-alerts", quiet, ask)
	demand := must(200, "GET", "/admin/stock-alerts", admin, "")
	if demand["waiting"] != float64(2) {
		t.Fatalf("demand: %v", demand)
	}
	reorder := must(200, "GET", "/admin/stock/reorder", admin, "")["items"].([]any)
	if len(reorder) != 1 || reorder[0].(map[string]any)["waiting"] != float64(2) {
		t.Fatalf("reorder should list what customers wait for: %v", reorder)
	}
	if status, _ := request("GET", "/admin/notifications", buyer, ""); status != 403 {
		t.Fatalf("customer read staff notifications: %d", status)
	}

	// Nothing from before notifications were switched on is announced.
	finished := make(chan struct{}, 2)
	for _, app := range []*App{a, second} {
		go func() { app.RunNotifications(running); finished <- struct{}{} }()
	}
	eventually("both instances watch", func() bool {
		n, _ := a.store.Collection("notification_state").CountDocuments(ctx, bson.M{})
		return n == 1
	})
	time.Sleep(500 * time.Millisecond)

	listen := func(path, token string) func(string) bool {
		t.Helper()
		req, _ := http.NewRequestWithContext(running, "GET", server.URL+"/api/v1"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("stream %s: %v %v", path, res, err)
		}
		var mu sync.Mutex
		var seen strings.Builder
		go func() {
			defer res.Body.Close()
			lines := bufio.NewScanner(res.Body)
			for lines.Scan() {
				mu.Lock()
				seen.WriteString(lines.Text() + "\n")
				mu.Unlock()
			}
		}()
		return func(text string) bool { mu.Lock(); defer mu.Unlock(); return strings.Contains(seen.String(), text) }
	}
	live, staffLive := listen("/notifications/stream", buyer), listen("/admin/notifications/stream", admin)
	eventually("stream opens", func() bool { return live("event: ready") && staffLive("event: ready") })
	time.Sleep(2500 * time.Millisecond) // Longer than the server's timeouts.

	unread := func(token string) float64 {
		return must(200, "GET", "/notifications/unread-count", token, "")["unread"].(float64)
	}
	must(200, "POST", "/admin/products/"+pid+"/stock", admin, `{"variantId":"`+vid+`","delta":2,"reason":"Delivery"}`)
	eventually("back in stock, live", func() bool { return live(`"title":"Back in stock"`) })
	eventually("back in stock, by email", func() bool { return inbox.matching("Subject: Back in stock") == 2 })
	eventually("back in stock, by SMS", func() bool { return sent("is back in stock") == 1 })
	smsMu.Lock()
	if want := "+254712345678 Emmac Beauty: Pawpaw Soap is back in stock. Order soon: https://shop.example/products/"; !strings.HasPrefix(texts[0], want) {
		t.Fatalf("sms: %q", texts[0])
	}
	smsMu.Unlock()
	if unread(buyer) != 1 || unread(quiet) != 1 {
		t.Fatalf("unread: %v %v", unread(buyer), unread(quiet))
	}
	if left := must(200, "GET", "/stock-alerts?productId="+pid, buyer, "")["items"].([]any); len(left) != 0 {
		t.Fatalf("a used alert still waits: %v", left)
	}

	// Ordering: the customer and staff hear of each step once.
	must(201, "POST", "/cart/items", buyer, `{"productId":"`+pid+`","variantId":"`+vid+`","quantity":2}`)
	order := must(201, "POST", "/orders", buyer, `{"deliveryOptionId":"pickup","paymentMethod":"cod","address":{"firstName":"Wanjiru","lastName":"Kamau","phone":"0712345678","addressLine":"Shop","town":"Nyahururu","county":"Laikipia"}}`)["order"].(map[string]any)
	id, reference := order["id"].(string), order["reference"].(string)
	eventually("order received", func() bool { return live(`"title":"Order received"`) })
	eventually("staff see the order", func() bool { return staffLive(`"title":"New order ` + reference) })
	eventually("staff see it sold out", func() bool { return staffLive(`"title":"Sold out"`) })
	must(200, "PATCH", "/admin/orders/"+id+"/status", admin, `{"status":"processing"}`)
	must(200, "PATCH", "/admin/orders/"+id+"/status", admin, `{"status":"shipped"}`)
	eventually("ready to collect", func() bool {
		return live(`"title":"Your order is ready to collect"`) && sent("is ready to collect") == 1
	})
	must(200, "POST", "/admin/orders/"+id+"/notes", admin, `{"body":"Customer called"}`) // A change with nothing to announce.
	eventually("every email sent", func() bool { return inbox.matching(reference) == 3 })
	time.Sleep(500 * time.Millisecond)
	if inbox.matching(reference) != 3 || sent(reference) != 1 || inbox.matching("Subject: Back in stock") != 2 || sent("is back in stock") != 1 {
		t.Fatalf("told more than once: %d order emails, %d order texts", inbox.matching(reference), sent(reference))
	}
	if n, _ := a.store.Collection("notification_deliveries").CountDocuments(ctx, bson.M{"status": bson.M{"$ne": "sent"}}); n != 0 {
		t.Fatalf("%d messages not recorded as sent", n)
	}

	// Reading is per person, and reaches other open tabs.
	if got := unread(buyer); got != 4 {
		t.Fatalf("unread before reading: %v", got)
	}
	first := func(token, path string) string {
		return must(200, "GET", path, token, "")["items"].([]any)[0].(map[string]any)["id"].(string)
	}
	if got := must(200, "POST", "/notifications/read", quiet, `{"ids":["`+first(buyer, "/notifications")+`"]}`)["unread"]; got != float64(1) {
		t.Fatalf("read someone else's notification: %v", got)
	}
	if unread(buyer) != 4 {
		t.Fatal("another customer marked it as read")
	}
	if got := must(200, "POST", "/notifications/read", buyer, `{"ids":["`+first(buyer, "/notifications")+`"]}`)["unread"]; got != float64(3) {
		t.Fatalf("unread after one: %v", got)
	}
	eventually("other tabs hear it was read", func() bool { return live(`"notifications"`) })
	if got := must(200, "POST", "/notifications/read", buyer, `{"all":true}`)["unread"]; got != float64(0) {
		t.Fatalf("unread after all: %v", got)
	}
	must(200, "POST", "/admin/notifications/read", admin, `{"all":true}`)
	if got := must(200, "GET", "/admin/notifications/unread-count", admin, "")["unread"]; got != float64(0) {
		t.Fatalf("staff unread: %v", got)
	}

	// Closing the account removes the contact details kept with messages.
	must(200, "DELETE", "/auth/me", quiet, `{"password":"Password123"}`)
	if n, _ := a.store.Collection("notification_deliveries").CountDocuments(ctx, bson.M{"to": "quiet@example.com"}); n != 0 {
		t.Fatalf("%d messages kept for a closed account", n)
	}
	stop()
	for range 2 {
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("notifications did not stop")
		}
	}
}
