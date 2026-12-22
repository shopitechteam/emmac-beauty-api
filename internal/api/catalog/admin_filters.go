package catalog

import (
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// adminListFilters adds the products page's own filters to filter:
//
//	group   a department (top-level category) id: products anywhere under it
//	stock   low (a variant at or under its alert level) or out (nothing left)
//	noCost  true: a variant has no buying price recorded yet
//
// The shop has hundreds of products, so stock and noCost are worked out by
// reading the variants once rather than with a query per rule.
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
		filter["category"] = bson.M{"$in": ids}
	}
	stock, noCost := c.Query("stock"), c.Query("noCost") == "true"
	if stock == "out" {
		filter["inStock"] = false
		stock = ""
	}
	if stock != "" && stock != "low" {
		bad(c, "stock must be low or out")
		return false
	}
	if stock == "" && !noCost {
		return true
	}
	cur, err := a.collection("products").Find(ctx, bson.M{"status": bson.M{"$ne": "archived"}}, options.Find().SetProjection(bson.M{"variants": 1}))
	if err != nil {
		internal(c, err)
		return false
	}
	var products []Product
	if err := cur.All(ctx, &products); err != nil {
		internal(c, err)
		return false
	}
	ids := bson.A{}
	for _, p := range products {
		low, missing := false, false
		for _, v := range p.Variants {
			if !v.IsActive {
				continue
			}
			low = low || stockState(v) == "low"
			missing = missing || v.CostPrice <= 0
		}
		if (stock != "low" || low) && (!noCost || missing) {
			ids = append(ids, p.ID)
		}
	}
	filter["_id"] = bson.M{"$in": ids}
	return true
}
