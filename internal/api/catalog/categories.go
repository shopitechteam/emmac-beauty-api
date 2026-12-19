package catalog

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (a *Handler) listCategories(c *gin.Context) {
	filter := bson.M{"isActive": true}
	if raw := c.Query("level"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 3 {
			bad(c, "Invalid category level")
			return
		}
		filter["level"] = n
	}
	if raw := c.Query("parentId"); raw != "" {
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			bad(c, "Invalid parentId")
			return
		}
		filter["parent"] = id
	}
	cur, err := a.collection("categories").Find(c.Request.Context(), filter, options.Find().SetSort(bson.D{{Key: "level", Value: 1}, {Key: "position", Value: 1}, {Key: "name", Value: 1}}))
	if err != nil {
		internal(c, err)
		return
	}
	defer cur.Close(c.Request.Context())
	items := []gin.H{}
	for cur.Next(c.Request.Context()) {
		var row bson.M
		if err = cur.Decode(&row); err != nil {
			internal(c, err)
			return
		}
		items = append(items, a.simplePublic("categories", row))
	}
	if err = cur.Err(); err != nil {
		internal(c, err)
		return
	}
	success(c, 200, items)
}
func (a *Handler) categoryDetail(c *gin.Context) {
	var row bson.M
	err := a.collection("categories").FindOne(c.Request.Context(), bson.M{"slug": c.Param("slug"), "isActive": true}).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Category")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	id := row["_id"].(bson.ObjectID)
	cur, err := a.collection("categories").Find(c.Request.Context(), bson.M{"parent": id, "isActive": true}, options.Find().SetSort(bson.D{{Key: "position", Value: 1}}))
	if err != nil {
		internal(c, err)
		return
	}
	defer cur.Close(c.Request.Context())
	children := []gin.H{}
	for cur.Next(c.Request.Context()) {
		var child bson.M
		if err = cur.Decode(&child); err != nil {
			internal(c, err)
			return
		}
		children = append(children, a.simplePublic("categories", child))
	}
	ancestors := []gin.H{}
	cursor := row
	for i := 0; i < 3; i++ {
		parent, ok := cursor["parent"].(bson.ObjectID)
		if !ok || parent == bson.NilObjectID {
			break
		}
		var next bson.M
		err = a.collection("categories").FindOne(c.Request.Context(), bson.M{"_id": parent}).Decode(&next)
		if err != nil {
			break
		}
		ancestors = append([]gin.H{a.simplePublic("categories", next)}, ancestors...)
		cursor = next
	}
	out := a.simplePublic("categories", row)
	out["children"] = children
	out["ancestors"] = ancestors
	success(c, 200, out)
}
