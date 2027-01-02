package catalog

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (a *Handler) listProducts(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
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
		if s := strings.TrimSpace(c.Query("q")); s != "" {
			safe := regexp.QuoteMeta(s)
			term := bson.M{"$regex": safe, "$options": "i"}
			matches := bson.A{
				bson.M{"name": term},
				bson.M{"brand": term},
				bson.M{"description": term},
				bson.M{"shortDescription": term},
				bson.M{"tags": term},
			}
			categoryIDs, err := a.categoryIDsWithDescendants(ctx, bson.M{"$or": bson.A{bson.M{"name": term}, bson.M{"slug": term}}}, admin)
			if err != nil {
				internal(c, err)
				return
			}
			if len(categoryIDs) > 0 {
				matches = append(matches, bson.M{"category": bson.M{"$in": categoryIDs}})
			}
			filter["$or"] = matches
		}
		if s := c.Query("featured"); s == "true" {
			filter["isFeatured"] = true
		}
		switch c.Query("inStock") {
		case "true":
			filter["inStock"] = true
		case "false":
			// Nothing sellable left: the admin's out-of-stock count and filter.
			filter["inStock"] = false
		}
		if admin {
			if ok := a.adminListFilters(c, filter); !ok {
				return
			}
		}
		if s := c.Query("onSale"); s == "true" {
			filter["isOnSale"] = true
		}
		if s := c.Query("minRating"); s != "" {
			rating, err := strconv.ParseFloat(s, 64)
			if err != nil || math.IsNaN(rating) || rating < 0 || rating > 5 {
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
			ids, err := a.categoryIDsWithDescendants(ctx, bson.M{"slug": s}, admin)
			if err != nil {
				internal(c, err)
				return
			}
			addProductFilter(filter, "category", bson.M{"$in": ids})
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
		if page > math.MaxInt64/limit {
			bad(c, "Invalid page")
			return
		}
		offset := (page - 1) * limit
		sort := bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}
		switch c.Query("sort") {
		case "price_asc":
			sort = bson.D{{Key: "minPrice", Value: 1}, {Key: "_id", Value: 1}}
		case "price_desc":
			sort = bson.D{{Key: "minPrice", Value: -1}, {Key: "_id", Value: -1}}
		case "rating":
			sort = bson.D{{Key: "ratingAverage", Value: -1}, {Key: "reviewCount", Value: -1}, {Key: "_id", Value: -1}}
		case "featured":
			sort = bson.D{{Key: "isFeatured", Value: -1}, {Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}
		case "bestselling":
			sort = bson.D{{Key: "stats.unitsSold", Value: -1}, {Key: "_id", Value: -1}}
		}
		full := admin && c.Query("view") == "full"
		// What the product page gets, a page at a time: for the storefront's
		// shopping feed, which would otherwise read every product one by one.
		detail := !admin && c.Query("view") == "detail"
		find := options.Find().SetSkip(offset).SetLimit(limit).SetSort(sort)
		if !full && !detail {
			find.SetProjection(productCardFields)
		}
		products := a.collection("products")
		cur, err := products.Find(ctx, filter, find)
		if err != nil {
			internal(c, err)
			return
		}
		defer cur.Close(ctx)
		items := []gin.H{}
		var listed []Product
		for cur.Next(ctx) {
			var p Product
			if err = cur.Decode(&p); err != nil {
				internal(c, err)
				return
			}
			if full {
				items = append(items, a.adminProduct(p))
				listed = append(listed, p)
			} else if detail {
				items = append(items, a.publicProduct(p))
			} else {
				items = append(items, a.productCard(p))
			}
		}
		if err = cur.Err(); err != nil {
			internal(c, err)
			return
		}
		// A short page gives the exact total unless the offset skipped every match.
		total := offset + int64(len(items))
		if int64(len(items)) == limit || (page > 1 && len(items) == 0) {
			count := options.Count()
			if len(filter) == 0 {
				count.SetHint("_id_")
			}
			total, err = products.CountDocuments(ctx, filter, count)
			if err != nil {
				internal(c, err)
				return
			}
		}
		if full {
			if err = a.nameCategories(ctx, items, listed); err != nil {
				internal(c, err)
				return
			}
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
	out := a.adminProduct(p)
	if err := a.nameCategories(c.Request.Context(), []gin.H{out}, []Product{p}); err != nil {
		internal(c, err)
		return
	}
	success(c, 200, out)
}

func (a *Handler) createProduct(c *gin.Context) {
	var in bson.M
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid product")
		return
	}
	// The description can come later: quick add saves a product the shop
	// can sell before anyone writes about it.
	if stringValue(in["name"]) == "" || stringValue(in["brand"]) == "" || stringValue(in["categoryId"]) == "" {
		bad(c, "Name, brand and categoryId are required")
		return
	}
	if _, ok := in["description"]; !ok {
		in["description"] = ""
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
	newVariantsStartEmpty(in)
	deriveProduct(in)
	productID := in["_id"].(bson.ObjectID)
	by := auth.CurrentUser(c).ID
	err := a.inventory.Transaction(c.Request.Context(), func(ctx context.Context) error {
		if _, err := a.collection("products").InsertOne(ctx, in); err != nil {
			return err
		}
		moves := []*repository.Movement{}
		raw, _ := in["variants"].([]any)
		for _, item := range raw {
			if v, ok := item.(map[string]any); ok {
				if m := openingMovement(productID, v, by); m != nil {
					moves = append(moves, m)
				}
			}
		}
		return a.record(ctx, moves)
	})
	if mongo.IsDuplicateKeyError(err) {
		failure(c, 409, "CONFLICT", "Product already exists")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	var p Product
	if err = a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": productID}).Decode(&p); err != nil {
		internal(c, err)
		return
	}
	out := a.adminProduct(p)
	if err := a.nameCategories(c.Request.Context(), []gin.H{out}, []Product{p}); err != nil {
		internal(c, err)
		return
	}
	success(c, 201, out)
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
	delete(patch, "restockedOrderLines")
	var existing Product
	if err := a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&existing); errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Product")
		return
	} else if err != nil {
		internal(c, err)
		return
	}
	if raw, ok := patch["variants"].([]any); ok {
		// A variant keeps its id when the client names it, or else when its
		// SKU is unchanged, so renaming a SKU does not make it a new variant.
		bySKU, byID := map[string]bson.ObjectID{}, map[string]bson.ObjectID{}
		for _, v := range existing.Variants {
			bySKU[v.SKU] = v.ID
			byID[v.ID.Hex()] = v.ID
		}
		for _, item := range raw {
			if v, ok := item.(map[string]any); ok {
				if previous, ok := byID[stringValue(v["id"])]; ok {
					v["_id"] = previous
				} else if previous, ok := bySKU[strings.ToUpper(stringValue(v["sku"]))]; ok {
					v["_id"] = previous
				}
				delete(v, "id")
			}
		}
	}
	if err := a.prepareProduct(c, patch); err != nil {
		bad(c, err.Error())
		return
	}
	if raw, ok := patch["variants"].([]any); ok {
		var stored struct {
			Variants []bson.M `bson:"variants"`
		}
		if err := a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&stored); err != nil {
			internal(c, err)
			return
		}
		keepUnsentFields(stored.Variants, raw)
	}
	if name, ok := patch["name"].(string); ok {
		if _, has := patch["slug"]; !has {
			patch["slug"] = slug(name)
		}
	}
	if patch["status"] == "active" && existing.PublishedAt == nil {
		patch["publishedAt"] = time.Now().UTC()
	}
	patch["updatedAt"] = time.Now().UTC()
	raw, hasVariants := patch["variants"].([]any)
	by := auth.CurrentUser(c).ID
	err := a.inventory.Transaction(c.Request.Context(), func(ctx context.Context) error {
		var moves []*repository.Movement
		if hasVariants {
			var current Product
			if err := a.collection("products").FindOne(ctx, bson.M{"_id": id}).Decode(&current); err != nil {
				return err
			}
			var err error
			if moves, err = mergeStock(current, raw, by); err != nil {
				return err
			}
			deriveProduct(patch)
		}
		res, err := a.collection("products").UpdateByID(ctx, id, bson.M{"$set": patch})
		if err != nil {
			return err
		}
		if res.MatchedCount == 0 {
			return mongo.ErrNoDocuments
		}
		return a.record(ctx, moves)
	})
	var inUse variantInUse
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
		notFound(c, "Product")
	case errors.As(err, &inUse):
		failure(c, 409, "CONFLICT", inUse.Error())
	case mongo.IsDuplicateKeyError(err):
		failure(c, 409, "CONFLICT", "Another product already uses this slug or SKU")
	case err != nil:
		internal(c, err)
	default:
		a.getProductByID(c)
	}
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

