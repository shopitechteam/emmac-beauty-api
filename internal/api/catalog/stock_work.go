package catalog

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The jobs the shop repeats every week, each as one save: a supplier delivery
// received, a stock count, the list of what to reorder.

var nairobi = func() *time.Location {
	if loc, err := time.LoadLocation("Africa/Nairobi"); err == nil {
		return loc
	}
	return time.FixedZone("EAT", 3*3600)
}()

func staffName(c *gin.Context) (bson.ObjectID, string) {
	u := auth.CurrentUser(c)
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		name = u.Email
	}
	return u.ID, name
}

type StockLineRef struct {
	Product bson.ObjectID `bson:"product" json:"productId"`
	Variant bson.ObjectID `bson:"variant" json:"variantId"`
	SKU     string        `bson:"sku" json:"sku"`
	Name    string        `bson:"name" json:"name"`
	Label   string        `bson:"label,omitempty" json:"label,omitempty"`
}

type deliveryLine struct {
	StockLineRef `bson:",inline"`
	Quantity     int `bson:"quantity" json:"quantity"`
	// UnitCost is the buying price on this delivery; 0 when not given. It
	// becomes the variant's buying price. PreviousCost is what it was before.
	UnitCost     int `bson:"unitCost" json:"unitCost"`
	PreviousCost int `bson:"previousCost" json:"previousCost"`
}

type delivery struct {
	ID         bson.ObjectID  `bson:"_id" json:"id"`
	Key        string         `bson:"key" json:"-"`
	Supplier   string         `bson:"supplier" json:"supplier"`
	Reference  string         `bson:"reference,omitempty" json:"reference,omitempty"`
	Note       string         `bson:"note,omitempty" json:"note,omitempty"`
	Lines      []deliveryLine `bson:"lines" json:"lines"`
	Units      int            `bson:"units" json:"units"`
	TotalCost  int            `bson:"totalCost" json:"totalCost"`
	By         bson.ObjectID  `bson:"by" json:"-"`
	ByName     string         `bson:"byName" json:"byName"`
	ReceivedAt time.Time      `bson:"receivedAt" json:"receivedAt"`
}

// variantRef finds a product's variant and its display label.
func variantRef(p Product, variantID bson.ObjectID) (Variant, string, bool) {
	for _, v := range p.Variants {
		if v.ID == variantID {
			return v, variantLabel(v), true
		}
	}
	return Variant{}, "", false
}

func variantLabel(v Variant) string {
	parts := make([]string, 0, len(v.Attributes))
	for _, attr := range v.Attributes {
		parts = append(parts, strings.TrimSpace(stringValue(attr["value"])+" "+stringValue(attr["unit"])))
	}
	return strings.Join(parts, ", ")
}

func (a *Handler) productsByID(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]Product, error) {
	cur, err := a.collection("products").Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return nil, err
	}
	var rows []Product
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]Product{}
	for _, p := range rows {
		out[p.ID] = p
	}
	return out, nil
}

type lineInput struct {
	ProductID string `json:"productId"`
	VariantID string `json:"variantId"`
	Quantity  int    `json:"quantity"`
	UnitCost  int    `json:"unitCost"`
	Counted   *int   `json:"counted"`
}

// resolveLines checks every line names a live variant, once.
func (a *Handler) resolveLines(c *gin.Context, in []lineInput) ([]StockLineRef, map[bson.ObjectID]Product, bool) {
	if len(in) == 0 || len(in) > 300 {
		bad(c, "Add between 1 and 300 items")
		return nil, nil, false
	}
	ids := []bson.ObjectID{}
	refs := make([]StockLineRef, len(in))
	seen := map[bson.ObjectID]bool{}
	for i, line := range in {
		pid, errP := bson.ObjectIDFromHex(line.ProductID)
		vid, errV := bson.ObjectIDFromHex(line.VariantID)
		if errP != nil || errV != nil {
			bad(c, "Unknown item in the list")
			return nil, nil, false
		}
		if seen[vid] {
			bad(c, "An item is in the list twice; put the whole quantity on one line")
			return nil, nil, false
		}
		seen[vid] = true
		refs[i] = StockLineRef{Product: pid, Variant: vid}
		ids = append(ids, pid)
	}
	products, err := a.productsByID(c.Request.Context(), ids)
	if err != nil {
		internal(c, err)
		return nil, nil, false
	}
	for i := range refs {
		p, found := products[refs[i].Product]
		v, label, hasVariant := variantRef(p, refs[i].Variant)
		if !found || !hasVariant {
			failure(c, 409, "CONFLICT", "An item in the list is no longer in the catalogue. Remove it and add it again.")
			return nil, nil, false
		}
		refs[i].SKU, refs[i].Name, refs[i].Label = v.SKU, p.Name, label
	}
	return refs, products, true
}

