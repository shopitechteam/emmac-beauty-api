package notify

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	sendWorkers = 4
	sendTimeout = 30 * time.Second
	// A message still "sending" after this long lost its worker.
	lockExpires = 5 * time.Minute
)

// How long to wait after each failed attempt before the next.
var backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

// Nudge makes the worker look at the queue now.
func (e *Engine) Nudge() {
	select {
	case e.nudge <- struct{}{}:
	default:
	}
}

func (e *Engine) sendQueued(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		if err := e.releaseStuck(ctx); err != nil && ctx.Err() == nil {
			slog.Error("notification queue", "error", err)
		}
		e.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-e.nudge:
		}
	}
}

func (e *Engine) drain(ctx context.Context) {
	var workers sync.WaitGroup
	for range sendWorkers {
		workers.Go(func() {
			for ctx.Err() == nil {
				d, found, err := e.claim(ctx)
				if err != nil {
					if ctx.Err() == nil {
						slog.Error("notification queue", "error", err)
					}
					return
				}
				if !found {
					return
				}
				e.deliver(ctx, d)
			}
		})
	}
	workers.Wait()
}

// claim takes the next due message. Only one worker, in any process, gets it.
func (e *Engine) claim(ctx context.Context) (Delivery, bool, error) {
	now := time.Now().UTC()
	var d Delivery
	err := e.collection("notification_deliveries").FindOneAndUpdate(ctx,
		bson.M{"status": "queued", "nextAttemptAt": bson.M{"$lte": now}},
		bson.M{"$set": bson.M{"status": "sending", "lockedAt": now}, "$inc": bson.M{"attempts": 1}},
		options.FindOneAndUpdate().SetSort(bson.D{{Key: "nextAttemptAt", Value: 1}}).SetReturnDocument(options.After)).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return d, false, nil
	}
	return d, err == nil, err
}

func (e *Engine) deliver(ctx context.Context, d Delivery) {
	// A message being sent when the API stops is finished and recorded.
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer done()
	set, unset := bson.M{}, bson.M{"lockedAt": ""}
	if s := e.sender(d.Channel); s == nil || !s.Ready() {
		set["status"], set["error"] = "skipped", "This channel is not set up"
	} else if id, err := s.Send(ctx, d); err == nil {
		set["status"], set["sentAt"], set["providerId"] = "sent", time.Now().UTC(), id
		unset["error"] = ""
	} else {
		set["status"], set["error"] = "failed", err.Error()
		var failed *sendError
		if errors.As(err, &failed) && failed.retry && d.Attempts <= len(backoff) {
			set["status"], set["nextAttemptAt"] = "queued", time.Now().UTC().Add(backoff[d.Attempts-1])
		}
		slog.Warn("message not sent", "channel", d.Channel, "delivery", d.ID.Hex(), "attempt", d.Attempts, "status", set["status"], "error", err)
	}
	record, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if _, err := e.collection("notification_deliveries").UpdateOne(record, bson.M{"_id": d.ID, "status": "sending"}, bson.M{"$set": set, "$unset": unset}); err != nil {
		slog.Error("recording a sent message", "delivery", d.ID.Hex(), "error", err)
	}
}

// releaseStuck deals with messages whose worker died mid-send. An email goes
// again; an SMS may already have been sent, so staff decide.
func (e *Engine) releaseStuck(ctx context.Context) error {
	now := time.Now().UTC()
	stuck := func(channel string) bson.M {
		return bson.M{"status": "sending", "lockedAt": bson.M{"$lt": now.Add(-lockExpires)}, "channel": channel}
	}
	_, emailErr := e.collection("notification_deliveries").UpdateMany(ctx, stuck(ChannelEmail), bson.M{"$set": bson.M{"status": "queued", "nextAttemptAt": now}, "$unset": bson.M{"lockedAt": ""}})
	_, smsErr := e.collection("notification_deliveries").UpdateMany(ctx, stuck(ChannelSMS), bson.M{"$set": bson.M{"status": "failed", "error": "Interrupted while sending; the SMS may have been sent"}, "$unset": bson.M{"lockedAt": ""}})
	return errors.Join(emailErr, smsErr)
}

// Resend queues a failed or skipped message again.
func (e *Engine) Resend(ctx context.Context, id bson.ObjectID) (Delivery, error) {
	var d Delivery
	err := e.collection("notification_deliveries").FindOneAndUpdate(ctx,
		bson.M{"_id": id, "status": bson.M{"$in": bson.A{"failed", "skipped"}}},
		bson.M{"$set": bson.M{"status": "queued", "attempts": 0, "nextAttemptAt": time.Now().UTC()}, "$unset": bson.M{"error": ""}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&d)
	if err == nil {
		e.Nudge()
	}
	return d, err
}
