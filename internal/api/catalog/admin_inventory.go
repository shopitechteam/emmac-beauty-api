package catalog

import (
	"context"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// setDiscount puts every active variant of a product on sale at one
// percentage, or takes it off sale when percent is 0.
//
// It only writes each variant's compareAtPrice (the was-price) and the sale
// fields derived from it. Sending the whole variants array back from the
// admin instead would overwrite images, video and stock settings with
// whatever the form happened to hold.
func (a *Handler) setDiscount(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Percent *int `json:"percent"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Percent == nil || *in.Percent < 0 || *in.Percent > 90 {
		bad(c, "percent must be a whole number from 0 to 90")
		return
	}
	percent := *in.Percent
	ctx := c.Request.Context()
	var p Product
	err := a.collection("products").FindOne(ctx, bson.M{"_id": id}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Product")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	set := bson.M{"updatedAt": time.Now().UTC(), "saleStartsAt": nil, "saleEndsAt": nil}
	onSale, best := false, 0
	for i, v := range p.Variants {
		field := "variants." + strconv.Itoa(i) + "."
		set[field+"saleStartsAt"] = nil
		set[field+"saleEndsAt"] = nil
		if percent == 0 || !v.IsActive || v.Price <= 0 {
			set[field+"compareAtPrice"] = 0
			continue
		}
		// The was-price comes from the live price, so the shopper gets the
		// percentage that is advertised (to the nearest shilling).
		was := int(math.Round(float64(v.Price) / (1 - float64(percent)/100)))
		if was <= v.Price {
			was = v.Price + 1
		}
		set[field+"compareAtPrice"] = was
		onSale = true
		if actual := int(math.Round(float64(was-v.Price) * 100 / float64(was))); actual > best {
			best = actual
		}
	}
	set["isOnSale"] = onSale
	set["maxDiscountPercent"] = best
	// Pinned to the variants that were read: a concurrent edit that added or
	// removed a variant would shift the indexes written above.
	filter := bson.M{"_id": id, "variants": bson.M{"$size": len(p.Variants)}}
	if len(p.Variants) > 0 {
		filter["variants."+strconv.Itoa(len(p.Variants)-1)+"._id"] = p.Variants[len(p.Variants)-1].ID
	}
	res, err := a.collection("products").UpdateOne(ctx, filter, bson.M{"$set": set})
	if err != nil {
		internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		failure(c, 409, "CONFLICT", "The product changed while saving; reload and try again")
		return
	}
	a.getProductByID(c)
}

type inventoryRow struct {
	ProductID      string `json:"productId"`
	ProductName    string `json:"productName"`
	ProductSlug    string `json:"productSlug"`
	ProductStatus  string `json:"productStatus"`
	Brand          string `json:"brand"`
	CategoryID     string `json:"categoryId"`
	CategoryName   string `json:"categoryName"`
	GroupID        string `json:"groupId"`
	GroupName      string `json:"groupName"`
	VariantID      string `json:"variantId"`
	SKU            string `json:"sku"`
	Label          string `json:"label"`
	ImageURL       string `json:"imageUrl"`
	Price          int    `json:"price"`
	CostPrice      int    `json:"costPrice"`
	Barcode        string `json:"barcode,omitempty"`
	Stock          int    `json:"stock"`
	Reserved       int    `json:"reserved"`
	OnHand         int    `json:"onHand"`
	LowThreshold   int    `json:"lowStockThreshold"`
	IsOnRequest    bool   `json:"isOnRequest"`
	State          string `json:"state"`
	NextExpiryDate string `json:"nextExpiryDate,omitempty"`
	ExpiryStatus   string `json:"expiryStatus,omitempty"`
	Waiting        int    `json:"waiting"`   // customers to tell when it is back in stock
	UnitsSold      int    `json:"unitsSold"` // the product's, all time: the till puts best sellers first
}

type inventoryGroup struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	SKUs  int    `json:"skus"`
	Units int    `json:"units"`
	Value int    `json:"value"`
}

// inventoryReport lists every sellable SKU (active variants of draft and
// active products) with its counts, plus totals for the whole shop.
//
// The shop carries hundreds of SKUs, not millions, so grouping the
// in-memory snapshot is simpler and cheaper than an aggregation per filter.
// Query: q (product, brand or SKU), state (in|low|out|onRequest),
// group (top-level category id), sort (name|stock), page, limit.
func (a *Handler) inventoryReport(c *gin.Context) {
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	state := c.Query("state")
	if state != "" && state != "in" && state != "low" && state != "out" && state != "onRequest" {
		bad(c, "Invalid state")
		return
	}
	expiry := c.Query("expiry")
	if expiry != "" && expiry != "soon" && expiry != "expired" {
		bad(c, "Invalid expiry")
		return
	}
	order := c.DefaultQuery("sort", "name")
	if order != "name" && order != "stock" && order != "popular" {
		bad(c, "Invalid sort")
		return
	}
	page, limit := pageLimit(c)
	if page > math.MaxInt64/limit {
		bad(c, "Invalid page")
		return
	}
	groupFilter := c.Query("group")
	only := map[string]bool{}
	for _, id := range strings.Split(c.Query("variants"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			only[id] = true
		}
	}

	ctx := c.Request.Context()
	var groups, names map[string]string
	var products []Product
	var waiting map[bson.ObjectID]int
	err := httpx.Together(
		func() (err error) { groups, names, err = a.categoryRoots(ctx); return },
		func() (err error) { products, err = a.stockProducts(ctx); return },
		func() (err error) { waiting, err = a.waitingCustomers(ctx); return },
	)
	if err != nil {
		internal(c, err)
		return
	}

	type match struct {
		product                              *Product
		variant                              *Variant
		name, category, group, state, expiry string
		unitsSold                            int
	}
	filtered := make([]match, 0, len(products))
	seesCosts := auth.SeesCosts(c)
	skus, in, low, out, onRequest, units, reserved, value := 0, 0, 0, 0, 0, 0, 0, 0
	costValue, noCost := 0, 0
	expiringSoon, expired, dated := 0, 0, 0
	today := time.Now().In(nairobi)
	firstDay, lastDay := today.Format(time.DateOnly), today.AddDate(0, 0, 30).Format(time.DateOnly)
	byGroup := map[string]*inventoryGroup{}
	for i := range products {
		p := &products[i]
		category := p.Category.Hex()
		group := groups[category]
		name := strings.ToLower(p.Name)
		sold := int(number(p.Stats["unitsSold"]))
		stats := byGroup[group]
		for j := range p.Variants {
			v := &p.Variants[j]
			if !v.IsActive {
				continue
			}
			onHand := v.Stock + v.Reserved
			stock := stockState(*v)
			expires := expiryStatus(v.NextExpiryDate, onHand, firstDay, lastDay)
			if onHand > 0 && v.NextExpiryDate != "" {
				dated++
			}
			switch expires {
			case "soon":
				expiringSoon++
			case "expired":
				expired++
			}
			skus++
			switch stock {
			case "in":
				in++
			case "low":
				low++
			case "out":
				out++
			case "onRequest":
				onRequest++
			}
			units += onHand
			reserved += v.Reserved
			value += onHand * v.Price
			if v.CostPrice > 0 {
				costValue += onHand * v.CostPrice
			} else {
				noCost++
			}
			if stats == nil {
				groupName := names[group]
				if groupName == "" {
					groupName = "Uncategorised"
				}
				stats = &inventoryGroup{ID: group, Name: groupName}
				byGroup[group] = stats
			}
			stats.SKUs++
			stats.Units += onHand
			stats.Value += onHand * v.Price

			if (expiry != "" && expires != expiry) || (state != "" && stock != state) ||
				(groupFilter != "" && group != groupFilter) || (len(only) > 0 && !only[v.ID.Hex()]) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(p.Name+" "+p.Brand+" "+v.SKU+" "+variantLabel(*v)+" "+v.Barcode), q) {
				continue
			}
			filtered = append(filtered, match{product: p, variant: v, name: name, category: category,
				group: group, state: stock, expiry: expires, unitsSold: sold})
		}
	}

	summary := gin.H{"products": len(products), "expiringSoon": expiringSoon, "expired": expired, "datedSkus": dated,
		"skus": skus, "inStock": in, "lowStock": low, "outOfStock": out, "onRequest": onRequest,
		"unitsOnHand": units, "unitsReserved": reserved, "stockValue": value}
	if seesCosts {
		summary["stockCost"], summary["skusWithoutCost"] = costValue, noCost
	}
	categoryTotals := make([]inventoryGroup, 0, len(byGroup))
	for _, stats := range byGroup {
		categoryTotals = append(categoryTotals, *stats)
	}
	sort.Slice(categoryTotals, func(i, j int) bool { return categoryTotals[i].Value > categoryTotals[j].Value })

	sort.SliceStable(filtered, func(i, j int) bool {
		left, right := filtered[i], filtered[j]
		switch order {
		case "stock":
			return left.variant.Stock < right.variant.Stock
		case "name":
			if expiry != "" && left.variant.NextExpiryDate != right.variant.NextExpiryDate {
				return left.variant.NextExpiryDate < right.variant.NextExpiryDate
			}
		case "popular":
			if left.unitsSold != right.unitsSold {
				return left.unitsSold > right.unitsSold
			}
		}
		if left.product.Name != right.product.Name {
			return left.name < right.name
		}
		return left.variant.SKU < right.variant.SKU
	})

	total := int64(len(filtered))
	start := min((page-1)*limit, total)
	end := min(start+limit, total)
	items := make([]inventoryRow, 0, end-start)
	for _, m := range filtered[start:end] {
		p, v := m.product, m.variant
		image := ""
		if len(v.ImageKeys) > 0 {
			image = a.mediaURL(v.ImageKeys[0])
		}
		row := inventoryRow{ProductID: p.ID.Hex(), ProductName: p.Name, ProductSlug: p.Slug,
			ProductStatus: p.Status, Brand: p.Brand, CategoryID: m.category, CategoryName: names[m.category],
			GroupID: m.group, GroupName: names[m.group], VariantID: v.ID.Hex(), SKU: v.SKU, Label: variantLabel(*v),
			ImageURL: image, Price: v.Price, Barcode: v.Barcode, Stock: v.Stock, Reserved: v.Reserved,
			OnHand: v.Stock + v.Reserved, LowThreshold: v.LowStockThreshold, IsOnRequest: v.IsOnRequest,
			State: m.state, NextExpiryDate: v.NextExpiryDate, ExpiryStatus: m.expiry, Waiting: waiting[v.ID], UnitsSold: m.unitsSold}
		if seesCosts {
			row.CostPrice = v.CostPrice
		}
		items = append(items, row)
	}
	success(c, 200, gin.H{"items": items, "summary": summary, "categories": categoryTotals, "meta": gin.H{
		"page": page, "limit": limit, "total": total, "pages": int64(math.Ceil(float64(total) / float64(limit))),
		"hasNextPage": end < total, "hasPreviousPage": page > 1}})
}

// categoryRoots maps every category id to its top-level ancestor, and every
// category id to its name.
func (a *Handler) categoryRoots(ctx context.Context) (map[string]string, map[string]string, error) {
	rows, err := a.categories.all(ctx, a.collection("categories"))
	if err != nil {
		return nil, nil, err
	}
	parent, names := map[string]string{}, map[string]string{}
	for _, r := range rows {
		names[r.ID.Hex()] = r.Name
		if r.Parent != nil && !r.Parent.IsZero() {
			parent[r.ID.Hex()] = r.Parent.Hex()
		}
	}
	roots := map[string]string{}
	for id := range names {
		root := id
		for depth := 0; depth < 3 && parent[root] != ""; depth++ {
			root = parent[root]
		}
		roots[id] = root
	}
	return roots, names, nil
}
