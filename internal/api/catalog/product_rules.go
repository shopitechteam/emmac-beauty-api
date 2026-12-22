package catalog

import (
	"errors"
	"fmt"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"math"
	"strings"
	"time"
)

func deriveProduct(p bson.M) {
	raw, ok := p["variants"].([]any)
	if !ok {
		return
	}
	min, max, fallbackMin, fallbackMax := math.MaxInt, 0, math.MaxInt, 0
	inStock, onSale := false, false
	discount := 0
	var earliest, latest *time.Time
	openStart, openEnd := false, false
	for _, item := range raw {
		v, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if _, ok := v["_id"]; !ok {
			v["_id"] = bson.NewObjectID()
		}
		price := int(number(v["price"]))
		if price < fallbackMin {
			fallbackMin = price
		}
		if price > fallbackMax {
			fallbackMax = price
		}
		if _, ok := v["isActive"]; !ok {
			v["isActive"] = true
		}
		active := v["isActive"] == true
		if active && price < min {
			min = price
		}
		if active && price > max {
			max = price
		}
		if active && (number(v["stock"]) > 0 || v["isOnRequest"] == true) {
			inStock = true
		}
		compare := number(v["compareAtPrice"])
		if active && compare > float64(price) {
			onSale = true
			d := int(math.Round((compare - float64(price)) * 100 / compare))
			if d > discount {
				discount = d
			}
			if start, ok := v["saleStartsAt"].(time.Time); ok {
				if earliest == nil || start.Before(*earliest) {
					earliest = &start
				}
			} else {
				openStart = true
			}
			if end, ok := v["saleEndsAt"].(time.Time); ok {
				if latest == nil || end.After(*latest) {
					latest = &end
				}
			} else {
				openEnd = true
			}
		}
		if _, ok := v["lowStockThreshold"]; !ok {
			v["lowStockThreshold"] = 5
		}
	}
	if min == math.MaxInt {
		min, max = fallbackMin, fallbackMax
	}
	if min == math.MaxInt {
		min = 0
	}
	p["minPrice"] = min
	p["maxPrice"] = max
	p["inStock"] = inStock
	p["isOnSale"] = onSale
	p["maxDiscountPercent"] = discount
	if onSale {
		if openStart {
			p["saleStartsAt"] = nil
		} else {
			p["saleStartsAt"] = earliest
		}
		if openEnd {
			p["saleEndsAt"] = nil
		} else {
			p["saleEndsAt"] = latest
		}
	} else {
		p["saleStartsAt"] = nil
		p["saleEndsAt"] = nil
	}
}
func number(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int32:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}

