package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Shop barcodes are EAN-13 codes in the in-store range: "2", an 11-digit
// number counted up from the highest shop code already used, and the check
// digit. Any till scanner reads them, and they never clash with a
// manufacturer's code.

func ean13Check(first12 string) int {
	sum := 0
	for i, r := range first12 {
		d := int(r - '0')
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return (10 - sum%10) % 10
}

func isShopBarcode(code string) bool {
	if len(code) != 13 || code[0] != '2' {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return ean13Check(code[:12]) == int(code[12]-'0')
}

// manufacturerGTIN returns the barcode when it is a GTIN that identifies the
// product worldwide, and "" otherwise. Search and shopping engines match
// products on it, so a wrong one is worse than none: the check digit must be
// right, and codes reserved for use inside one shop (ours included) or for
// coupons do not count.
func manufacturerGTIN(code string) string {
	switch len(code) {
	case 8, 12, 13, 14:
	default:
		return ""
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return ""
		}
	}
	full := strings.Repeat("0", 14-len(code)) + code
	sum := 0
	for i, r := range full[:13] {
		d := int(r - '0')
		if i%2 == 0 {
			d *= 3
		}
		sum += d
	}
	if (10-sum%10)%10 != int(full[13]-'0') {
		return ""
	}
	// GS1 prefixes of the 13-digit form: 02, 04 and 20-29 are for use inside a
	// shop, 05 and 98-99 are coupons. An 8-digit code starting 0 or 2 is in-store too.
	if len(code) == 8 {
		if code[0] == '0' || code[0] == '2' {
			return ""
		}
		return code
	}
	prefix := full[1:3]
	if prefix == "02" || prefix == "04" || prefix == "05" || prefix[0] == '2' || prefix >= "98" {
		return ""
	}
	return code
}

// nextShopBarcodes hands out n new shop barcodes.
func (a *Handler) nextShopBarcodes(ctx context.Context, n int) ([]string, error) {
	highest := int64(0)
	cur, err := a.collection("products").Find(ctx, bson.M{"variants.barcode": bson.M{"$regex": "^2[0-9]{12}$"}}, options.Find().SetProjection(bson.M{"variants.barcode": 1}))
	if err != nil {
		return nil, err
	}
	var rows []Product
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, p := range rows {
		for _, v := range p.Variants {
			if isShopBarcode(v.Barcode) {
				if seq, err := strconv.ParseInt(v.Barcode[1:12], 10, 64); err == nil && seq > highest {
					highest = seq
				}
			}
		}
	}
	counters := a.collection("counters")
	if _, err := counters.UpdateOne(ctx, bson.M{"_id": "shopBarcode"}, bson.M{"$max": bson.M{"seq": highest}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return nil, err
	}
	var counter struct {
		Seq int64 `bson:"seq"`
	}
	if err := counters.FindOneAndUpdate(ctx, bson.M{"_id": "shopBarcode"}, bson.M{"$inc": bson.M{"seq": n}}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&counter); err != nil {
		return nil, err
	}
	codes := make([]string, 0, n)
	for seq := counter.Seq - int64(n) + 1; seq <= counter.Seq; seq++ {
		body := fmt.Sprintf("2%011d", seq)
		codes = append(codes, body+strconv.Itoa(ean13Check(body)))
	}
	return codes, nil
}

// assignBarcodes gives a shop barcode to each listed variant that has none,
// or with missing=true to every live variant without one. Variants that
// already have a code keep it.
func (a *Handler) assignBarcodes(c *gin.Context) {
	var in struct {
		VariantIDs []string `json:"variantIds"`
		Missing    bool     `json:"missing"`
	}
	if c.ShouldBindJSON(&in) != nil || (!in.Missing && (len(in.VariantIDs) == 0 || len(in.VariantIDs) > 1000)) {
		bad(c, "Send variantIds (up to 1000), or missing: true")
		return
	}
	wanted := map[bson.ObjectID]bool{}
	for _, raw := range in.VariantIDs {
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			bad(c, "Invalid variant id")
			return
		}
		wanted[id] = true
	}
	ctx := c.Request.Context()
	filter := bson.M{"status": bson.M{"$ne": "archived"}}
	if !in.Missing {
		ids := bson.A{}
		for id := range wanted {
			ids = append(ids, id)
		}
		filter["variants._id"] = bson.M{"$in": ids}
	}
	cur, err := a.collection("products").Find(ctx, filter, options.Find().SetProjection(bson.M{"variants._id": 1, "variants.barcode": 1, "variants.isActive": 1}))
	if err != nil {
		internal(c, err)
		return
	}
	var products []Product
	if err := cur.All(ctx, &products); err != nil {
		internal(c, err)
		return
	}
	type target struct{ product, variant bson.ObjectID }
	targets := []target{}
	for _, p := range products {
		for _, v := range p.Variants {
			if strings.TrimSpace(v.Barcode) != "" || (in.Missing && !v.IsActive) || (!in.Missing && !wanted[v.ID]) {
				continue
			}
			targets = append(targets, target{p.ID, v.ID})
		}
	}
	assigned := []gin.H{}
	if len(targets) > 0 {
		codes, err := a.nextShopBarcodes(ctx, len(targets))
		if err != nil {
			internal(c, err)
			return
		}
		for i, t := range targets {
			// Only a variant still without a code gets one.
			res, err := a.collection("products").UpdateOne(ctx, bson.M{"_id": t.product}, bson.M{"$set": bson.M{"variants.$[v].barcode": codes[i], "updatedAt": time.Now().UTC()}}, options.UpdateOne().SetArrayFilters([]any{bson.M{"v._id": t.variant, "v.barcode": bson.M{"$in": bson.A{"", nil}}}}))
			if err != nil {
				internal(c, err)
				return
			}
			if res.ModifiedCount > 0 {
				assigned = append(assigned, gin.H{"productId": t.product.Hex(), "variantId": t.variant.Hex(), "barcode": codes[i]})
			}
		}
	}
	success(c, http.StatusOK, gin.H{"assigned": assigned, "count": len(assigned)})
}

// copyProduct starts a new product from an existing one, for another shade
// or size sold as its own product: same details, photos, department and
// prices, as a draft with no stock, new SKUs and no barcodes. It opens in the
// editor to be named and checked before it goes on sale.
func (a *Handler) copyProduct(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var src bson.M
	err := a.collection("products").FindOne(ctx, bson.M{"_id": id}).Decode(&src)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Product")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	now := time.Now().UTC()
	newID := bson.NewObjectID()
	suffix := strings.ToLower(newID.Hex()[18:])
	for _, field := range []string{"stats", "ratingAverage", "reviewCount", "ratingBreakdown", "publishedAt", "isFeatured", "seedBatch", "restockedOrderLines"} {
		delete(src, field)
	}
	src["_id"] = newID
	src["name"] = stringValue(src["name"]) + " (copy)"
	src["slug"] = stringValue(src["slug"]) + "-copy-" + suffix
	src["status"] = "draft"
	src["inStock"] = false
	src["createdAt"], src["updatedAt"] = now, now
	variants, _ := src["variants"].(bson.A)
	for i, raw := range variants {
		v, ok := raw.(bson.M)
		if d, isD := raw.(bson.D); isD {
			v, ok = bson.M{}, true
			for _, e := range d {
				v[e.Key] = e.Value
			}
		}
		if !ok {
			failure(c, 409, "CONFLICT", "Could not read this product's variants to copy them")
			return
		}
		v["_id"] = bson.NewObjectID()
		v["sku"] = strings.ToUpper(stringValue(v["sku"]) + "-" + suffix + strconv.Itoa(i))
		v["stock"], v["reserved"], v["barcode"] = 0, 0, ""
		delete(v, "nextExpiryDate")
		variants[i] = v
	}
	if _, err := a.collection("products").InsertOne(ctx, src); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			failure(c, 409, "CONFLICT", "Could not copy this product; try again")
			return
		}
		internal(c, err)
		return
	}
	c.Params = gin.Params{{Key: "id", Value: newID.Hex()}}
	a.getProductByID(c)
}