func keyFrom(c *gin.Context) (string, bool) {
	key := c.GetHeader("Idempotency-Key")
	if !adjustKeyPattern.MatchString(key) {
		bad(c, "Idempotency-Key must be 8–128 letters, numbers, dots, colons, underscores or hyphens")
		return "", false
	}
	return key, true
}

// receiveDelivery adds a supplier delivery to stock in one transaction: every
// line's units go on the shelf, and a buying price given becomes the
// variant's buying price. A repeated Idempotency-Key returns the first save.
func (a *Handler) receiveDelivery(c *gin.Context) {
	key, ok := keyFrom(c)
	if !ok {
		return
	}
	var in struct {
		Supplier  string      `json:"supplier"`
		Reference string      `json:"reference"`
		Note      string      `json:"note"`
		Lines     []lineInput `json:"lines"`
	}
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid delivery")
		return
	}
	supplier, reference, note := strings.TrimSpace(in.Supplier), strings.TrimSpace(in.Reference), strings.TrimSpace(in.Note)
	if len(supplier) > 80 || len(reference) > 60 || len(note) > 500 {
		bad(c, "Keep the supplier under 80 characters, the invoice number under 60 and the note under 500")
		return
	}
	for _, line := range in.Lines {
		if line.Quantity < 1 || line.Quantity > 100_000 {
			bad(c, "Each item needs a quantity of at least 1")
			return
		}
		if line.UnitCost < 0 || line.UnitCost > 10_000_000 {
			bad(c, "A buying price must be 0 or more")
			return
		}
	}
	refs, products, ok := a.resolveLines(c, in.Lines)
	if !ok {
		return
	}
	by, byName := staffName(c)
	d := delivery{ID: bson.NewObjectID(), Key: key, Supplier: supplier, Reference: reference, Note: note, By: by, ByName: byName, ReceivedAt: time.Now().UTC()}
	for i, ref := range refs {
		v, _, _ := variantRef(products[ref.Product], ref.Variant)
		line := deliveryLine{StockLineRef: ref, Quantity: in.Lines[i].Quantity, UnitCost: in.Lines[i].UnitCost, PreviousCost: v.CostPrice}
		d.Lines = append(d.Lines, line)
		d.Units += line.Quantity
		d.TotalCost += line.Quantity * line.UnitCost
	}
	reason := "Delivery received"
	if supplier != "" {
		reason = "Delivery from " + supplier
	}
	ctx := c.Request.Context()
	var existing delivery
	err := a.inventory.Transaction(ctx, func(ctx context.Context) error {
		if err := a.collection("stock_deliveries").FindOne(ctx, bson.M{"key": key}).Decode(&existing); err == nil {
			return nil
		} else if !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
		existing = delivery{}
		if _, err := a.collection("stock_deliveries").InsertOne(ctx, d); err != nil {
			return err
		}
		for i, line := range d.Lines {
			m := repository.Movement{Key: fmt.Sprintf("receive:%s:%d", d.ID.Hex(), i), Type: "receive", Product: line.Product, Variant: line.Variant, Available: line.Quantity, Reason: reason, By: by}
			if err := a.inventory.Move(ctx, &m); err != nil {
				return err
			}
			if line.UnitCost > 0 {
				if _, err := a.collection("products").UpdateOne(ctx, bson.M{"_id": line.Product, "variants._id": line.Variant}, bson.M{"$set": bson.M{"variants.$.costPrice": line.UnitCost, "updatedAt": time.Now().UTC()}}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if errors.Is(err, repository.ErrMissingVariant) {
		failure(c, 409, "CONFLICT", "An item in the list is no longer in the catalogue. Remove it and add it again.")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	if !existing.ID.IsZero() {
		success(c, http.StatusOK, a.deliveryView(c, existing))
		return
	}
	ids := []bson.ObjectID{}
	for _, line := range d.Lines {
		ids = append(ids, line.Product)
	}
	a.inventory.Refresh(ctx, ids)
	success(c, http.StatusCreated, a.deliveryView(c, d))
}

func (a *Handler) deliveryView(c *gin.Context, d delivery) delivery {
	if auth.SeesCosts(c) {
		return d
	}
	d.TotalCost = 0
	lines := make([]deliveryLine, len(d.Lines))
	for i, line := range d.Lines {
		line.UnitCost, line.PreviousCost = 0, 0
		lines[i] = line
	}
	d.Lines = lines
	return d
}

// listDeliveries: page, limit; newest first. suppliers lists the names used
// before, for the form to suggest.
func (a *Handler) listDeliveries(c *gin.Context) {
	ctx := c.Request.Context()
	page, limit := pageLimit(c)
	total, err := a.collection("stock_deliveries").CountDocuments(ctx, bson.M{})
	if err != nil {
		internal(c, err)
		return
	}
	cur, err := a.collection("stock_deliveries").Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "receivedAt", Value: -1}}).SetSkip((page-1)*limit).SetLimit(limit))
	if err != nil {
		internal(c, err)
		return
	}
	rows := []delivery{}
	if err := cur.All(ctx, &rows); err != nil {
		internal(c, err)
		return
	}
	items := make([]delivery, len(rows))
	for i, d := range rows {
		items[i] = a.deliveryView(c, d)
	}
	var suppliers []string
	if err := a.collection("stock_deliveries").Distinct(ctx, "supplier", bson.M{"supplier": bson.M{"$ne": ""}}).Decode(&suppliers); err != nil {
		internal(c, err)
		return
	}
	if suppliers == nil {
		suppliers = []string{}
	}
	sort.Strings(suppliers)
	success(c, http.StatusOK, gin.H{"items": items, "suppliers": suppliers, "meta": gin.H{"page": page, "limit": limit, "total": total, "pages": int64(math.Ceil(float64(total) / float64(limit))), "hasNextPage": page*limit < total, "hasPreviousPage": page > 1}})
}

type countLine struct {
	StockLineRef `bson:",inline"`
	Expected     int `bson:"expected" json:"expected"`
	Counted      int `bson:"counted" json:"counted"`
	Difference   int `bson:"difference" json:"difference"`
	UnitCost     int `bson:"unitCost" json:"unitCost"`
}

type countShort struct{ message string }

func (e countShort) Error() string { return e.message }

type stockCount struct {
	ID        bson.ObjectID `bson:"_id" json:"id"`
	Key       string        `bson:"key" json:"-"`
	Area      string        `bson:"area,omitempty" json:"area,omitempty"`
	Note      string        `bson:"note,omitempty" json:"note,omitempty"`
	Lines     []countLine   `bson:"lines" json:"lines"`
	Changed   int           `bson:"changed" json:"changed"`
	Missing   int           `bson:"missing" json:"missing"` // units fewer than the system had
	Extra     int           `bson:"extra" json:"extra"`
	ValueLost int           `bson:"valueLost" json:"valueLost"` // at buying price, net of extra units
	By        bson.ObjectID `bson:"by" json:"-"`
	ByName    string        `bson:"byName" json:"byName"`
	CountedAt time.Time     `bson:"countedAt" json:"countedAt"`
}

// countStock saves a shelf count: each line is the units physically there,
// including any waiting to go out on orders. The system count is corrected to
// match in one transaction, and the differences are kept as the count's
// record.
func (a *Handler) countStock(c *gin.Context) {
	key, ok := keyFrom(c)
	if !ok {
		return
	}
	var in struct {
		Area  string      `json:"area"`
		Note  string      `json:"note"`
		Lines []lineInput `json:"lines"`
	}
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid count")
		return
	}
	area, note := strings.TrimSpace(in.Area), strings.TrimSpace(in.Note)
	if len(area) > 80 || len(note) > 500 {
		bad(c, "Keep the area under 80 characters and the note under 500")
		return
	}
	for _, line := range in.Lines {
		if line.Counted == nil || *line.Counted < 0 || *line.Counted > 1_000_000 {
			bad(c, "Enter a count of 0 or more for every item")
			return
		}
	}
	refs, products, ok := a.resolveLines(c, in.Lines)
	if !ok {
		return
	}
	by, byName := staffName(c)
	ctx := c.Request.Context()
	var saved stockCount
	err := a.inventory.Transaction(ctx, func(ctx context.Context) error {
		saved = stockCount{}
		if err := a.collection("stock_counts").FindOne(ctx, bson.M{"key": key}).Decode(&saved); err == nil {
			return nil
		} else if !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
		saved = stockCount{ID: bson.NewObjectID(), Key: key, Area: area, Note: note, By: by, ByName: byName, CountedAt: time.Now().UTC()}
		for i, ref := range refs {
			states, err := a.inventory.Variants(ctx, ref.Product)
			if err != nil {
				return err
			}
			var state *repository.VariantState
			for j := range states {
				if states[j].ID == ref.Variant {
					state = &states[j]
				}
			}
			if state == nil {
				return repository.ErrMissingVariant
			}
			counted := *in.Lines[i].Counted
			if counted < state.Reserved {
				// Returning an error aborts the transaction: no line of the
				// count is applied.
				return countShort{fmt.Sprintf("%s has %d waiting to go out on orders, more than the %d counted. Check the orders shelf and count again.", ref.Name, state.Reserved, counted)}
			}
			v, _, _ := variantRef(products[ref.Product], ref.Variant)
			line := countLine{StockLineRef: ref, Expected: state.Stock + state.Reserved, Counted: counted, UnitCost: v.CostPrice}
			line.Difference = line.Counted - line.Expected
			saved.Lines = append(saved.Lines, line)
			if line.Difference == 0 {
				continue
			}
			saved.Changed++
			if line.Difference < 0 {
				saved.Missing -= line.Difference
			} else {
				saved.Extra += line.Difference
			}
			saved.ValueLost -= line.Difference * v.CostPrice
			m := repository.Movement{Key: fmt.Sprintf("count:%s:%d", saved.ID.Hex(), i), Type: "count", Product: ref.Product, Variant: ref.Variant, Available: line.Difference, Reason: "Stock count", By: by}
			if err := a.inventory.Move(ctx, &m); err != nil {
				return err
			}
		}
		_, err := a.collection("stock_counts").InsertOne(ctx, saved)
		return err
	})
	var short countShort
	if errors.As(err, &short) {
		failure(c, 409, "CONFLICT", short.message)
		return
	}
	if errors.Is(err, repository.ErrMissingVariant) {
		failure(c, 409, "CONFLICT", "An item in the list is no longer in the catalogue. Remove it and count again.")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	ids := []bson.ObjectID{}
	for _, line := range saved.Lines {
		ids = append(ids, line.Product)
	}
	a.inventory.Refresh(ctx, ids)
	success(c, http.StatusCreated, a.countView(c, saved))
}

func (a *Handler) countView(c *gin.Context, s stockCount) stockCount {
	if auth.SeesCosts(c) {
		return s
	}
	s.ValueLost = 0
	lines := make([]countLine, len(s.Lines))
	for i, line := range s.Lines {
		line.UnitCost = 0
		lines[i] = line
	}
	s.Lines = lines
	return s
}

func (a *Handler) listCounts(c *gin.Context) {
	ctx := c.Request.Context()
	page, limit := pageLimit(c)
	total, err := a.collection("stock_counts").CountDocuments(ctx, bson.M{})
	if err != nil {
		internal(c, err)
		return
	}
	cur, err := a.collection("stock_counts").Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "countedAt", Value: -1}}).SetSkip((page-1)*limit).SetLimit(limit))
	if err != nil {
		internal(c, err)
		return
	}
	rows := []stockCount{}
	if err := cur.All(ctx, &rows); err != nil {
		internal(c, err)
		return
	}
	for i := range rows {
		rows[i] = a.countView(c, rows[i])
	}
	pageResponse(c, rows, total, page, limit)
}

