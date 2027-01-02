package notifications

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/notify"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// maxAlerts is how many items one customer can wait for at once.
const maxAlerts = 50

// reach says where the signed-in customer's stock alerts will go, leaving out
// a channel that is off or not set up. The page promises only these.
func (a *Handler) reach(c *gin.Context) gin.H {
	u := auth.CurrentUser(c)
	email, phone := notify.Contacts(u)
	view := a.preferencesView(u.NotificationOptOuts, email, phone)
	out := gin.H{"email": "", "sms": "", "smsAvailable": view["sms"].(gin.H)["available"]}
	for _, channel := range []string{"email", "sms"} {
		if v := view[channel].(gin.H); v["available"] == true && v["stock"] == true {
			out[channel] = v["to"]
		}
	}
	return out
}

func (a *Handler) products(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]notify.Product, error) {
	out := map[bson.ObjectID]notify.Product{}
	if len(ids) == 0 {
		return out, nil
	}
	cur, err := a.collection("products").Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, options.Find().SetProjection(notify.ProductFields()))
	if err != nil {
		return nil, err
	}
	var rows []notify.Product
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, p := range rows {
		out[p.ID] = p
	}
	return out, nil
}

// listAlerts is what the customer is waiting for, or only for one product.
func (a *Handler) listAlerts(c *gin.Context) {
	ctx := c.Request.Context()
	filter := bson.M{"user": auth.CurrentUser(c).ID, "status": "waiting"}
	if raw := c.Query("productId"); raw != "" {
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			httpx.Bad(c, "Invalid productId")
			return
		}
		filter["product"] = id
	}
	cur, err := a.collection("stock_alerts").Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	var alerts []notify.StockAlert
	if err := cur.All(ctx, &alerts); err != nil {
		httpx.Internal(c, err)
		return
	}
	ids := []bson.ObjectID{}
	for _, alert := range alerts {
		ids = append(ids, alert.Product)
	}
	products, err := a.products(ctx, ids)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	items := []gin.H{}
	for _, alert := range alerts {
		p := products[alert.Product]
		option, found := a.engine.Option(p, alert.Variant)
		row := gin.H{"productId": alert.Product.Hex(), "variantId": alert.Variant.Hex(), "name": p.Name, "brand": p.Brand, "label": option.Label, "imageUrl": option.ImageURL, "href": option.Href, "createdAt": alert.CreatedAt}
		if !found || !option.Active {
			// No longer sold: still listed, so it can be removed.
			row["href"] = ""
			if p.Name == "" {
				row["name"] = "An item we no longer sell"
			}
		}
		items = append(items, row)
	}
	httpx.Success(c, 200, gin.H{"items": items, "reach": a.reach(c)})
}

