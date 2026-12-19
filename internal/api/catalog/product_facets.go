package catalog

import (
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// productFacets reflects published products, including brands that have not yet
// been added to the separate brands collection.
func (a *Handler) productFacets(c *gin.Context) {
	ctx := c.Request.Context()
	categoryCursor, err := a.collection("categories").Find(ctx, bson.M{"isActive": true}, options.Find().SetProjection(bson.M{"name": 1, "slug": 1, "parent": 1, "level": 1}))
	if err != nil {
		internal(c, err)
		return
	}
	defer categoryCursor.Close(ctx)
	type categoryRow struct {
		ID     bson.ObjectID `bson:"_id"`
		Name   string        `bson:"name"`
		Slug   string        `bson:"slug"`
		Parent bson.ObjectID `bson:"parent"`
		Level  int           `bson:"level"`
	}
	categoriesByID := map[bson.ObjectID]categoryRow{}
	for categoryCursor.Next(ctx) {
		var row categoryRow
		if err = categoryCursor.Decode(&row); err != nil {
			internal(c, err)
			return
		}
		categoriesByID[row.ID] = row
	}
	if err = categoryCursor.Err(); err != nil {
		internal(c, err)
		return
	}

	productCursor, err := a.collection("products").Find(ctx, bson.M{"status": "active"}, options.Find().SetProjection(bson.M{"brand": 1, "brandSlug": 1, "category": 1, "minPrice": 1, "inStock": 1, "isOnSale": 1, "ratingAverage": 1, "reviewCount": 1}))
	if err != nil {
		internal(c, err)
		return
	}
	defer productCursor.Close(ctx)
	type productRow struct {
		Brand         string        `bson:"brand"`
		BrandSlug     string        `bson:"brandSlug"`
		Category      bson.ObjectID `bson:"category"`
		MinPrice      int           `bson:"minPrice"`
		InStock       bool          `bson:"inStock"`
		IsOnSale      bool          `bson:"isOnSale"`
		RatingAverage float64       `bson:"ratingAverage"`
		ReviewCount   int           `bson:"reviewCount"`
	}
	type brandFacet struct {
		Name  string `json:"name"`
		Slug  string `json:"slug"`
		Count int    `json:"count"`
	}
	brandCounts := map[string]*brandFacet{}
	categoryCounts := map[bson.ObjectID]int{}
	total, minPrice, maxPrice, inStock, onSale, reviewed := 0, 0, 0, 0, 0, 0
	for productCursor.Next(ctx) {
		var row productRow
		if err = productCursor.Decode(&row); err != nil {
			internal(c, err)
			return
		}
		if total == 0 || row.MinPrice < minPrice {
			minPrice = row.MinPrice
		}
		if row.MinPrice > maxPrice {
			maxPrice = row.MinPrice
		}
		total++
		if row.InStock {
			inStock++
		}
		if row.IsOnSale {
			onSale++
		}
		if row.ReviewCount > 0 {
			reviewed++
		}
		brandSlug := row.BrandSlug
		if brandSlug == "" {
			brandSlug = slug(row.Brand)
		}
		if brandSlug != "" {
			if brandCounts[brandSlug] == nil {
				brandCounts[brandSlug] = &brandFacet{Name: strings.TrimSpace(row.Brand), Slug: brandSlug}
			}
			brandCounts[brandSlug].Count++
		}
		// Count each product in its leaf category and every active ancestor.
		seen := map[bson.ObjectID]bool{}
		for id := row.Category; id != bson.NilObjectID && !seen[id]; {
			seen[id] = true
			category, ok := categoriesByID[id]
			if !ok {
				break
			}
			categoryCounts[id]++
			id = category.Parent
		}
	}
	if err = productCursor.Err(); err != nil {
		internal(c, err)
		return
	}
	brands := make([]brandFacet, 0, len(brandCounts))
	for _, brand := range brandCounts {
		brands = append(brands, *brand)
	}
	sort.Slice(brands, func(i, j int) bool { return brands[i].Name < brands[j].Name })
	type categoryFacet struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Slug     string `json:"slug"`
		ParentID string `json:"parentId,omitempty"`
		Level    int    `json:"level"`
		Count    int    `json:"count"`
	}
	categories := make([]categoryFacet, 0, len(categoryCounts))
	for id, count := range categoryCounts {
		row := categoriesByID[id]
		facet := categoryFacet{ID: id.Hex(), Name: row.Name, Slug: row.Slug, Level: row.Level, Count: count}
		if row.Parent != bson.NilObjectID {
			facet.ParentID = row.Parent.Hex()
		}
		categories = append(categories, facet)
	}
	sort.Slice(categories, func(i, j int) bool {
		if categories[i].Level != categories[j].Level {
			return categories[i].Level < categories[j].Level
		}
		return categories[i].Name < categories[j].Name
	})
	success(c, 200, gin.H{"total": total, "categories": categories, "brands": brands, "price": gin.H{"min": minPrice, "max": maxPrice}, "counts": gin.H{"inStock": inStock, "onSale": onSale, "reviewed": reviewed}})
}
