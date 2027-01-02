package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	// Events older than this are history, not news.
	maxAge     = 24 * time.Hour
	sweepEvery = time.Minute
	// A routine sweep looks back this far; one after an outage, maxAge.
	sweepWindow = 10 * time.Minute
)

type Engine struct {
	cfg   config.Config
	store *repository.Store
	hub   *Hub
	email sender
	sms   sender
	// started is when notifications were first switched on for this database.
	// Nothing that happened before then is announced.
	started time.Time
	nudge   chan struct{}
}

func New(cfg config.Config, store *repository.Store) *Engine {
	return &Engine{
		cfg: cfg, store: store, hub: newHub(),
		email: smtpSender{cfg.SMTP},
		sms:   smsSender{cfg: cfg.SMS, client: &http.Client{Timeout: 20 * time.Second}},
		nudge: make(chan struct{}, 1),
	}
}

func (e *Engine) Hub() *Hub                                { return e.hub }
func (e *Engine) collection(name string) *mongo.Collection { return e.store.Collection(name) }

// Ready reports whether a channel can send.
func (e *Engine) Ready(channel string) bool {
	if s := e.sender(channel); s != nil {
		return s.Ready()
	}
	return false
}

func (e *Engine) sender(channel string) sender {
	switch channel {
	case ChannelEmail:
		return e.email
	case ChannelSMS:
		return e.sms
	}
	return nil
}

// Run watches for changes, creates notifications and sends what is queued
// until ctx ends, then closes every open stream.
func (e *Engine) Run(ctx context.Context) {
	defer e.hub.shutdown()
	if !e.Ready(ChannelEmail) {
		slog.Warn("email notifications are off: set SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASSWORD and EMAIL_FROM")
	}
	if !e.Ready(ChannelSMS) {
		slog.Warn("SMS notifications are off: set AFRICASTALKING_USERNAME and AFRICASTALKING_API_KEY")
	}
	for {
		err := e.markStarted(ctx)
		if err == nil {
			break
		}
		slog.Error("starting notifications", "error", err)
		if !wait(ctx, 5*time.Second) {
			return
		}
	}
	go e.sendQueued(ctx)
	go e.sweepRoutinely(ctx)
	for delay := time.Second; ctx.Err() == nil; {
		opened, err := e.watch(ctx)
		if ctx.Err() != nil {
			return
		}
		slog.Warn("notification watcher stopped; restarting", "error", err)
		if opened {
			delay = time.Second
		}
		if !wait(ctx, delay) {
			return
		}
		delay = min(delay*2, time.Minute)
	}
}

func wait(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (e *Engine) markStarted(ctx context.Context) error {
	var state struct {
		At time.Time `bson:"at"`
	}
	err := e.collection("notification_state").FindOneAndUpdate(ctx, bson.M{"_id": "started"}, bson.M{"$setOnInsert": bson.M{"at": time.Now().UTC()}}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&state)
	e.started = state.At
	return err
}

func (e *Engine) since() time.Time {
	if t := time.Now().Add(-maxAge); t.After(e.started) {
		return t
	}
	return e.started
}

type change struct {
	Operation string `bson:"operationType"`
	Namespace struct {
		Collection string `bson:"coll"`
	} `bson:"ns"`
	Key struct {
		ID bson.ObjectID `bson:"_id"`
	} `bson:"documentKey"`
}

// watch follows the change stream until it fails. Each time it opens it also
// sweeps, so nothing that happened while it was closed is missed.
func (e *Engine) watch(ctx context.Context) (bool, error) {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"ns.coll":       bson.M{"$in": bson.A{"orders", "products", "inventory_movements", "notifications"}},
			"operationType": bson.M{"$in": bson.A{"insert", "update", "replace"}},
		}}},
		// Ids only: what matters is read fresh, and products can be large.
		{{Key: "$project", Value: bson.M{"operationType": 1, "ns": 1, "documentKey": 1}}},
	}
	stream, err := e.store.Watch(ctx, pipeline)
	if err != nil {
		return false, err
	}
	defer stream.Close(context.WithoutCancel(ctx))
	go e.sweep(ctx, maxAge)
	for stream.Next(ctx) {
		var ev change
		if err := stream.Decode(&ev); err != nil {
			return true, err
		}
		if err := e.handle(ctx, ev); err != nil && ctx.Err() == nil {
			// The sweep tries it again.
			slog.Error("notification not created", "collection", ev.Namespace.Collection, "id", ev.Key.ID.Hex(), "error", err)
		}
	}
	return true, stream.Err()
}

func (e *Engine) handle(ctx context.Context, ev change) error {
	id := bson.M{"_id": ev.Key.ID}
	var err error
	switch ev.Namespace.Collection {
	case "orders":
		var o order
		if err = e.collection("orders").FindOne(ctx, id).Decode(&o); err == nil {
			// Open pages refresh for every change, announced or not.
			e.hub.changed(bson.NilObjectID, "orders")
			if !o.User.IsZero() {
				e.hub.changed(o.User, "orders")
			}
			err = e.orderChanged(ctx, o)
		}
	case "products":
		err = e.CheckProduct(ctx, ev.Key.ID)
	case "inventory_movements":
		e.hub.changed(bson.NilObjectID, "inventory")
		var m repository.Movement
		if err = e.collection("inventory_movements").FindOne(ctx, id).Decode(&m); err == nil && !m.At.Before(e.since()) {
			err = e.soldOut(ctx, m)
		}
	case "notifications":
		var n Notification
		if err = e.collection("notifications").FindOne(ctx, id).Decode(&n); err == nil {
			if ev.Operation == "insert" {
				e.hub.publish(n)
			} else {
				e.hub.changed(n.User, "notifications")
			}
		}
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil // Deleted since.
	}
	return err
}