// categoryIDsForSearch includes descendants so a parent category name finds
// products assigned to its child and grandchild categories.
// Include the matched categories and up to two levels of descendants.
func (a *Handler) categoryIDsWithDescendants(ctx context.Context, filter bson.M, admin bool) (bson.A, error) {
	ids := bson.A{}
	seen := map[bson.ObjectID]bool{}
	for range 3 {
		if !admin {
			filter["isActive"] = true
		}
		cur, err := a.collection("categories").Find(ctx, filter, options.Find().SetProjection(bson.M{"_id": 1}))
		if err != nil {
			return nil, err
		}
		var rows []struct {
			ID bson.ObjectID `bson:"_id"`
		}
		if err := cur.All(ctx, &rows); err != nil {
			return nil, err
		}
		frontier := bson.A{}
		for _, row := range rows {
			if !seen[row.ID] {
				seen[row.ID] = true
				frontier = append(frontier, row.ID)
			}
		}
		if len(frontier) == 0 {
			break
		}
		ids = append(ids, frontier...)
		filter = bson.M{"parent": bson.M{"$in": frontier}}
	}
	return ids, nil
}

func addProductFilter(filter bson.M, field string, condition any) {
	if _, exists := filter[field]; !exists {
		filter[field] = condition
		return
	}
	conditions, _ := filter["$and"].(bson.A)
	filter["$and"] = append(conditions, bson.M{field: condition})
}
