package catalog

import (
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// adminListFilters adds the products page's own filters to filter:
//
//	group   a department (top-level category) id: products anywhere under it
//	stock   low (a variant at or under its alert level) or out (nothing left)
//	noCost  true: a variant has no buying price recorded yet
func (a *Handler) adminListFilters(c *gin.Context, filter bson.M) bool {
	ctx := c.Request.Context()
	if group := c.Query("group"); group != "" {
		roots, _, err := a.categoryRoots(ctx)
		if err != nil {
			internal(c, err)
			return false
		}
		ids := bson.A{}
		for category, root := range roots {
			if root == group {
				if id, err := bson.ObjectIDFromHex(category); err == nil {
					ids = append(ids, id)
				}
			}
		}
		addProductFilter(filter, "category", bson.M{"$in": ids})
	}
	stock, noCost := c.Query("stock"), c.Query("noCost") == "true"
	if stock == "out" {
		addProductFilter(filter, "inStock", false)
		stock = ""
	}
	if stock != "" && stock != "low" {
		bad(c, "stock must be low or out")
		return false
	}
	if stock == "" && !noCost {
		return true
	}
	addProductFilter(filter, "status", bson.M{"$ne": "archived"})
	if stock == "low" {
		// Match the threshold on the same active variant as the available stock.
		low := bson.M{"$filter": bson.M{
			"input": bson.M{"$ifNull": bson.A{"$variants", bson.A{}}},
			"as":    "v",
			"cond": bson.M{"$and": bson.A{
				bson.M{"$eq": bson.A{"$$v.isActive", true}},
				bson.M{"$gt": bson.A{"$$v.stock", 0}},
				bson.M{"$lte": bson.A{"$$v.stock", bson.M{"$ifNull": bson.A{"$$v.lowStockThreshold", 0}}}},
			}},
		}}
		filter["$expr"] = bson.M{"$gt": bson.A{bson.M{"$size": low}, 0}}
	}
	if noCost {
		filter["variants"] = bson.M{"$elemMatch": bson.M{"isActive": true, "$or": bson.A{
			bson.M{"costPrice": bson.M{"$lte": 0}},
			bson.M{"costPrice": nil},
		}}}
	}
	return true
}