// createAlert asks to be told when an option can be bought again. Asking
// twice changes nothing.
func (a *Handler) createAlert(c *gin.Context) {
	ctx := c.Request.Context()
	var in struct {
		ProductID string `json:"productId"`
		VariantID string `json:"variantId"`
	}
	_ = c.ShouldBindJSON(&in)
	product, productErr := bson.ObjectIDFromHex(in.ProductID)
	variant, variantErr := bson.ObjectIDFromHex(in.VariantID)
	if productErr != nil || variantErr != nil {
		httpx.Bad(c, "productId and variantId are required")
		return
	}
	products, err := a.products(ctx, []bson.ObjectID{product})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	option, found := a.engine.Option(products[product], variant)
	if !found || !option.Active {
		httpx.NotFound(c, "Product option")
		return
	}
	if option.Available {
		httpx.Failure(c, 409, "IN_STOCK", "Good news: this is back in stock. You can add it to your bag now.")
		return
	}
	user := auth.CurrentUser(c).ID
	alert := bson.M{"user": user, "variant": variant, "status": "waiting"}
	waiting, err := a.collection("stock_alerts").CountDocuments(ctx, bson.M{"user": user, "status": "waiting", "variant": bson.M{"$ne": variant}})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if waiting >= maxAlerts {
		httpx.Failure(c, 409, "TOO_MANY_ALERTS", "You are waiting for 50 items already. Remove one in your notifications first.")
		return
	}
	_, err = a.collection("stock_alerts").UpdateOne(ctx, alert, bson.M{"$setOnInsert": bson.M{"_id": bson.NewObjectID(), "product": product, "createdAt": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	if err != nil && !mongo.IsDuplicateKeyError(err) {
		httpx.Internal(c, err)
		return
	}
	// Stock may have arrived between the check above and the alert.
	if err := a.engine.CheckProduct(ctx, product); err != nil {
		slog.Warn("checking a new stock alert", "product", product.Hex(), "error", err)
	}
	httpx.Success(c, 201, gin.H{"productId": product.Hex(), "variantId": variant.Hex(), "reach": a.reach(c)})
}

func (a *Handler) deleteAlert(c *gin.Context) {
	variant, err := bson.ObjectIDFromHex(c.Param("variantId"))
	if err != nil {
		httpx.Bad(c, "Invalid variantId")
		return
	}
	if _, err := a.collection("stock_alerts").UpdateOne(c.Request.Context(), bson.M{"user": auth.CurrentUser(c).ID, "variant": variant, "status": "waiting"}, bson.M{"$set": bson.M{"status": "cancelled"}}); err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, gin.H{"removed": true})
}

// demand is what customers are waiting for, most wanted first: how many wait
// for each option, and since when.
func (a *Handler) demand(c *gin.Context) {
	ctx := c.Request.Context()
	cur, err := a.collection("stock_alerts").Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"status": "waiting"}}},
		{{Key: "$group", Value: bson.M{"_id": "$variant", "product": bson.M{"$first": "$product"}, "waiting": bson.M{"$sum": 1}, "since": bson.M{"$min": "$createdAt"}}}},
		{{Key: "$sort", Value: bson.D{{Key: "waiting", Value: -1}, {Key: "since", Value: 1}}}},
		{{Key: "$limit", Value: 200}},
	})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	var rows []struct {
		Variant bson.ObjectID `bson:"_id"`
		Product bson.ObjectID `bson:"product"`
		Waiting int           `bson:"waiting"`
		Since   time.Time     `bson:"since"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	ids := []bson.ObjectID{}
	for _, row := range rows {
		ids = append(ids, row.Product)
	}
	products, err := a.products(ctx, ids)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	items := []gin.H{}
	customers := 0
	for _, row := range rows {
		p := products[row.Product]
		option, found := a.engine.Option(p, row.Variant)
		if !found {
			continue
		}
		customers += row.Waiting
		items = append(items, gin.H{"productId": row.Product.Hex(), "variantId": row.Variant.Hex(), "name": p.Name, "brand": p.Brand, "label": option.Label, "imageUrl": option.ImageURL, "waiting": row.Waiting, "since": row.Since, "onSale": option.Active})
	}
	httpx.Success(c, 200, gin.H{"items": items, "waiting": customers})
}

func (a *Handler) listDeliveries(c *gin.Context) {
	ctx := c.Request.Context()
	page, limit := httpx.PageLimit(c)
	filter := bson.M{}
	if channel := c.Query("channel"); channel == notify.ChannelEmail || channel == notify.ChannelSMS {
		filter["channel"] = channel
	}
	switch status := c.Query("status"); status {
	case "sent", "failed", "skipped":
		filter["status"] = status
	case "queued":
		filter["status"] = bson.M{"$in": bson.A{"queued", "sending"}}
	}
	total, err := a.collection("notification_deliveries").CountDocuments(ctx, filter)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cur, err := a.collection("notification_deliveries").Find(ctx, filter, options.Find().SetProjection(bson.M{"html": 0}).SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}).SetSkip((page-1)*limit).SetLimit(limit))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows := []notify.Delivery{}
	if err := cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, gin.H{
		"items":    rows,
		"meta":     gin.H{"page": page, "limit": limit, "total": total, "pages": (total + limit - 1) / limit, "hasNextPage": page*limit < total, "hasPreviousPage": page > 1},
		"channels": gin.H{"email": a.engine.Ready(notify.ChannelEmail), "sms": a.engine.Ready(notify.ChannelSMS)},
	})
}

func (a *Handler) resend(c *gin.Context) {
	id, ok := httpx.IDParam(c)
	if !ok {
		return
	}
	var d notify.Delivery
	err := a.collection("notification_deliveries").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.NotFound(c, "Message")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if !a.engine.Ready(d.Channel) {
		httpx.Failure(c, 409, "CONFLICT", "Set up this channel before sending the message again")
		return
	}
	d, err = a.engine.Resend(c.Request.Context(), id)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.Failure(c, 409, "CONFLICT", "This message was already sent or is being sent")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, d)
}
