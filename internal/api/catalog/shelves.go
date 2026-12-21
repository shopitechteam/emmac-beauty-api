package catalog

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// A shelf (stored in "collections") is a named row of products on the shop.
//
// An automatic shelf picks products by one rule from a closed set, so every
// rule maps to a query on fields the products already carry. A manual shelf
// shows a hand-picked, ordered member list. Both can have pinned products,
// which come first; pinned products are excluded from the rule query rather
// than de-duplicated afterwards, so pinning never shortens the shelf.
//
// Pinned and member entries are {product, position}, the format the earlier
// Node API stored, so existing shelves read as they are.
type shelfMember struct {
	Product  bson.ObjectID `bson:"product"`
	Position int           `bson:"position"`
}

type shelf struct {
	ID             bson.ObjectID `bson:"_id"`
	Name           string        `bson:"name"`
	Slug           string        `bson:"slug"`
	Subtitle       string        `bson:"subtitle"`
	Type           string        `bson:"type"` // automatic | manual
	Rule           *string       `bson:"rule"`
	RuleWindowDays *int          `bson:"ruleWindowDays"`
	Pinned         []shelfMember `bson:"pinned"`
	Members        []shelfMember `bson:"members"`
	Limit          int           `bson:"limit"`
	IsActive       bool          `bson:"isActive"`
	Position       int           `bson:"position"`
	CreatedAt      time.Time     `bson:"createdAt"`
	UpdatedAt      time.Time     `bson:"updatedAt"`
}

func (s shelf) rule() string {
	if s.Rule == nil {
		return ""
	}
	return *s.Rule
}

func (s shelf) windowDays() int {
	if s.RuleWindowDays == nil {
		return 0
	}
	return *s.RuleWindowDays
}

// ordered returns the product ids in position order.
func ordered(members []shelfMember) []bson.ObjectID {
	sorted := append([]shelfMember(nil), members...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Position < sorted[j].Position })
	ids := make([]bson.ObjectID, 0, len(sorted))
	for _, m := range sorted {
		ids = append(ids, m.Product)
	}
	return ids
}

// defaultShelves exist in every shop. They are created on first read, so a
// new database needs no seed step before the admin can pin to them.
// The slugs match the shelves the earlier API seeded, so an existing database
// keeps its shelves and pins.
var defaultShelves = []struct {
	Name, Slug, Subtitle, Rule string
	WindowDays                 int
}{
	{"New arrivals", "new-arrivals", "Just landed on our shelves", "newest", 0},
	{"Bestsellers", "bestsellers", "What Nyahururu keeps coming back for", "best_selling", 0},
	{"On sale now", "on-sale", "Good prices, while they last", "on_sale", 0},
	{"Trending this week", "trending", "Most ordered in the last 7 days", "trending", 7},
}

func (a *Handler) ensureShelves(ctx context.Context) error {
	// Once per process: the upserts are idempotent, but the home page should
	// not pay four writes per request to learn that nothing changed.
	if a.shelvesReady.Load() {
		return nil
	}
	now := time.Now().UTC()
	for i, s := range defaultShelves {
		var window any
		if s.WindowDays > 0 {
			window = s.WindowDays
		}
		insert := bson.M{"_id": bson.NewObjectID(), "name": s.Name, "subtitle": s.Subtitle, "type": "automatic", "rule": s.Rule, "ruleWindowDays": window, "pinned": bson.A{}, "members": bson.A{}, "limit": 12, "isActive": true, "position": i, "createdAt": now, "updatedAt": now}
		_, err := a.collection("collections").UpdateOne(ctx, bson.M{"slug": s.Slug}, bson.M{"$setOnInsert": insert}, options.UpdateOne().SetUpsert(true))
		if err != nil && !mongo.IsDuplicateKeyError(err) {
			return err
		}
	}
	a.shelvesReady.Store(true)
	return nil
}

func (a *Handler) shelves(ctx context.Context, filter bson.M) ([]shelf, error) {
	if err := a.ensureShelves(ctx); err != nil {
		return nil, err
	}
	cur, err := a.collection("collections").Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "position", Value: 1}, {Key: "name", Value: 1}}))
	if err != nil {
		return nil, err
	}
	out := []shelf{}
	err = cur.All(ctx, &out)
	return out, err
}

func (s shelf) admin() gin.H {
	out := gin.H{"id": s.ID.Hex(), "name": s.Name, "slug": s.Slug, "subtitle": s.Subtitle, "type": s.Type, "isActive": s.IsActive, "position": s.Position, "limit": s.Limit, "pinnedCount": len(s.Pinned), "memberCount": len(s.Members)}
	if s.Type == "automatic" {
		out["rule"] = s.rule()
		if s.windowDays() > 0 {
			out["ruleWindowDays"] = s.windowDays()
		}
	}
	return out
}

