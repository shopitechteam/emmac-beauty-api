package content

import (
	"crypto/rand"
	"encoding/hex"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// subscribers is the collection the earlier Node API created; existing
// sign-ups live there.
func (a *Handler) subscribers() *mongo.Collection { return a.collection("subscribers") }

type subscriber struct {
	ID               bson.ObjectID `bson:"_id"`
	Email            string        `bson:"email"`
	Name             string        `bson:"name"`
	Source           string        `bson:"source"`
	IsActive         bool          `bson:"isActive"`
	UnsubscribeToken string        `bson:"unsubscribeToken"`
	SubscribedAt     time.Time     `bson:"subscribedAt"`
	UnsubscribedAt   *time.Time    `bson:"unsubscribedAt"`
}

func (s subscriber) public() gin.H {
	return gin.H{"id": s.ID.Hex(), "email": s.Email, "name": s.Name, "source": s.Source, "isActive": s.IsActive, "subscribedAt": s.SubscribedAt, "unsubscribedAt": s.UnsubscribedAt}
}

var sourcePattern = regexp.MustCompile(`^[a-z0-9-]{1,30}$`)

func newToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// subscribe signs an email up, or signs it back up after an unsubscribe.
//
// The answer is the same whether or not the address was already on the list,
// so the form cannot be used to find out who subscribes.
func (a *Handler) subscribe(c *gin.Context) {
	var in struct {
		Email  string `json:"email"`
		Name   string `json:"name"`
		Source string `json:"source"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Enter your email address")
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || len(email) > 254 {
		httpx.Bad(c, "Enter a valid email address")
		return
	}
	source := strings.TrimSpace(in.Source)
	if !sourcePattern.MatchString(source) {
		source = "website"
	}
	name := strings.TrimSpace(in.Name)
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	token, err := newToken()
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	now := time.Now().UTC()
	ctx := c.Request.Context()
	_, err = a.subscribers().UpdateOne(ctx,
		bson.M{"email": email},
		bson.M{
			"$set":         bson.M{"isActive": true, "unsubscribedAt": nil},
			"$setOnInsert": bson.M{"_id": bson.NewObjectID(), "name": name, "source": source, "unsubscribeToken": token, "subscribedAt": now},
		},
		options.UpdateOne().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		// Two sign-ups for the same address raced; the other one won.
		err = nil
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	// Sign-ups from before unsubscribe links existed get their token now.
	if _, err = a.subscribers().UpdateOne(ctx, bson.M{"email": email, "unsubscribeToken": bson.M{"$exists": false}}, bson.M{"$set": bson.M{"unsubscribeToken": token}}); err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 201, gin.H{"subscribed": true, "message": "Thank you. You're on the Emmac list."})
}

// unsubscribe uses the token from the link in each email, so nobody can take
// someone else off the list by knowing their address.
func (a *Handler) unsubscribe(c *gin.Context) {
	var in struct {
		Token string `json:"token"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.Token) != 48 {
		httpx.Bad(c, "This unsubscribe link is not valid")
		return
	}
	now := time.Now().UTC()
	res, err := a.subscribers().UpdateOne(c.Request.Context(), bson.M{"unsubscribeToken": in.Token, "isActive": true}, bson.M{"$set": bson.M{"isActive": false, "unsubscribedAt": now}})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		count, err := a.subscribers().CountDocuments(c.Request.Context(), bson.M{"unsubscribeToken": in.Token})
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if count == 0 {
			httpx.NotFound(c, "Subscription")
			return
		}
	}
	httpx.Success(c, 200, gin.H{"unsubscribed": true})
}

func (a *Handler) listSubscribers(c *gin.Context) {
	filter := bson.M{}
	switch c.DefaultQuery("status", "all") {
	case "all":
	case "active":
		filter["isActive"] = true
	case "unsubscribed":
		filter["isActive"] = false
	default:
		httpx.Bad(c, "status must be active, unsubscribed or all")
		return
	}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		term := bson.M{"$regex": regexp.QuoteMeta(q), "$options": "i"}
		filter["$or"] = bson.A{bson.M{"email": term}, bson.M{"name": term}}
	}
	page, limit := httpx.PageLimit(c)
	ctx := c.Request.Context()
	total, err := a.subscribers().CountDocuments(ctx, filter)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cur, err := a.subscribers().Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "subscribedAt", Value: -1}}).SetSkip((page-1)*limit).SetLimit(limit))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows := []subscriber{}
	if err = cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, s := range rows {
		items = append(items, s.public())
	}
	httpx.PageResponse(c, items, total, page, limit)
}

func (a *Handler) subscriberStats(c *gin.Context) {
	ctx := c.Request.Context()
	total, err := a.subscribers().CountDocuments(ctx, bson.M{})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	active, err := a.subscribers().CountDocuments(ctx, bson.M{"isActive": true})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, gin.H{"active": active, "unsubscribed": total - active, "total": total})
}

// deleteSubscriber removes the record entirely, for a data-deletion request.
// An unsubscribe keeps the record so the address is not mailed again.
func (a *Handler) deleteSubscriber(c *gin.Context) {
	id, ok := httpx.IDParam(c)
	if !ok {
		return
	}
	res, err := a.subscribers().DeleteOne(c.Request.Context(), bson.M{"_id": id})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if res.DeletedCount == 0 {
		httpx.NotFound(c, "Subscriber")
		return
	}
	c.Status(204)
}