func objectIDField(row bson.M, key string) error {
	value, ok := row[key]
	if !ok || value == nil || value == "" {
		return nil
	}
	s, ok := value.(string)
	if !ok {
		return fmt.Errorf("%s must be an id", key)
	}
	id, err := bson.ObjectIDFromHex(s)
	if err != nil {
		return fmt.Errorf("invalid %s", key)
	}
	row[key] = id
	return nil
}
func (a *Handler) checkKey(c *gin.Context, key string, video bool) error {
	if key == "" {
		return nil
	}
	if !service.NewStorage(a.cfg).Uploaded(c.Request.Context(), key, video) {
		return errors.New("image or video was not uploaded, or has an invalid type or size")
	}
	return nil
}
func (a *Handler) prepareProduct(c *gin.Context, row bson.M) error {
	if value, ok := row["categoryId"]; ok {
		row["category"] = value
		delete(row, "categoryId")
	}
	if err := objectIDField(row, "category"); err != nil {
		return err
	}
	if id, ok := row["category"].(bson.ObjectID); ok {
		n, err := a.collection("categories").CountDocuments(c.Request.Context(), bson.M{"_id": id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("Category does not exist")
		}
	}
	if brand, ok := row["brand"].(string); ok {
		row["brandSlug"] = slug(brand)
	}
	if raw, ok := row["variants"]; ok {
		variants, ok := raw.([]any)
		if !ok || len(variants) == 0 {
			return errors.New("at least one variant is required")
		}
		autoCodes := 0
		for _, item := range variants {
			if v, ok := item.(map[string]any); ok && stringValue(v["barcode"]) == "auto" {
				autoCodes++
			}
		}
		var codes []string
		if autoCodes > 0 {
			var err error
			if codes, err = a.nextShopBarcodes(c.Request.Context(), autoCodes); err != nil {
				return err
			}
		}
		for _, item := range variants {
			v, ok := item.(map[string]any)
			if !ok {
				return errors.New("invalid variant")
			}
			// Quick add leaves the SKU to the system, and asks for a shop
			// barcode with "auto".
			if strings.TrimSpace(stringValue(v["sku"])) == "" {
				v["sku"] = autoSKU(stringValue(row["name"]))
			}
			if stringValue(v["barcode"]) == "auto" {
				v["barcode"], codes = codes[0], codes[1:]
			}
			if stringValue(v["sku"]) == "" || v["price"] == nil || number(v["price"]) < 0 || number(v["price"]) != math.Trunc(number(v["price"])) || number(v["stock"]) < 0 {
				return errors.New("variant needs SKU, whole-shilling price, and nonnegative stock")
			}
			v["sku"] = strings.ToUpper(strings.TrimSpace(stringValue(v["sku"])))
			if compare, ok := v["compareAtPrice"]; ok && compare != nil && number(compare) <= number(v["price"]) {
				return errors.New("compareAtPrice must exceed price")
			}
			// The buying price; 0 or left out means not recorded yet.
			if cost, ok := v["costPrice"]; ok && cost != nil {
				switch cost.(type) {
				case float64, int, int32, int64:
				default:
					return errors.New("costPrice must be a whole number of shillings, 0 or more")
				}
				if number(cost) < 0 || number(cost) != math.Trunc(number(cost)) {
					return errors.New("costPrice must be a whole number of shillings, 0 or more")
				}
			}
			if code, ok := v["barcode"]; ok && code != nil {
				s, isString := code.(string)
				if !isString || len(strings.TrimSpace(s)) > 64 {
					return errors.New("barcode must be text of at most 64 characters")
				}
				v["barcode"] = strings.TrimSpace(s)
			}
			for _, field := range []string{"saleStartsAt", "saleEndsAt"} {
				if value, ok := v[field].(string); ok && value != "" {
					parsed, err := time.Parse(time.RFC3339, value)
					if err != nil {
						return fmt.Errorf("invalid %s", field)
					}
					v[field] = parsed
				}
			}
			if v["videoPosterKey"] != "" && v["videoPosterKey"] != nil && stringValue(v["videoKey"]) == "" {
				return errors.New("videoPosterKey needs videoKey")
			}
			if keys, ok := v["imageKeys"].([]any); ok {
				for _, key := range keys {
					s, ok := key.(string)
					if !ok {
						return errors.New("invalid image key")
					}
					if err := a.checkKey(c, s, false); err != nil {
						return err
					}
				}
			}
			for _, field := range []string{"videoKey", "videoPosterKey"} {
				if s := stringValue(v[field]); s != "" {
					if err := a.checkKey(c, s, field == "videoKey"); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// keepUnsentFields makes a product save a merge, not a replacement: a field an
// existing variant has stored but the client did not send keeps its stored
// value. Without it, an editor that resends variants to change a price would
// drop their photos, video and sale window. Sending a field as null clears it.
func keepUnsentFields(stored []bson.M, raw []any) {
	byID := map[bson.ObjectID]bson.M{}
	for _, v := range stored {
		if id, ok := v["_id"].(bson.ObjectID); ok {
			byID[id] = v
		}
	}
	for _, item := range raw {
		v, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := v["_id"].(bson.ObjectID)
		if previous, found := byID[id]; found {
			for key, value := range previous {
				if _, sent := v[key]; !sent {
					v[key] = value
				}
			}
		}
		for key, value := range v {
			if value == nil {
				delete(v, key)
			}
		}
		// A kept compare-at price that no longer exceeds a raised price would
		// advertise a negative discount.
		if compare, ok := v["compareAtPrice"]; ok && number(compare) <= number(v["price"]) {
			delete(v, "compareAtPrice")
		}
	}
}

// autoSKU makes a SKU from the product name's initials and a random tail,
// e.g. "SBB-4F9C2A" for Shea Beard Balm.
func autoSKU(name string) string {
	initials := ""
	for _, word := range strings.Fields(name) {
		r := []rune(strings.ToUpper(word))[0]
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			initials += string(r)
		}
		if len(initials) == 4 {
			break
		}
	}
	if initials == "" {
		initials = "EM"
	}
	return initials + "-" + strings.ToUpper(bson.NewObjectID().Hex()[18:])
}