// products resolves a shelf to its cards: pinned first, in pin order, then the
// rule (or the manual member list) fills the rest up to the shelf's limit.
func (a *Handler) shelfProducts(ctx context.Context, s shelf, limit int) ([]gin.H, error) {
	if limit <= 0 {
		limit = s.Limit
	}
	if limit <= 0 {
		limit = 12
	}
	cards := []gin.H{}
	seen := map[bson.ObjectID]bool{}
	appendOrdered := func(ids []bson.ObjectID) error {
		if len(ids) == 0 || len(cards) >= limit {
			return nil
		}
		cur, err := a.collection("products").Find(ctx, bson.M{"_id": bson.M{"$in": ids}, "status": "active"})
		if err != nil {
			return err
		}
		var found []Product
		if err = cur.All(ctx, &found); err != nil {
			return err
		}
		byID := map[bson.ObjectID]Product{}
		for _, p := range found {
			byID[p.ID] = p
		}
		for _, id := range ids {
			if p, ok := byID[id]; ok && !seen[id] && len(cards) < limit {
				seen[id] = true
				cards = append(cards, a.productCard(p))
			}
		}
		return nil
	}
	if err := appendOrdered(ordered(s.Pinned)); err != nil {
		return nil, err
	}
	if s.Type == "manual" {
		return cards, appendOrdered(ordered(s.Members))
	}
	remaining := limit - len(cards)
	if remaining <= 0 {
		return cards, nil
	}
	exclude := bson.A{}
	for id := range seen {
		exclude = append(exclude, id)
	}
	filter := bson.M{"status": "active", "_id": bson.M{"$nin": exclude}}
	sort := bson.D{{Key: "publishedAt", Value: -1}, {Key: "createdAt", Value: -1}}
	now := time.Now().UTC()
	switch s.rule() {
	case "newest":
	case "best_selling":
		filter["stats.unitsSold"] = bson.M{"$gt": 0}
		sort = bson.D{{Key: "stats.unitsSold", Value: -1}, {Key: "ratingAverage", Value: -1}}
	case "on_sale":
		// The stored sale window keeps scheduled promotions off the shelf until
		// they start and takes them off when they end, with no job rewriting rows.
		filter["isOnSale"] = true
		filter["$and"] = bson.A{
			bson.M{"$or": bson.A{bson.M{"saleStartsAt": nil}, bson.M{"saleStartsAt": bson.M{"$lte": now}}}},
			bson.M{"$or": bson.A{bson.M{"saleEndsAt": nil}, bson.M{"saleEndsAt": bson.M{"$gte": now}}}},
		}
		sort = bson.D{{Key: "maxDiscountPercent", Value: -1}, {Key: "publishedAt", Value: -1}}
	case "top_rated":
		filter["reviewCount"] = bson.M{"$gt": 0}
		sort = bson.D{{Key: "ratingAverage", Value: -1}, {Key: "reviewCount", Value: -1}}
	case "featured":
		filter["isFeatured"] = true
		sort = bson.D{{Key: "updatedAt", Value: -1}}
	case "trending":
		ids, err := a.trendingIDs(ctx, s.windowDays(), exclude, remaining)
		if err != nil {
			return nil, err
		}
		return cards, appendOrdered(ids)
	default:
		return cards, nil
	}
	cur, err := a.collection("products").Find(ctx, filter, options.Find().SetSort(sort).SetLimit(int64(remaining)))
	if err != nil {
		return nil, err
	}
	var found []Product
	if err = cur.All(ctx, &found); err != nil {
		return nil, err
	}
	for _, p := range found {
		cards = append(cards, a.productCard(p))
	}
	return cards, nil
}