type reorderRow struct {
	ProductID string  `json:"productId"`
	VariantID string  `json:"variantId"`
	Name      string  `json:"name"`
	Label     string  `json:"label"`
	Brand     string  `json:"brand"`
	SKU       string  `json:"sku"`
	ImageURL  string  `json:"imageUrl"`
	Stock     int     `json:"stock"`
	Reserved  int     `json:"reserved"`
	Sold30    int     `json:"sold30"`
	PerWeek   float64 `json:"perWeek"`
	DaysLeft  *int    `json:"daysLeft"`
	Suggest   int     `json:"suggest"`
	UnitCost  int     `json:"unitCost,omitempty"`
	Supplier  string  `json:"supplier"`
	State     string  `json:"state"`
	Waiting   int     `json:"waiting"` // customers to tell when it is back in stock
}

// reorderList is what to buy next: variants that sell and will run out within
// two weeks at the last 30 days' pace, or are already at their alert level
// and sold in the last 90 days or have customers waiting. The suggested quantity covers 30 days of
// sales (at least back above the alert level). Variants at their alert level
// that have not sold in 90 days are counted, not listed: reordering them
// would tie up money.
func (a *Handler) reorderList(c *gin.Context) {
	ctx := c.Request.Context()
	now := time.Now().UTC()
	sold := func(days int) (map[bson.ObjectID]int, error) {
		cur, err := a.collection("orders").Aggregate(ctx, mongo.Pipeline{
			{{Key: "$match", Value: bson.M{"status": bson.M{"$ne": "cancelled"}, "createdAt": bson.M{"$gte": now.AddDate(0, 0, -days)}}}},
			{{Key: "$unwind", Value: "$items"}},
			{{Key: "$group", Value: bson.M{"_id": "$items.variant", "units": bson.M{"$sum": "$items.quantity"}}}},
		})
		if err != nil {
			return nil, err
		}
		var rows []struct {
			ID    bson.ObjectID `bson:"_id"`
			Units int           `bson:"units"`
		}
		if err := cur.All(ctx, &rows); err != nil {
			return nil, err
		}
		out := map[bson.ObjectID]int{}
		for _, r := range rows {
			out[r.ID] = r.Units
		}
		return out, nil
	}
	var sold30, sold90, waiting map[bson.ObjectID]int
	var deliveries []delivery
	var products []Product
	err := httpx.Together(
		func() (err error) { sold30, err = sold(30); return },
		func() (err error) { sold90, err = sold(90); return },
		func() (err error) { waiting, err = a.waitingCustomers(ctx); return },
		func() (err error) { products, err = a.stockProducts(ctx); return },
		func() error {
			cur, err := a.collection("stock_deliveries").Find(ctx, bson.M{"supplier": bson.M{"$ne": ""}}, options.Find().SetSort(bson.D{{Key: "receivedAt", Value: 1}}).SetProjection(bson.M{"supplier": 1, "lines.variant": 1}).SetLimit(5000))
			if err != nil {
				return err
			}
			return cur.All(ctx, &deliveries)
		},
	)
	if err != nil {
		internal(c, err)
		return
	}
	// The supplier each variant last came from.
	suppliers := map[bson.ObjectID]string{}
	for _, d := range deliveries {
		for _, line := range d.Lines {
			suppliers[line.Variant] = d.Supplier
		}
	}
	seesCosts := auth.SeesCosts(c)
	rows := []reorderRow{}
	notSelling, lowTotal := 0, 0
	for _, p := range products {
		if p.Status != "active" {
			continue
		}
		for _, v := range p.Variants {
			if !v.IsActive || v.IsOnRequest {
				continue
			}
			state := stockState(v)
			low := state == "low" || state == "out"
			if low {
				lowTotal++
			}
			rate := float64(sold30[v.ID]) / 30
			var daysLeft *int
			if rate > 0 {
				d := int(math.Floor(float64(v.Stock) / rate))
				daysLeft = &d
			}
			runningOut := daysLeft != nil && *daysLeft < 14
			if !runningOut && !(low && (sold90[v.ID] > 0 || waiting[v.ID] > 0)) {
				if low {
					notSelling++
				}
				continue
			}
			target := int(math.Ceil(rate * 30))
			if floor := v.LowStockThreshold + 1; target < floor {
				target = floor
			}
			target = max(target, waiting[v.ID])
			suggest := target - v.Stock
			if suggest < 1 {
				suggest = 1
			}
			label := variantLabel(v)
			image := ""
			if len(v.ImageKeys) > 0 {
				image = a.mediaURL(v.ImageKeys[0])
			}
			row := reorderRow{ProductID: p.ID.Hex(), VariantID: v.ID.Hex(), Name: p.Name, Label: label, Brand: p.Brand, SKU: v.SKU, ImageURL: image, Stock: v.Stock, Reserved: v.Reserved, Sold30: sold30[v.ID], PerWeek: math.Round(rate*7*10) / 10, DaysLeft: daysLeft, Suggest: suggest, Supplier: suppliers[v.ID], State: state, Waiting: waiting[v.ID]}
			if seesCosts {
				row.UnitCost = v.CostPrice
			}
			rows = append(rows, row)
		}
	}
	// Soonest to run out first; out of stock before anything still on the shelf.
	sort.SliceStable(rows, func(i, j int) bool {
		di, dj := 1<<30, 1<<30
		if rows[i].DaysLeft != nil {
			di = *rows[i].DaysLeft
		}
		if rows[j].DaysLeft != nil {
			dj = *rows[j].DaysLeft
		}
		if rows[i].Stock == 0 {
			di = -1
		}
		if rows[j].Stock == 0 {
			dj = -1
		}
		if di != dj {
			return di < dj
		}
		return rows[i].Sold30 > rows[j].Sold30
	})
	out := gin.H{"items": rows, "count": len(rows), "lowNotSelling": notSelling, "lowTotal": lowTotal}
	if seesCosts {
		cost := 0
		for _, r := range rows {
			cost += r.Suggest * r.UnitCost
		}
		out["estimatedCost"] = cost
	}
	success(c, http.StatusOK, out)
}