func (e *Engine) orderChanged(ctx context.Context, o order) error {
	notices := orderNotices(o, e.since())
	if len(notices) == 0 {
		return nil
	}
	keys := bson.A{}
	for _, n := range notices {
		keys = append(keys, n.Key)
	}
	cur, err := e.collection("notifications").Find(ctx, bson.M{"key": bson.M{"$in": keys}}, options.Find().SetProjection(bson.M{"key": 1}))
	if err != nil {
		return err
	}
	var rows []struct {
		Key string `bson:"key"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return err
	}
	done := map[string]bool{}
	for _, row := range rows {
		done[row.Key] = true
	}
	for _, n := range notices {
		if done[n.Key] {
			continue
		}
		if err := e.create(ctx, n, nil); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) sweepRoutinely(ctx context.Context) {
	for wait(ctx, sweepEvery) {
		e.sweep(ctx, sweepWindow)
	}
}

// sweep finds anything the change stream missed.
func (e *Engine) sweep(ctx context.Context, window time.Duration) {
	from := time.Now().UTC().Add(-window)
	if since := e.since(); since.After(from) {
		from = since
	}
	if err := errors.Join(e.sweepOrders(ctx, from), e.sweepStock(ctx, from)); err != nil && ctx.Err() == nil {
		slog.Error("notification sweep", "error", err)
	}
}

func (e *Engine) sweepOrders(ctx context.Context, from time.Time) error {
	cur, err := e.collection("orders").Find(ctx, bson.M{"updatedAt": bson.M{"$gte": from}})
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	failed := []error{}
	for cur.Next(ctx) {
		var o order
		if err := cur.Decode(&o); err != nil {
			return err
		}
		failed = append(failed, e.orderChanged(ctx, o))
	}
	return errors.Join(append(failed, cur.Err())...)
}

func (e *Engine) sweepStock(ctx context.Context, from time.Time) error {
	var products []bson.ObjectID
	if err := e.collection("stock_alerts").Distinct(ctx, "product", bson.M{"status": "waiting"}).Decode(&products); err != nil {
		return err
	}
	failed := []error{}
	for _, id := range products {
		failed = append(failed, e.CheckProduct(ctx, id))
	}
	cur, err := e.collection("inventory_movements").Find(ctx, bson.M{"at": bson.M{"$gte": from}, "availableAfter": 0, "available": bson.M{"$lt": 0}})
	if err != nil {
		return errors.Join(append(failed, err)...)
	}
	var moves []repository.Movement
	if err := cur.All(ctx, &moves); err != nil {
		return errors.Join(append(failed, err)...)
	}
	for _, m := range moves {
		failed = append(failed, e.soldOut(ctx, m))
	}
	return errors.Join(failed...)
}

// create stores a notification and queues its messages in one transaction. A
// notification that already exists is left alone. When claim is given it runs
// first, and false means somebody else has dealt with it.
func (e *Engine) create(ctx context.Context, n notice, claim func(context.Context) (bool, error)) error {
	n.ID = bson.NewObjectID()
	n.CreatedAt = time.Now().UTC()
	deliveries := []Delivery{}
	if n.Audience == AudienceCustomer {
		u, err := e.store.Users().ActiveByID(ctx, n.User)
		if errors.Is(err, mongo.ErrNoDocuments) {
			if claim != nil {
				_, err = claim(ctx) // A closed account waits for nothing.
				return err
			}
			return nil
		}
		if err != nil {
			return err
		}
		deliveries = e.deliveries(n, u)
	}
	err := e.store.WithTransaction(ctx, func(ctx context.Context) error {
		if claim != nil {
			if won, err := claim(ctx); err != nil || !won {
				return err
			}
		}
		if _, err := e.collection("notifications").InsertOne(ctx, n.Notification); err != nil {
			return err
		}
		if len(deliveries) == 0 {
			return nil
		}
		_, err := e.collection("notification_deliveries").InsertMany(ctx, deliveries)
		return err
	})
	if mongo.IsDuplicateKeyError(err) {
		return nil
	}
	if err == nil && len(deliveries) > 0 {
		e.Nudge()
	}
	return err
}

// Contacts is where an account's stock alerts go: its email, and its phone or
// else the phone on its default address.
func Contacts(u domain.User) (email, phone string) {
	phone = u.Phone
	for _, a := range u.Addresses {
		if phone == "" && a.IsDefault {
			phone = a.Phone
		}
	}
	return u.Email, phone
}

func (e *Engine) deliveries(n notice, u domain.User) []Delivery {
	email, phone := Contacts(u)
	if n.EmailTo != "" {
		email = n.EmailTo
	}
	if n.Phone != "" {
		phone = n.Phone
	}
	out := []Delivery{}
	add := func(channel, to, text, html string) {
		if to == "" || slices.Contains(u.NotificationOptOuts, channel+":"+n.Topic) {
			return
		}
		d := Delivery{ID: bson.NewObjectID(), Key: n.Key + ":" + channel, Notification: n.ID, User: n.User, Type: n.Type, Channel: channel, To: to, Subject: n.Title, Text: text, HTML: html, Status: "queued", NextAttemptAt: n.CreatedAt, CreatedAt: n.CreatedAt}
		if !e.Ready(channel) {
			// Kept as a record, and never sent late by surprise when the
			// channel is set up; staff can send it then.
			d.Status, d.Error = "skipped", "This channel was not set up yet"
		}
		out = append(out, d)
	}
	if n.Email {
		text, html := e.emailBody(n, u.FirstName)
		add(ChannelEmail, email, text, html)
	}
	if n.SMS != "" {
		add(ChannelSMS, phone, e.smsBody(n), "")
	}
	return out
}
