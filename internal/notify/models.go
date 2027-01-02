// Package notify tells customers and staff what happened: in the app at once,
// and by email and SMS through a queue.
//
// It watches the database rather than being called by each handler, so every
// way an order or a product's stock can change (staff, M-Pesa callbacks,
// reconcilers, deliveries, stock counts) is covered by the same code:
//
//	orders, products, inventory_movements
//	        │ change stream, plus a sweep for anything missed
//	        ▼
//	notification + its email and SMS queue entries (one transaction)
//	        │                         │
//	        ▼ change stream           ▼ queue worker, with retries
//	open browser streams (Hub)   SMTP / Africa's Talking
//
// Each notification has a unique key made from the event it describes, so
// several API instances can watch at once and still tell a person only once.
package notify

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	AudienceCustomer = "customer"
	AudienceStaff    = "staff"

	TopicOrders = "orders"
	TopicStock  = "stock"

	ChannelEmail = "email"
	ChannelSMS   = "sms"
)

// OptOuts are the messages a customer can turn off. Everything is on until
// then; in-app notifications are always kept.
var OptOuts = []string{"email:orders", "email:stock", "sms:orders", "sms:stock"}

type Notification struct {
	ID       bson.ObjectID `bson:"_id" json:"id"`
	Key      string        `bson:"key" json:"-"`
	Audience string        `bson:"audience" json:"-"`
	User     bson.ObjectID `bson:"user,omitempty" json:"-"`
	Type     string        `bson:"type" json:"type"`
	Topic    string        `bson:"topic" json:"topic"`
	Title    string        `bson:"title" json:"title"`
	Body     string        `bson:"body" json:"body"`
	// Href is a path in the app the audience uses: storefront or admin.
	Href     string `bson:"href" json:"href"`
	ImageURL string `bson:"imageUrl,omitempty" json:"imageUrl,omitempty"`
	// ReadAt is when a customer read it; ReadBy lists the staff who did.
	ReadAt    *time.Time      `bson:"readAt" json:"readAt"`
	ReadBy    []bson.ObjectID `bson:"readBy,omitempty" json:"-"`
	CreatedAt time.Time       `bson:"createdAt" json:"createdAt"`
}

// A Delivery is one email or SMS in the queue, kept as a record once sent.
type Delivery struct {
	ID           bson.ObjectID `bson:"_id" json:"id"`
	Key          string        `bson:"key" json:"-"`
	Notification bson.ObjectID `bson:"notification" json:"notificationId"`
	User         bson.ObjectID `bson:"user" json:"-"`
	Type         string        `bson:"type" json:"type"`
	Channel      string        `bson:"channel" json:"channel"`
	To           string        `bson:"to" json:"to"`
	Subject      string        `bson:"subject" json:"subject"`
	Text         string        `bson:"text" json:"text"`
	HTML         string        `bson:"html,omitempty" json:"-"`
	// Status: queued, sending, sent, failed, or skipped (channel not set up).
	Status        string     `bson:"status" json:"status"`
	Attempts      int        `bson:"attempts" json:"attempts"`
	NextAttemptAt time.Time  `bson:"nextAttemptAt" json:"nextAttemptAt"`
	LockedAt      *time.Time `bson:"lockedAt,omitempty" json:"-"`
	Error         string     `bson:"error,omitempty" json:"error,omitempty"`
	ProviderID    string     `bson:"providerId,omitempty" json:"providerId,omitempty"`
	SentAt        *time.Time `bson:"sentAt,omitempty" json:"sentAt,omitempty"`
	CreatedAt     time.Time  `bson:"createdAt" json:"createdAt"`
}

// A StockAlert is a customer waiting for one option of a product.
type StockAlert struct {
	ID         bson.ObjectID `bson:"_id"`
	User       bson.ObjectID `bson:"user"`
	Product    bson.ObjectID `bson:"product"`
	Variant    bson.ObjectID `bson:"variant"`
	Status     string        `bson:"status"` // waiting, notified or cancelled
	CreatedAt  time.Time     `bson:"createdAt"`
	NotifiedAt *time.Time    `bson:"notifiedAt,omitempty"`
}

// notice is a notification about to be created, with what to send besides.
type notice struct {
	Notification
	// Email sends the notification by email; SMS, when set, is the text to send.
	Email bool
	SMS   string
	// EmailTo and Phone override the account's own contacts, as an order does.
	EmailTo string
	Phone   string
	// Action labels the email's button.
	Action string
	// At is when the event happened.
	At time.Time
}
