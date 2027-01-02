package catalog

import (
	"context"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"math"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
)

type Variant struct {
	ID             bson.ObjectID `bson:"_id"`
	SKU            string        `bson:"sku"`
	Attributes     []bson.M      `bson:"attributes"`
	Price          int           `bson:"price"` // the selling price (RRP): fixed online, the starting point in the shop
	CompareAtPrice int           `bson:"compareAtPrice"`
	// CostPrice is what the shop paid per unit; 0 means not recorded. Staff only.
	CostPrice         int      `bson:"costPrice"`
	Barcode           string   `bson:"barcode"`
	NextExpiryDate    string   `bson:"nextExpiryDate,omitempty"`
	Stock             int      `bson:"stock"`    // available to sell
	Reserved          int      `bson:"reserved"` // in orders placed but not yet shipped
	LowStockThreshold int      `bson:"lowStockThreshold"`
	IsOnRequest       bool     `bson:"isOnRequest"`
	ImageKeys         []string `bson:"imageKeys"`
	VideoKey          string   `bson:"videoKey"`
	VideoPosterKey    string   `bson:"videoPosterKey"`
	WeightGrams       int      `bson:"weightGrams"`
	IsActive          bool     `bson:"isActive"`
}
type Product struct {
	ID                 bson.ObjectID `bson:"_id"`
	Name               string        `bson:"name"`
	Slug               string        `bson:"slug"`
	Description        string        `bson:"description"`
	ShortDescription   string        `bson:"shortDescription"`
	Brand              string        `bson:"brand"`
	BrandSlug          string        `bson:"brandSlug"`
	Category           bson.ObjectID `bson:"category"`
	Specifications     []bson.M      `bson:"specifications"`
	Tags               []string      `bson:"tags"`
	Variants           []Variant     `bson:"variants"`
	MinPrice           int           `bson:"minPrice"`
	MaxPrice           int           `bson:"maxPrice"`
	InStock            bool          `bson:"inStock"`
	Status             string        `bson:"status"`
	IsFeatured         bool          `bson:"isFeatured"`
	RatingAverage      float64       `bson:"ratingAverage"`
	ReviewCount        int           `bson:"reviewCount"`
	PublishedAt        *time.Time    `bson:"publishedAt"`
	IsOnSale           bool          `bson:"isOnSale"`
	MaxDiscountPercent int           `bson:"maxDiscountPercent"`
	Stats              bson.M        `bson:"stats"`
	SEOTitle           string        `bson:"seoTitle"`
	SEODescription     string        `bson:"seoDescription"`
	SEOKeywords        []string      `bson:"seoKeywords"`
	CreatedAt          time.Time     `bson:"createdAt"`
	UpdatedAt          time.Time     `bson:"updatedAt"`
}

func (a *Handler) mediaURL(key string) string {
	return service.NewStorage(a.cfg).PublicURL(key)
}
func stockState(v Variant) string {
	if v.Stock > 0 {
		if v.Stock <= v.LowStockThreshold {
			return "low"
		}
		return "in"
	}
	if v.IsOnRequest {
		return "onRequest"
	}
	return "out"
}
func (a *Handler) publicVariant(p Product, v Variant) gin.H {
	images, urls := []gin.H{}, []string{}
	for _, key := range v.ImageKeys {
		url := a.mediaURL(key)
		urls = append(urls, url)
		images = append(images, gin.H{"url": url, "alt": p.Name})
	}
	discount := 0
	if v.CompareAtPrice > v.Price {
		discount = v.CompareAtPrice - v.Price
	}
	percent := 0
	if discount > 0 {
		percent = int(math.Round(float64(discount) * 100 / float64(v.CompareAtPrice)))
	}
	var video any
	if v.VideoKey != "" {
		video = gin.H{"url": a.mediaURL(v.VideoKey), "posterUrl": a.mediaURL(v.VideoPosterKey)}
	}
	return gin.H{"id": v.ID.Hex(), "sku": v.SKU, "attributes": httpx.NonNil(v.Attributes), "price": v.Price, "compareAtPrice": v.CompareAtPrice, "discount": discount, "discountPercent": percent, "stock": v.Stock, "stockState": stockState(v), "isOnRequest": v.IsOnRequest, "imageUrls": urls, "images": images, "video": video, "weightGrams": v.WeightGrams, "isActive": v.IsActive, "gtin": manufacturerGTIN(v.Barcode)}
}

// adminProduct adds each variant's reserved and on-hand counts. Shoppers only
// see stock, which is what they can buy.
func (a *Handler) adminProduct(p Product) gin.H {
	out := a.publicProduct(p)
	for i, v := range out["variants"].([]gin.H) {
		v["reserved"] = p.Variants[i].Reserved
		v["onHand"] = p.Variants[i].Stock + p.Variants[i].Reserved
		// Editors send storage keys back, never URLs.
		v["imageKeys"] = httpx.NonNil(p.Variants[i].ImageKeys)
		v["videoKey"], v["videoPosterKey"] = p.Variants[i].VideoKey, p.Variants[i].VideoPosterKey
		v["lowStockThreshold"] = p.Variants[i].LowStockThreshold
		v["costPrice"], v["barcode"] = p.Variants[i].CostPrice, p.Variants[i].Barcode
	}
	return out
}

