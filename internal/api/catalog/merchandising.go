package catalog

import (
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"net/http"
	"regexp"
	"strings"
	"time"
)

func (a *Handler) prepareSimple(c *gin.Context, name string, row bson.M) error {
	if name == "categories" {
		if value, ok := row["parentId"]; ok {
			row["parent"] = value
			delete(row, "parentId")
		}
		if err := objectIDField(row, "parent"); err != nil {
			return err
		}
		if id, ok := row["parent"].(bson.ObjectID); ok {
			var parent bson.M
			err := a.collection("categories").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&parent)
			if err != nil {
				return errors.New("Parent category does not exist")
			}
			level := int(number(parent["level"])) + 1
			if level > 3 {
				return errors.New("Categories can only be nested three levels deep")
			}
			row["level"] = level
		} else if _, ok := row["parent"]; ok {
			row["level"] = 1
		}
	}
	for _, key := range []string{"imageKey", "logoKey"} {
		if s := stringValue(row[key]); s != "" {
			if err := a.checkKey(c, s, false); err != nil {
				return err
			}
		}
	}
	return nil
}
func slug(s string) string {
	s = strings.ToLower(s)
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func (a *Handler) simplePublic(name string, d bson.M) gin.H {
	out := gin.H{}
	for k, v := range d {
		if k == "_id" {
			if id, ok := v.(bson.ObjectID); ok {
				out["id"] = id.Hex()
			}
			continue
		}
		if k == "__v" || strings.HasSuffix(k, "Key") || k == "imageKeys" {
			continue
		}
		if id, ok := v.(bson.ObjectID); ok {
			out[k] = id.Hex()
		} else {
			out[k] = v
		}
	}
	for key, field := range map[string]string{"imageKey": "imageUrl", "logoKey": "logoUrl"} {
		if s, ok := d[key].(string); ok {
			out[field] = a.mediaURL(s)
		}
	}
	if name == "categories" {
		if id, ok := d["parent"].(bson.ObjectID); ok {
			out["parentId"] = id.Hex()
		} else {
			out["parentId"] = nil
		}
		delete(out, "parent")
		if out["seoKeywords"] == nil {
			out["seoKeywords"] = []string{}
		}
		if out["imageUrl"] == nil {
			out["imageUrl"] = ""
		}
	}
	return out
}
func (a *Handler) listSimple(name string, admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		filter := bson.M{}
		if !admin {
			filter["isActive"] = true
		}
		cur, err := a.collection(name).Find(c.Request.Context(), filter, options.Find().SetSort(bson.D{{Key: "position", Value: 1}, {Key: "name", Value: 1}}))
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
			items = append(items, a.simplePublic(name, row))
		}
		if err = cur.Err(); err != nil {
			internal(c, err)
			return
		}
		if name == "brands" && admin {
			counts, err := a.liveProductsByBrand(c.Request.Context())
			if err != nil {
				internal(c, err)
				return
			}
			for _, item := range items {
				item["productCount"] = counts[stringValue(item["slug"])]
			}
		}
		success(c, http.StatusOK, items)
	}
}

// liveProductsByBrand counts the active products carrying each brand slug, so
// the admin can see which brands are safe to retire.
func (a *Handler) liveProductsByBrand(ctx context.Context) (map[string]int, error) {
	cur, err := a.collection("products").Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"status": "active"}}},
		{{Key: "$group", Value: bson.M{"_id": "$brandSlug", "n": bson.M{"$sum": 1}}}},
	})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	counts := map[string]int{}
	for cur.Next(ctx) {
		var row struct {
			ID string `bson:"_id"`
			N  int    `bson:"n"`
		}
		if err = cur.Decode(&row); err != nil {
			return nil, err
		}
		counts[row.ID] = row.N
	}
	return counts, cur.Err()
}
func (a *Handler) getSimpleBySlug(name string, admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		filter := bson.M{"slug": c.Param("slug")}
		if !admin {
			filter["isActive"] = true
		}
		var row bson.M
		err := a.collection(name).FindOne(c.Request.Context(), filter).Decode(&row)
		if errors.Is(err, mongo.ErrNoDocuments) {
			notFound(c, "Resource")
			return
		}
		if err != nil {
			internal(c, err)
			return
		}
		success(c, 200, a.simplePublic(name, row))
	}
}
func (a *Handler) getSimpleByID(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := idParam(c)
		if !ok {
			return
		}
		var row bson.M
		err := a.collection(name).FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&row)
		if errors.Is(err, mongo.ErrNoDocuments) {
			notFound(c, "Resource")
			return
		}
		if err != nil {
			internal(c, err)
			return
		}
		success(c, 200, a.simplePublic(name, row))
	}
}
func (a *Handler) createSimple(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var row bson.M
		if c.ShouldBindJSON(&row) != nil || stringValue(row["name"]) == "" {
			bad(c, "Invalid body")
			return
		}
		if stringValue(row["slug"]) == "" && stringValue(row["name"]) != "" {
			row["slug"] = slug(stringValue(row["name"]))
		}
		if err := a.prepareSimple(c, name, row); err != nil {
			bad(c, err.Error())
			return
		}
		if name == "categories" && row["level"] == nil {
			row["level"] = 1
		}
		id := bson.NewObjectID()
		row["_id"] = id
		row["createdAt"] = time.Now().UTC()
		row["updatedAt"] = time.Now().UTC()
		if _, ok := row["isActive"]; !ok {
			row["isActive"] = true
		}
		if _, err := a.collection(name).InsertOne(c.Request.Context(), row); mongo.IsDuplicateKeyError(err) {
			failure(c, 409, "CONFLICT", "Resource already exists")
			return
		} else if err != nil {
			internal(c, err)
			return
		}
		success(c, 201, a.simplePublic(name, row))
	}
}
func (a *Handler) updateSimple(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := idParam(c)
		if !ok {
			return
		}
		var patch bson.M
		if c.ShouldBindJSON(&patch) != nil {
			bad(c, "Invalid body")
			return
		}
		delete(patch, "_id")
		delete(patch, "createdAt")
		if err := a.prepareSimple(c, name, patch); err != nil {
			bad(c, err.Error())
			return
		}
		if n := stringValue(patch["name"]); n != "" && patch["slug"] == nil {
			patch["slug"] = slug(n)
		}
		patch["updatedAt"] = time.Now().UTC()
		res, err := a.collection(name).UpdateByID(c.Request.Context(), id, bson.M{"$set": patch})
		if err != nil {
			internal(c, err)
			return
		}
		if res.MatchedCount == 0 {
			notFound(c, "Resource")
			return
		}
		a.getSimpleByID(name)(c)
	}
}
func (a *Handler) deleteSimple(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := idParam(c)
		if !ok {
			return
		}
		res, err := a.collection(name).DeleteOne(c.Request.Context(), bson.M{"_id": id})
		if err != nil {
			internal(c, err)
			return
		}
		if res.DeletedCount == 0 {
			notFound(c, "Resource")
			return
		}
		c.Status(204)
	}
}
func (a *Handler) reorderSimple(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in struct {
			IDs []string `json:"ids"`
		}
		if c.ShouldBindJSON(&in) != nil || len(in.IDs) == 0 {
			bad(c, "ids are required")
			return
		}
		for i, s := range in.IDs {
			id, err := bson.ObjectIDFromHex(s)
			if err != nil {
				bad(c, "Invalid id")
				return
			}
			if _, err = a.collection(name).UpdateByID(c.Request.Context(), id, bson.M{"$set": bson.M{"position": i}}); err != nil {
				internal(c, err)
				return
			}
		}
		c.Status(204)
	}
}