// trendingIDs ranks products by units ordered in the window, from the orders
// themselves: a lifetime counter cannot say what is selling this week.
func (a *Handler) trendingIDs(ctx context.Context, days int, exclude bson.A, limit int) ([]bson.ObjectID, error) {
	if days <= 0 {
		days = 7
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	cur, err := a.collection("orders").Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"createdAt": bson.M{"$gte": since}, "status": bson.M{"$ne": "cancelled"}}}},
		{{Key: "$unwind", Value: "$items"}},
		{{Key: "$match", Value: bson.M{"items.product": bson.M{"$nin": exclude}}}},
		{{Key: "$group", Value: bson.M{"_id": "$items.product", "units": bson.M{"$sum": "$items.quantity"}}}},
		{{Key: "$sort", Value: bson.D{{Key: "units", Value: -1}, {Key: "_id", Value: 1}}}},
		{{Key: "$limit", Value: limit * 2}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	ids := make([]bson.ObjectID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids, nil
}

func shelfLimit(c *gin.Context) (int, bool) {
	raw := c.Query("limit")
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 48 {
		bad(c, "limit must be from 1 to 48")
		return 0, false
	}
	return n, true
}

// homeShelves returns every active shelf with its products, for the home page.
func (a *Handler) homeShelves(c *gin.Context) {
	limit, ok := shelfLimit(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	list, err := a.shelves(ctx, bson.M{"isActive": true})
	if err != nil {
		internal(c, err)
		return
	}
	out := []gin.H{}
	for _, s := range list {
		products, err := a.shelfProducts(ctx, s, limit)
		if err != nil {
			internal(c, err)
			return
		}
		if len(products) == 0 {
			continue
		}
		out = append(out, gin.H{"id": s.ID.Hex(), "name": s.Name, "slug": s.Slug, "subtitle": s.Subtitle, "products": products})
	}
	success(c, 200, out)
}

func (a *Handler) shelfBySlug(c *gin.Context) {
	limit, ok := shelfLimit(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	list, err := a.shelves(ctx, bson.M{"slug": c.Param("slug"), "isActive": true})
	if err != nil {
		internal(c, err)
		return
	}
	if len(list) == 0 {
		notFound(c, "Collection")
		return
	}
	products, err := a.shelfProducts(ctx, list[0], limit)
	if err != nil {
		internal(c, err)
		return
	}
	s := list[0]
	success(c, 200, gin.H{"id": s.ID.Hex(), "name": s.Name, "slug": s.Slug, "subtitle": s.Subtitle, "products": products})
}

func (a *Handler) listShelves(c *gin.Context) {
	list, err := a.shelves(c.Request.Context(), bson.M{})
	if err != nil {
		internal(c, err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, s := range list {
		out = append(out, s.admin())
	}
	success(c, 200, out)
}

// updateShelf edits a shelf's wording, visibility, order and size. The rule
// and type are fixed: changing what a shelf means is a new shelf.
func (a *Handler) updateShelf(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		Name     *string `json:"name"`
		Subtitle *string `json:"subtitle"`
		IsActive *bool   `json:"isActive"`
		Position *int    `json:"position"`
		Limit    *int    `json:"limit"`
	}
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "Invalid shelf")
		return
	}
	set := bson.M{"updatedAt": time.Now().UTC()}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 60 {
			bad(c, "Name must be 1 to 60 characters")
			return
		}
		set["name"] = name
	}
	if in.Subtitle != nil {
		set["subtitle"] = strings.TrimSpace(*in.Subtitle)
	}
	if in.IsActive != nil {
		set["isActive"] = *in.IsActive
	}
	if in.Position != nil {
		set["position"] = *in.Position
	}
	if in.Limit != nil {
		if *in.Limit < 1 || *in.Limit > 48 {
			bad(c, "limit must be from 1 to 48")
			return
		}
		set["limit"] = *in.Limit
	}
	var s shelf
	err := a.collection("collections").FindOneAndUpdate(c.Request.Context(), bson.M{"_id": id}, bson.M{"$set": set}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&s)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Collection")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, s.admin())
}

// productPins answers "which shelves is this product pinned to" in one call.
func (a *Handler) productPins(c *gin.Context) {
	pid, err := bson.ObjectIDFromHex(c.Param("productId"))
	if err != nil {
		bad(c, "Invalid productId")
		return
	}
	cur, err := a.collection("collections").Find(c.Request.Context(), bson.M{"pinned.product": pid}, options.Find().SetProjection(bson.M{"_id": 1}))
	if err != nil {
		internal(c, err)
		return
	}
	var rows []struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err = cur.All(c.Request.Context(), &rows); err != nil {
		internal(c, err)
		return
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID.Hex())
	}
	success(c, 200, gin.H{"productId": pid.Hex(), "collectionIds": ids})
}

func (a *Handler) pinProduct(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in struct {
		ProductID string `json:"productId"`
	}
	if c.ShouldBindJSON(&in) != nil {
		bad(c, "productId is required")
		return
	}
	pid, err := bson.ObjectIDFromHex(in.ProductID)
	if err != nil {
		bad(c, "Invalid productId")
		return
	}
	ctx := c.Request.Context()
	n, err := a.collection("products").CountDocuments(ctx, bson.M{"_id": pid})
	if err != nil {
		internal(c, err)
		return
	}
	if n == 0 {
		notFound(c, "Product")
		return
	}
	var current shelf
	err = a.collection("collections").FindOne(ctx, bson.M{"_id": id}).Decode(&current)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Collection")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	next := 0
	for _, m := range current.Pinned {
		if m.Position >= next {
			next = m.Position + 1
		}
	}
	// Appends once, after the last pin: pinning twice keeps the product's place.
	_, err = a.collection("collections").UpdateOne(ctx, bson.M{"_id": id, "pinned.product": bson.M{"$ne": pid}}, bson.M{"$push": bson.M{"pinned": shelfMember{Product: pid, Position: next}}, "$set": bson.M{"updatedAt": time.Now().UTC()}})
	if err != nil {
		internal(c, err)
		return
	}
	a.respondShelf(c, id)
}

func (a *Handler) unpinProduct(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	pid, err := bson.ObjectIDFromHex(c.Param("productId"))
	if err != nil {
		bad(c, "Invalid productId")
		return
	}
	_, err = a.collection("collections").UpdateByID(c.Request.Context(), id, bson.M{"$pull": bson.M{"pinned": bson.M{"product": pid}}, "$set": bson.M{"updatedAt": time.Now().UTC()}})
	if err != nil {
		internal(c, err)
		return
	}
	a.respondShelf(c, id)
}

func (a *Handler) respondShelf(c *gin.Context, id bson.ObjectID) {
	var s shelf
	err := a.collection("collections").FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&s)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Collection")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, s.admin())
}