// nameCategories adds each product's category name and slug to its admin
// output (outs[i] belongs to ps[i]), from one read of the categories. A
// product whose category was deleted keeps just the id.
func (a *Handler) nameCategories(ctx context.Context, outs []gin.H, ps []Product) error {
	ids := bson.A{}
	for _, p := range ps {
		ids = append(ids, p.Category)
	}
	if len(ids) == 0 {
		return nil
	}
	cur, err := a.collection("categories").Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, options.Find().SetProjection(bson.M{"name": 1, "slug": 1}))
	if err != nil {
		return err
	}
	var rows []struct {
		ID   bson.ObjectID `bson:"_id"`
		Name string        `bson:"name"`
		Slug string        `bson:"slug"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return err
	}
	byID := map[bson.ObjectID]gin.H{}
	for _, r := range rows {
		byID[r.ID] = gin.H{"id": r.ID.Hex(), "name": r.Name, "slug": r.Slug}
	}
	for i, p := range ps {
		if category, ok := byID[p.Category]; ok {
			outs[i]["category"] = category
		}
	}
	return nil
}

func (a *Handler) publicProduct(p Product) gin.H {
	variants := []gin.H{}
	hero := ""
	rank := map[string]int{"out": 0, "onRequest": 1, "low": 2, "in": 3}
	state := "out"
	for _, v := range p.Variants {
		variants = append(variants, a.publicVariant(p, v))
		if hero == "" && len(v.ImageKeys) > 0 {
			hero = v.ImageKeys[0]
		}
		if v.IsActive && rank[stockState(v)] > rank[state] {
			state = stockState(v)
		}
	}
	unitsSold := 0
	if n, ok := p.Stats["unitsSold"].(int32); ok {
		unitsSold = int(n)
	}
	if n, ok := p.Stats["unitsSold"].(int64); ok {
		unitsSold = int(n)
	}
	return gin.H{"id": p.ID.Hex(), "name": p.Name, "slug": p.Slug, "description": p.Description, "shortDescription": p.ShortDescription, "brand": p.Brand, "brandSlug": p.BrandSlug, "category": gin.H{"id": p.Category.Hex()}, "heroImageUrl": a.mediaURL(hero), "specifications": httpx.NonNil(p.Specifications), "tags": httpx.NonNil(p.Tags), "variants": variants, "minPrice": p.MinPrice, "maxPrice": p.MaxPrice, "inStock": p.InStock, "stockState": state, "status": p.Status, "isFeatured": p.IsFeatured, "ratingAverage": p.RatingAverage, "reviewCount": p.ReviewCount, "publishedAt": p.PublishedAt, "isOnSale": p.IsOnSale, "maxDiscountPercent": p.MaxDiscountPercent, "unitsSold": unitsSold, "seoTitle": p.SEOTitle, "seoDescription": p.SEODescription, "seoKeywords": httpx.NonNil(p.SEOKeywords), "createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt}
}

// Product cards only need the fields used below, even when a description or
// other product detail was used for matching the query.
var productCardFields = bson.M{
	"name": 1, "slug": 1, "brand": 1, "brandSlug": 1, "category": 1,
	"minPrice": 1, "maxPrice": 1, "maxDiscountPercent": 1, "inStock": 1, "status": 1,
	"stats.unitsSold": 1, "publishedAt": 1, "isFeatured": 1, "ratingAverage": 1,
	"reviewCount": 1, "isOnSale": 1, "createdAt": 1, "updatedAt": 1,
	"variants._id": 1, "variants.isActive": 1, "variants.attributes": 1,
	"variants.imageKeys": 1, "variants.videoKey": 1, "variants.stock": 1,
	"variants.lowStockThreshold": 1, "variants.isOnRequest": 1,
	"variants.price": 1, "variants.compareAtPrice": 1,
}

func (a *Handler) productCard(p Product) gin.H {
	media := []gin.H{}
	image := ""
	hasVideo := false
	state := "out"
	rank := map[string]int{"out": 0, "onRequest": 1, "low": 2, "in": 3}
	compare := 0
	active := 0
	for _, v := range p.Variants {
		if v.IsActive {
			active++
		}
		if v.IsActive && len(v.ImageKeys) > 0 {
			label := ""
			for _, x := range v.Attributes {
				if label != "" {
					label += ", "
				}
				label += stringValue(x["name"]) + " " + stringValue(x["value"])
			}
			url := a.mediaURL(v.ImageKeys[0])
			if image == "" {
				image = url
			}
			media = append(media, gin.H{"variantId": v.ID.Hex(), "label": label, "imageUrl": url})
		}
		if v.VideoKey != "" {
			hasVideo = true
		}
		if v.IsActive && rank[stockState(v)] > rank[state] {
			state = stockState(v)
		}
		if v.IsActive && v.CompareAtPrice > v.Price && v.CompareAtPrice > compare {
			compare = v.CompareAtPrice
		}
	}
	units := 0
	if n, ok := p.Stats["unitsSold"].(int32); ok {
		units = int(n)
	}
	if n, ok := p.Stats["unitsSold"].(int64); ok {
		units = int(n)
	}
	return gin.H{"id": p.ID.Hex(), "name": p.Name, "slug": p.Slug, "brand": p.Brand, "brandSlug": p.BrandSlug, "categoryId": p.Category.Hex(), "imageUrl": image, "variantMedia": media, "hasVideo": hasVideo, "minPrice": p.MinPrice, "maxPrice": p.MaxPrice, "compareAtPrice": compare, "discountPercent": p.MaxDiscountPercent, "inStock": p.InStock, "stockState": state, "status": p.Status, "variantCount": active, "unitsSold": units, "publishedAt": p.PublishedAt, "isFeatured": p.IsFeatured, "ratingAverage": p.RatingAverage, "reviewCount": p.ReviewCount, "isOnSale": p.IsOnSale, "createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt}
}
