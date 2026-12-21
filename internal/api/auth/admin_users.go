package auth

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// RegisterAdmin adds the staff view of customer accounts.
func (a *Handler) RegisterAdmin(v *gin.RouterGroup) {
	admin := v.Group("/admin/users", a.Require(), a.AdminOnly())
	admin.GET("", a.listUsers)
	admin.GET("/:id", a.getUser)
	admin.PATCH("/:id/status", a.setUserStatus)
}

type customerStats struct {
	Orders     int        `bson:"orders"`
	Spent      int        `bson:"spent"`
	LastOrder  *time.Time `bson:"lastOrder"`
	OpenOrders int        `bson:"open"`
}

// adminUser is what staff see. It never includes the password hash, refresh
// tokens or session version.
func adminUser(u user, lastLogin *time.Time, stats customerStats) gin.H {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	return gin.H{"id": u.ID.Hex(), "name": name, "firstName": u.FirstName, "lastName": u.LastName, "email": u.Email, "phone": u.Phone, "roles": httpx.NonNil(u.Roles), "status": u.Status, "emailVerified": u.EmailVerified, "createdAt": u.CreatedAt, "lastLoginAt": lastLogin, "orderCount": stats.Orders, "totalSpent": stats.Spent, "lastOrderAt": stats.LastOrder, "openOrders": stats.OpenOrders}
}

// userRow decodes a user with the login time the domain type leaves out. The
// embedded field must be exported for the decoder to inline it.
type userRow struct {
	User        domain.User `bson:",inline"`
	LastLoginAt *time.Time  `bson:"lastLoginAt"`
}

// statsFor totals each customer's orders: count and last order exclude
// cancelled ones, and spend counts only money received.
func (a *Handler) statsFor(c *gin.Context, ids bson.A) (map[bson.ObjectID]customerStats, error) {
	out := map[bson.ObjectID]customerStats{}
	if len(ids) == 0 {
		return out, nil
	}
	ctx := c.Request.Context()
	notCancelled := bson.M{"$ne": bson.A{"$status", "cancelled"}}
	cur, err := a.store.Collection("orders").Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"user": bson.M{"$in": ids}}}},
		{{Key: "$group", Value: bson.M{
			"_id":       "$user",
			"orders":    bson.M{"$sum": bson.M{"$cond": bson.A{notCancelled, 1, 0}}},
			"spent":     bson.M{"$sum": bson.M{"$cond": bson.A{bson.M{"$eq": bson.A{"$payment.status", "paid"}}, "$totals.total", 0}}},
			"lastOrder": bson.M{"$max": bson.M{"$cond": bson.A{notCancelled, "$createdAt", nil}}},
			"open":      bson.M{"$sum": bson.M{"$cond": bson.A{bson.M{"$in": bson.A{"$status", bson.A{"pending", "processing", "shipped"}}}, 1, 0}}},
		}}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID    bson.ObjectID `bson:"_id"`
		Stats customerStats `bson:",inline"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = r.Stats
	}
	return out, nil
}

// listUsers: q (name, email or phone), role (customer|admin),
// status (active|suspended|closed), page, limit. Newest accounts first.
func (a *Handler) listUsers(c *gin.Context) {
	filter := bson.M{}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		term := bson.M{"$regex": regexp.QuoteMeta(q), "$options": "i"}
		filter["$or"] = bson.A{bson.M{"email": term}, bson.M{"firstName": term}, bson.M{"lastName": term}, bson.M{"phone": term}}
	}
	switch role := c.Query("role"); role {
	case "":
	case "customer", "admin":
		filter["roles"] = role
	default:
		httpx.Bad(c, "role must be customer or admin")
		return
	}
	switch status := c.Query("status"); status {
	case "":
	case "active", "suspended", "closed":
		filter["status"] = status
	default:
		httpx.Bad(c, "status must be active, suspended or closed")
		return
	}
	ctx := c.Request.Context()
	page, limit := httpx.PageLimit(c)
	total, err := a.store.Collection("users").CountDocuments(ctx, filter)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cur, err := a.store.Collection("users").Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetSkip((page-1)*limit).SetLimit(limit).SetProjection(bson.M{"passwordHash": 0, "refreshTokens": 0, "addresses": 0}))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows := []userRow{}
	if err = cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	ids := bson.A{}
	for _, r := range rows {
		ids = append(ids, r.User.ID)
	}
	stats, err := a.statsFor(c, ids)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, adminUser(r.User, r.LastLoginAt, stats[r.User.ID]))
	}
	httpx.PageResponse(c, items, total, page, limit)
}

// getUser adds saved addresses to the list row, for answering a customer.
func (a *Handler) getUser(c *gin.Context) {
	id, ok := httpx.IDParam(c)
	if !ok {
		return
	}
	var r userRow
	err := a.store.Collection("users").FindOne(c.Request.Context(), bson.M{"_id": id}, options.FindOne().SetProjection(bson.M{"passwordHash": 0, "refreshTokens": 0})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.NotFound(c, "User")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	stats, err := a.statsFor(c, bson.A{r.User.ID})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	out := adminUser(r.User, r.LastLoginAt, stats[r.User.ID])
	out["addresses"] = httpx.NonNil(r.User.Addresses)
	httpx.Success(c, 200, out)
}

// setUserStatus suspends or restores an account. Suspending also ends every
// session at once: refresh tokens are dropped and access tokens stop working
// because the session version moves on.
func (a *Handler) setUserStatus(c *gin.Context) {
	id, ok := httpx.IDParam(c)
	if !ok {
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if c.ShouldBindJSON(&in) != nil || (in.Status != "active" && in.Status != "suspended") {
		httpx.Bad(c, "status must be active or suspended")
		return
	}
	if id == CurrentUser(c).ID {
		httpx.Failure(c, 409, "CONFLICT", "You cannot change your own account status")
		return
	}
	ctx := c.Request.Context()
	var target user
	err := a.store.Collection("users").FindOne(ctx, bson.M{"_id": id}).Decode(&target)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.NotFound(c, "User")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	switch {
	case target.Status == "closed":
		httpx.Failure(c, 409, "CONFLICT", "This account was closed by its owner and cannot be changed")
		return
	case in.Status == "suspended" && service.HasRole(target.Roles, "admin"):
		httpx.Failure(c, 409, "CONFLICT", "Staff accounts cannot be suspended here")
		return
	}
	if target.Status != in.Status {
		update := bson.M{"$set": bson.M{"status": in.Status, "updatedAt": time.Now().UTC()}}
		if in.Status == "suspended" {
			update["$set"].(bson.M)["refreshTokens"] = bson.A{}
			update["$inc"] = bson.M{"sessionVersion": 1}
		}
		res, err := a.store.Collection("users").UpdateOne(ctx, bson.M{"_id": id, "status": target.Status}, update)
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if res.MatchedCount == 0 {
			httpx.Failure(c, 409, "CONFLICT", "This account changed; reload and try again")
			return
		}
	}
	a.getUser(c)
}
