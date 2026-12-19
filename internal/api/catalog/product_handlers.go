package catalog

import (
	"errors"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (a *Handler) listProducts(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		filter := bson.M{}
		if !admin {
			filter["status"] = "active"
		} else if s := c.Query("status"); s != "" {
			filter["status"] = s
		}
		if s := c.Query("category"); s != "" {
			if id, e := bson.ObjectIDFromHex(s); e == nil {
				filter["category"] = id
			} else {
				bad(c, "Invalid category")
				return
			}
		}
		if s := c.Query("brand"); s != "" {
			filter["brandSlug"] = slug(s)
		}
		if s := c.Query("brandSlug"); s != "" {
			filter["brandSlug"] = s
		}
		if s := c.Query("q"); s != "" {
			safe := regexp.QuoteMeta(s)
			filter["$or"] = bson.A{bson.M{"name": bson.M{"$regex": safe, "$options": "i"}}, bson.M{"brand": bson.M{"$regex": safe, "$options": "i"}}}
		}
		if s := c.Query("featured"); s == "true" {
			filter["isFeatured"] = true
		}
		if s := c.Query("inStock"); s == "true" {
			filter["inStock"] = true
		}
		if s := c.Query("onSale"); s == "true" {
			filter["isOnSale"] = true
		}
		if s := c.Query("minRating"); s != "" {
			rating, err := strconv.ParseFloat(s, 64)
			if err != nil || rating < 0 || rating > 5 {
				bad(c, "Invalid minRating")
				return
			}
			filter["ratingAverage"] = bson.M{"$gte": rating}
			filter["reviewCount"] = bson.M{"$gt": 0}
		}
		if s := c.Query("tag"); s != "" {
			filter["tags"] = s
		}
		if s := c.Query("categorySlug"); s != "" {
			var row bson.M
			categoryFilter := bson.M{"slug": s}
			if !admin {
				categoryFilter["isActive"] = true
			}
			err := a.collection("categories").FindOne(c.Request.Context(), categoryFilter).Decode(&row)
			if errors.Is(err, mongo.ErrNoDocuments) {
				filter["_id"] = bson.M{"$in": bson.A{}}
			} else if err != nil {
				internal(c, err)
				return
			} else {
				// Products can be assigned to a leaf category. A parent category
				// therefore includes its children and grandchildren in the shop.
				ids := bson.A{row["_id"]}
				frontier := bson.A{row["_id"]}
				for depth := 0; depth < 2 && len(frontier) > 0; depth++ {
					childFilter := bson.M{"parent": bson.M{"$in": frontier}}
					if !admin {
						childFilter["isActive"] = true
					}
					cur, findErr := a.collection("categories").Find(c.Request.Context(), childFilter)
					if findErr != nil {
						internal(c, findErr)
						return
					}
					next := bson.A{}
					for cur.Next(c.Request.Context()) {
						var child bson.M
						if err = cur.Decode(&child); err != nil {
							break
						}
						next = append(next, child["_id"])
					}
					if err == nil {
						err = cur.Err()
					}
					cur.Close(c.Request.Context())
					if err != nil {
						internal(c, err)
						return
					}
					ids = append(ids, next...)
					frontier = next
				}
				filter["category"] = bson.M{"$in": ids}
			}
		}
		if s := c.Query("ids"); s != "" {
			ids := bson.A{}
			for _, part := range strings.Split(s, ",") {
				id, err := bson.ObjectIDFromHex(strings.TrimSpace(part))
				if err != nil {
					bad(c, "Invalid product id")
					return
				}
				ids = append(ids, id)
			}
			filter["_id"] = bson.M{"$in": ids}
		}
		prices := bson.M{}
		if s := c.Query("minPrice"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				bad(c, "Invalid minPrice")
				return
			}
			prices["$gte"] = n
		}
		if s := c.Query("maxPrice"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				bad(c, "Invalid maxPrice")
				return
			}
			prices["$lte"] = n
		}
		if len(prices) > 0 {
			filter["minPrice"] = prices
		}
		page, limit := pageLimit(c)
		total, err := a.collection("products").CountDocuments(c.Request.Context(), filter)
		if err != nil {
			internal(c, err)
			return
		}
		sort := bson.D{{Key: "createdAt", Value: -1}}
		switch c.Query("sort") {
		case "price_asc":
			sort = bson.D{{Key: "minPrice", Value: 1}}
		case "price_desc":
			sort = bson.D{{Key: "minPrice", Value: -1}}
		case "rating":
			sort = bson.D{{Key: "ratingAverage", Value: -1}, {Key: "reviewCount", Value: -1}}
		case "featured":
			sort = bson.D{{Key: "isFeatured", Value: -1}, {Key: "createdAt", Value: -1}}
		case "bestselling":
			sort = bson.D{{Key: "stats.unitsSold", Value: -1}}
		}
		cur, err := a.collection("products").Find(c.Request.Context(), filter, options.Find().SetSkip((page-1)*limit).SetLimit(limit).SetSort(sort))
		if err != nil {
			internal(c, err)
			return
		}
		defer cur.Close(c.Request.Context())
		items := []gin.H{}
		for cur.Next(c.Request.Context()) {
			var p Product
			if err = cur.Decode(&p); err != nil {
				internal(c, err)
				return
			}
			if admin && c.Query("view") == "full" {
				items = append(items, a.publicProduct(p))
			} else {
				items = append(items, a.productCard(p))
			}
		}
		if err = cur.Err(); err != nil {
			internal(c, err)
			return
		}
		pageResponse(c, items, total, page, limit)
	}
}
func (a *Handler) getProductBySlug(c *gin.Context) {
	var p Product
	err := a.collection("products").FindOne(c.Request.Context(), bson.M{"slug": c.Param("slug"), "status": "active"}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Product")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, a.publicProduct(p))
}
func (a *Handler) getProductByID(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var p Product
	err := a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Product")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, a.publicProduct(p))
}

func (a *Handler) createProduct(c *gin.Context) {
	var in bson.M
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid product")
		return
	}
	if stringValue(in["name"]) == "" || stringValue(in["description"]) == "" || stringValue(in["brand"]) == "" || stringValue(in["categoryId"]) == "" {
		bad(c, "Name, description, brand and categoryId are required")
		return
	}
	if stringValue(in["slug"]) == "" {
		in["slug"] = slug(stringValue(in["name"]))
	}
	if err := a.prepareProduct(c, in); err != nil {
		bad(c, err.Error())
		return
	}
	in["_id"] = bson.NewObjectID()
	in["createdAt"] = time.Now().UTC()
	in["updatedAt"] = time.Now().UTC()
	if _, ok := in["status"]; !ok {
		in["status"] = "draft"
	}
	if in["status"] == "active" {
		in["publishedAt"] = time.Now().UTC()
	}
	deriveProduct(in)
	res, err := a.collection("products").InsertOne(c.Request.Context(), in)
	if mongo.IsDuplicateKeyError(err) {
		failure(c, 409, "CONFLICT", "Product already exists")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	var p Product
	if err = a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": res.InsertedID}).Decode(&p); err != nil {
		internal(c, err)
		return
	}
	success(c, 201, a.publicProduct(p))
}
func (a *Handler) updateProduct(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var patch bson.M
	if c.ShouldBindJSON(&patch) != nil {
		bad(c, "Invalid product")
		return
	}
	delete(patch, "_id")
	delete(patch, "createdAt")
	delete(patch, "ratingAverage")
	delete(patch, "reviewCount")
	delete(patch, "stats")
	var existing Product
	if err := a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&existing); errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Product")
		return
	} else if err != nil {
		internal(c, err)
		return
	}
	if raw, ok := patch["variants"].([]any); ok {
		bySKU := map[string]bson.ObjectID{}
		for _, v := range existing.Variants {
			bySKU[v.SKU] = v.ID
		}
		for _, item := range raw {
			if v, ok := item.(map[string]any); ok {
				if previous, ok := bySKU[strings.ToUpper(stringValue(v["sku"]))]; ok {
					v["_id"] = previous
				}
			}
		}
	}
	if err := a.prepareProduct(c, patch); err != nil {
		bad(c, err.Error())
		return
	}
	if name, ok := patch["name"].(string); ok {
		if _, has := patch["slug"]; !has {
			patch["slug"] = slug(name)
		}
	}
	if _, ok := patch["variants"]; ok {
		deriveProduct(patch)
	}
	if patch["status"] == "active" && existing.PublishedAt == nil {
		patch["publishedAt"] = time.Now().UTC()
	}
	patch["updatedAt"] = time.Now().UTC()
	res, err := a.collection("products").UpdateByID(c.Request.Context(), id, bson.M{"$set": patch})
	if err != nil {
		internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		notFound(c, "Product")
		return
	}
	a.getProductByID(c)
}
func (a *Handler) deleteProduct(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	res, err := a.collection("products").DeleteOne(c.Request.Context(), bson.M{"_id": id})
	if err != nil {
		internal(c, err)
		return
	}
	if res.DeletedCount == 0 {
		notFound(c, "Product")
		return
	}
	c.Status(204)
}
func (a *Handler) adjustStock(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		VariantID string `json:"variantId"`
		Delta     int    `json:"delta"`
	}
	if c.ShouldBindJSON(&in) != nil || in.VariantID == "" || in.Delta == 0 {
		bad(c, "variantId and nonzero delta are required")
		return
	}
	vid, err := bson.ObjectIDFromHex(in.VariantID)
	if err != nil {
		bad(c, "Invalid variantId")
		return
	}
	filter := bson.M{"_id": id, "variants": bson.M{"$elemMatch": bson.M{"_id": vid, "stock": bson.M{"$gte": -in.Delta}}}}
	if in.Delta > 0 {
		filter = bson.M{"_id": id, "variants._id": vid}
	}
	res, err := a.collection("products").UpdateOne(c.Request.Context(), filter, bson.M{"$inc": bson.M{"variants.$.stock": in.Delta}, "$set": bson.M{"updatedAt": time.Now().UTC()}})
	if err != nil {
		internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		failure(c, 409, "CONFLICT", "Variant not found or insufficient stock")
		return
	}
	if err := a.refreshAvailability(c.Request.Context(), id); err != nil {
		internal(c, err)
		return
	}
	a.getProductByID(c)
}
