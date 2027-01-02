// Package notifications serves the in-app notifications of customers and
// staff, their live stream, back-in-stock alerts, and the record of emails and
// texts sent. What creates them is internal/notify.
package notifications

import (
	"slices"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/notify"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Handler struct {
	store    *repository.Store
	identity *auth.Handler
	engine   *notify.Engine
}

func New(store *repository.Store, identity *auth.Handler, engine *notify.Engine) *Handler {
	return &Handler{store: store, identity: identity, engine: engine}
}

func (a *Handler) collection(name string) *mongo.Collection { return a.store.Collection(name) }

func (a *Handler) Register(v *gin.RouterGroup, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	mine := v.Group("/notifications", a.identity.Require())
	a.registerInbox(mine, customerInbox, rateLimit)
	mine.GET("/preferences", a.preferences)
	mine.PUT("/preferences", rateLimit("notification-preferences", 30, time.Minute), a.savePreferences)

	alerts := v.Group("/stock-alerts", a.identity.Require())
	alerts.GET("", a.listAlerts)
	alerts.POST("", rateLimit("stock-alerts", 30, time.Minute), a.createAlert)
	alerts.DELETE("/:variantId", a.deleteAlert)

	staff := v.Group("/admin/notifications", a.identity.Require(), a.identity.StaffOnly())
	a.registerInbox(staff, staffInbox, rateLimit)
	staff.GET("/deliveries", a.listDeliveries)
	v.POST("/admin/notifications/deliveries/:id/resend", a.identity.Require(), a.identity.AdminOnly(), a.resend)
	v.GET("/admin/stock-alerts", a.identity.Require(), a.identity.StaffOnly(), a.demand)
}

// An inbox is one person's view of notifications: a customer's own, or the
// shared staff list with each person's own read marks.
type inbox struct {
	staff  bool
	all    func(c *gin.Context) bson.M
	unread func(c *gin.Context) bson.M
	read   func(c *gin.Context) bson.M // the update that marks as read
}

var customerInbox = inbox{
	all: func(c *gin.Context) bson.M { return bson.M{"user": auth.CurrentUser(c).ID} },
	unread: func(c *gin.Context) bson.M {
		return bson.M{"user": auth.CurrentUser(c).ID, "readAt": nil}
	},
	read: func(*gin.Context) bson.M { return bson.M{"$set": bson.M{"readAt": time.Now().UTC()}} },
}

// Staff see what happened since they joined.
var staffInbox = inbox{
	staff: true,
	all: func(c *gin.Context) bson.M {
		return bson.M{"audience": notify.AudienceStaff, "createdAt": bson.M{"$gte": auth.CurrentUser(c).CreatedAt}}
	},
	unread: func(c *gin.Context) bson.M {
		u := auth.CurrentUser(c)
		return bson.M{"audience": notify.AudienceStaff, "createdAt": bson.M{"$gte": u.CreatedAt}, "readBy": bson.M{"$ne": u.ID}}
	},
	read: func(c *gin.Context) bson.M { return bson.M{"$addToSet": bson.M{"readBy": auth.CurrentUser(c).ID}} },
}

// maxUnread is as far as a badge counts; it shows 99+ above that.
const maxUnread = 100

func (a *Handler) registerInbox(g *gin.RouterGroup, box inbox, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	g.GET("", func(c *gin.Context) { a.list(c, box) })
	g.GET("/unread-count", func(c *gin.Context) {
		if n, ok := a.unread(c, box); ok {
			httpx.Success(c, 200, gin.H{"unread": n})
		}
	})
	g.POST("/read", func(c *gin.Context) { a.markRead(c, box) })
	g.GET("/stream", rateLimit("notification-stream", 60, time.Minute), func(c *gin.Context) { a.stream(c, box.staff) })
}

func (a *Handler) unread(c *gin.Context, box inbox) (int64, bool) {
	n, err := a.collection("notifications").CountDocuments(c.Request.Context(), box.unread(c), options.Count().SetLimit(maxUnread))
	if err != nil {
		httpx.Internal(c, err)
		return 0, false
	}
	return n, true
}

