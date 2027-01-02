package catalog

import (
	"context"
	"errors"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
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
// The shop carries hundreds of SKUs, not millions, so one projected read and
// in-memory grouping is simpler and cheaper than an aggregation per filter.
// Query: q (product, brand or SKU), state (in|low|out|onRequest),
// group (top-level category id), sort (name|stock), page, limit.
func (a *Handler) inventoryReport(c *gin.Context) {
	ctx := c.Request.Context()
	groups, names, err := a.categoryRoots(ctx)
	if err != nil {
		internal(c, err)
		return
	}
	cur, err := a.collection("products").Find(ctx, bson.M{"status": bson.M{"$ne": "archived"}}, options.Find().SetProjection(bson.M{"name": 1, "slug": 1, "status": 1, "brand": 1, "category": 1, "variants": 1, "stats.unitsSold": 1}))
	if err != nil {
		internal(c, err)
		return
	}
	var products []Product
	if err = cur.All(ctx, &products); err != nil {
		internal(c, err)
		return
	}
	waiting, err := a.waitingCustomers(ctx)
	if err != nil {
		internal(c, err)
		return
	}
	seesCosts := auth.SeesCosts(c)
	rows := []inventoryRow{}
	summary := gin.H{}
	skus, in, low, out, onRequest, units, reserved, value := 0, 0, 0, 0, 0, 0, 0, 0
	// What the stock cost to buy, over the SKUs with a buying price; noCost counts the rest.
	costValue, noCost := 0, 0
	expiringSoon, expired, dated := 0, 0, 0
	today := time.Now().In(nairobi)
	firstDay, lastDay := today.Format(time.DateOnly), today.AddDate(0, 0, 30).Format(time.DateOnly)
	byGroup := map[string]*inventoryGroup{}
	for _, p := range products {
		category := p.Category.Hex()
		group := groups[category]
		for _, v := range p.Variants {
			if !v.IsActive {
				continue
			}
			label := []string{}
			for _, x := range v.Attributes {
				label = append(label, strings.TrimSpace(stringValue(x["value"])+" "+stringValue(x["unit"])))
			}
			image := ""
			if len(v.ImageKeys) > 0 {
				image = a.mediaURL(v.ImageKeys[0])
			}
			row := inventoryRow{ProductID: p.ID.Hex(), ProductName: p.Name, ProductSlug: p.Slug, ProductStatus: p.Status, Brand: p.Brand, CategoryID: category, CategoryName: names[category], GroupID: group, GroupName: names[group], VariantID: v.ID.Hex(), SKU: v.SKU, Label: strings.Join(label, ", "), ImageURL: image, Price: v.Price, CostPrice: v.CostPrice, Barcode: v.Barcode, Stock: v.Stock, Reserved: v.Reserved, OnHand: v.Stock + v.Reserved, LowThreshold: v.LowStockThreshold, IsOnRequest: v.IsOnRequest, State: stockState(v), Waiting: waiting[v.ID], UnitsSold: int(number(p.Stats["unitsSold"]))}
			if !seesCosts {
				row.CostPrice = 0
			}
			row.NextExpiryDate = v.NextExpiryDate
			row.ExpiryStatus = expiryStatus(row.NextExpiryDate, row.OnHand, firstDay, lastDay)
			if row.OnHand > 0 && row.NextExpiryDate != "" {
				dated++
			}
			switch row.ExpiryStatus {
			case "soon":
				expiringSoon++
			case "expired":
				expired++
			}
			rows = append(rows, row)
			skus++
			switch row.State {
			case "in":
				in++
			case "low":
				low++
			case "out":
				out++
			case "onRequest":
				onRequest++
			}
			units += row.OnHand
			reserved += row.Reserved
			value += row.OnHand * row.Price
			if row.CostPrice > 0 {
				costValue += row.OnHand * row.CostPrice
			} else {
				noCost++
			}
			g := byGroup[group]
			if g == nil {
				name := names[group]
				if name == "" {
					name = "Uncategorised"
				}
				g = &inventoryGroup{ID: group, Name: name}
				byGroup[group] = g
			}
			g.SKUs++
			g.Units += row.OnHand
			g.Value += row.OnHand * row.Price
		}
	}
	summary["products"], summary["expiringSoon"], summary["expired"], summary["datedSkus"] = len(products), expiringSoon, expired, dated
	summary["skus"], summary["inStock"], summary["lowStock"], summary["outOfStock"], summary["onRequest"] = skus, in, low, out, onRequest
	summary["unitsOnHand"], summary["unitsReserved"], summary["stockValue"] = units, reserved, value
	if seesCosts {
		summary["stockCost"], summary["skusWithoutCost"] = costValue, noCost
	}
	categoryTotals := []inventoryGroup{}
	for _, g := range byGroup {
		categoryTotals = append(categoryTotals, *g)
	}
	sort.Slice(categoryTotals, func(i, j int) bool { return categoryTotals[i].Value > categoryTotals[j].Value })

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
	group := c.Query("group")
	// variants: a comma-separated list of variant ids, for screens that were
	// handed a set of items (stickers for a delivery just received).
	only := map[string]bool{}
	for _, id := range strings.Split(c.Query("variants"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			only[id] = true
		}
	}
	filtered := rows[:0:0]
	for _, row := range rows {
		if len(only) > 0 && !only[row.VariantID] {
			continue
		}
		if expiry != "" && row.ExpiryStatus != expiry {
			continue
		}
		if state != "" && row.State != state {
			continue
		}
		if group != "" && row.GroupID != group {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(row.ProductName+" "+row.Brand+" "+row.SKU+" "+row.Label+" "+row.Barcode), q) {
			continue
		}
		filtered = append(filtered, row)
	}
	switch c.DefaultQuery("sort", "name") {
	case "name":
		sort.SliceStable(filtered, func(i, j int) bool {
			if expiry != "" && filtered[i].NextExpiryDate != filtered[j].NextExpiryDate {
				return filtered[i].NextExpiryDate < filtered[j].NextExpiryDate
			}
			if filtered[i].ProductName != filtered[j].ProductName {
				return strings.ToLower(filtered[i].ProductName) < strings.ToLower(filtered[j].ProductName)
			}
			return filtered[i].SKU < filtered[j].SKU
		})
	case "stock":
		sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].Stock < filtered[j].Stock })
	case "popular":
		// Best sellers first; within a product its variants stay together.
		sort.SliceStable(filtered, func(i, j int) bool {
			if filtered[i].UnitsSold != filtered[j].UnitsSold {
				return filtered[i].UnitsSold > filtered[j].UnitsSold
			}
			if filtered[i].ProductName != filtered[j].ProductName {
				return strings.ToLower(filtered[i].ProductName) < strings.ToLower(filtered[j].ProductName)
			}
			return filtered[i].SKU < filtered[j].SKU
		})
	default:
		bad(c, "Invalid sort")
		return
	}
	page, limit := pageLimit(c)
	total := int64(len(filtered))
	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	success(c, 200, gin.H{"items": filtered[start:end], "summary": summary, "categories": categoryTotals, "meta": gin.H{"page": page, "limit": limit, "total": total, "pages": int64(math.Ceil(float64(total) / float64(limit))), "hasNextPage": end < total, "hasPreviousPage": page > 1}})
}

// categoryRoots maps every category id to its top-level ancestor, and every
// category id to its name.
func (a *Handler) categoryRoots(ctx context.Context) (map[string]string, map[string]string, error) {
	cur, err := a.collection("categories").Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"name": 1, "parent": 1}))
	if err != nil {
		return nil, nil, err
	}
	var rows []struct {
		ID     bson.ObjectID  `bson:"_id"`
		Name   string         `bson:"name"`
		Parent *bson.ObjectID `bson:"parent"`
	}
	if err = cur.All(ctx, &rows); err != nil {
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
