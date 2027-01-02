package orders

import (
	"errors"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"regexp"
	"strings"
)

func (a *Handler) listOrders(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		filter := bson.M{}
		if !admin {
			filter["user"] = currentUser(c).ID
		}
		if s := c.Query("status"); s != "" {
			// "pending,processing" asks for either.
			filter["status"] = bson.M{"$in": strings.Split(s, ",")}
		}
		if s := c.Query("paymentStatus"); s != "" {
			filter["payment.status"] = s
		}
		if admin {
			if s := c.Query("paymentMethod"); s != "" {
				filter["payment.method"] = s
			}
			if c.Query("refundDue") == "true" {
				filter["refundDue"] = bson.M{"$gt": 0}
			}
			switch c.Query("fulfilment") {
			case "pickup":
				filter["delivery.isPickup"] = true
			case "delivery":
				filter["delivery.isPickup"] = bson.M{"$ne": true}
			}
			switch c.Query("channel") {
			case channelShop:
				filter["channel"] = channelShop
			case "online":
				filter["channel"] = bson.M{"$ne": channelShop}
			}
			if q := strings.TrimSpace(c.Query("q")); q != "" {
				term := bson.M{"$regex": regexp.QuoteMeta(q), "$options": "i"}
				filter["$or"] = bson.A{
					bson.M{"reference": term},
					bson.M{"delivery.address.firstName": term},
					bson.M{"delivery.address.lastName": term},
					bson.M{"delivery.address.phone": term},
					bson.M{"email": term},
					bson.M{"payment.receipt": term},
				}
			}
		}
		page, limit := pageLimit(c)
		total, err := a.collection("orders").CountDocuments(c.Request.Context(), filter)
		if err != nil {
			internal(c, err)
			return
		}
		cur, err := a.collection("orders").Find(c.Request.Context(), filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetSkip((page-1)*limit).SetLimit(limit))
		if err != nil {
			internal(c, err)
			return
		}
		defer cur.Close(c.Request.Context())
		items := []gin.H{}
		for cur.Next(c.Request.Context()) {
			var o Order
			if err = cur.Decode(&o); err != nil {
				internal(c, err)
				return
			}
			if admin {
				items = append(items, o.adminCard())
			} else {
				items = append(items, o.card())
			}
		}
		if err = cur.Err(); err != nil {
			internal(c, err)
			return
		}
		pageResponse(c, items, total, page, limit)
	}
}
func (a *Handler) getOwnOrder(c *gin.Context) {
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"reference": c.Param("reference"), "user": currentUser(c).ID}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Order")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, o.public())
}
func (a *Handler) getAdminOrder(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var o Order
	err := a.collection("orders").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Order")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, a.staffView(c, o))
}