func (a *Handler) list(c *gin.Context, box inbox) {
	ctx := c.Request.Context()
	page, limit := httpx.PageLimit(c)
	filter := box.all(c)
	if c.Query("unread") == "true" {
		filter = box.unread(c)
	}
	total, err := a.collection("notifications").CountDocuments(ctx, filter)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cur, err := a.collection("notifications").Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}).SetSkip((page-1)*limit).SetLimit(limit))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows := []notify.Notification{}
	if err := cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	if box.staff {
		me := auth.CurrentUser(c).ID
		for i := range rows {
			if slices.Contains(rows[i].ReadBy, me) {
				rows[i].ReadAt = &rows[i].CreatedAt
			}
		}
	}
	httpx.PageResponse(c, rows, total, page, limit)
}

// markRead marks the given notifications, or all of them, and returns how
// many are still unread.
func (a *Handler) markRead(c *gin.Context, box inbox) {
	var in struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	if c.ShouldBindJSON(&in) != nil || !in.All && len(in.IDs) == 0 || len(in.IDs) > 100 {
		httpx.Bad(c, "Send the ids to mark as read, or all")
		return
	}
	filter := box.unread(c)
	if !in.All {
		ids := bson.A{}
		for _, raw := range in.IDs {
			id, err := bson.ObjectIDFromHex(raw)
			if err != nil {
				httpx.Bad(c, "Invalid notification id")
				return
			}
			ids = append(ids, id)
		}
		filter["_id"] = bson.M{"$in": ids}
	}
	if _, err := a.collection("notifications").UpdateMany(c.Request.Context(), filter, box.read(c)); err != nil {
		httpx.Internal(c, err)
		return
	}
	if n, ok := a.unread(c, box); ok {
		httpx.Success(c, 200, gin.H{"unread": n})
	}
}

// preferencesView is each message as on or off, with whether the shop can
// send on that channel at all.
func (a *Handler) preferencesView(optOuts []string, email, phone string) gin.H {
	on := func(name string) bool { return !slices.Contains(optOuts, name) }
	return gin.H{
		"email": gin.H{"available": a.engine.Ready(notify.ChannelEmail), "to": email, "orders": on("email:orders"), "stock": on("email:stock")},
		"sms":   gin.H{"available": a.engine.Ready(notify.ChannelSMS), "to": phone, "orders": on("sms:orders"), "stock": on("sms:stock")},
	}
}

func (a *Handler) preferences(c *gin.Context) {
	u := auth.CurrentUser(c)
	email, phone := notify.Contacts(u)
	httpx.Success(c, 200, a.preferencesView(u.NotificationOptOuts, email, phone))
}

func (a *Handler) savePreferences(c *gin.Context) {
	type topics struct {
		Orders *bool `json:"orders"`
		Stock  *bool `json:"stock"`
	}
	var in struct {
		Email topics `json:"email"`
		SMS   topics `json:"sms"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid notification settings")
		return
	}
	u := auth.CurrentUser(c)
	wanted := map[string]*bool{"email:orders": in.Email.Orders, "email:stock": in.Email.Stock, "sms:orders": in.SMS.Orders, "sms:stock": in.SMS.Stock}
	off := []string{}
	for _, name := range notify.OptOuts {
		if on := wanted[name]; on != nil && !*on || on == nil && slices.Contains(u.NotificationOptOuts, name) {
			off = append(off, name)
		}
	}
	// updatedAt is left alone: address edits are pinned to it.
	if _, err := a.collection("users").UpdateByID(c.Request.Context(), u.ID, bson.M{"$set": bson.M{"notificationOptOuts": off}}); err != nil {
		httpx.Internal(c, err)
		return
	}
	email, phone := notify.Contacts(u)
	httpx.Success(c, 200, a.preferencesView(off, email, phone))
}
