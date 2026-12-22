package cart

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/catalog"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"time"
)

func (a *Handler) FindCart(c *gin.Context, create bool) (*Cart, error) {
	filter := bson.M{}
	u := currentUser(c)
	if u.ID != bson.NilObjectID {
		filter["user"] = u.ID
	} else if token := c.GetHeader("X-Cart-Token"); token != "" {
		filter["token"] = token
	} else if !create {
		return nil, nil
	}
	if len(filter) > 0 {
		var doc Cart
		err := a.collection("carts").FindOne(c.Request.Context(), filter).Decode(&doc)
		if err == nil {
			return &doc, nil
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, err
		}
	}
	if !create {
		return nil, nil
	}
	now := time.Now().UTC()
	doc := Cart{ID: bson.NewObjectID(), Items: []CartItem{}, CreatedAt: now, UpdatedAt: now}
	row := bson.M{"_id": doc.ID, "items": bson.A{}, "createdAt": now, "updatedAt": now}
	if u.ID != bson.NilObjectID {
		doc.User = u.ID
		row["user"] = u.ID
	} else {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		doc.Token = hex.EncodeToString(b)
		expiry := now.Add(30 * 24 * time.Hour)
		doc.ExpiresAt = &expiry
		row["token"] = doc.Token
		row["expiresAt"] = expiry
	}
	_, err := a.collection("carts").InsertOne(c.Request.Context(), row)
	return &doc, err
}
func (a *Handler) SaveCart(c *gin.Context, doc *Cart) error {
	_, err := a.collection("carts").UpdateByID(c.Request.Context(), doc.ID, bson.M{"$set": bson.M{"items": doc.Items, "updatedAt": time.Now().UTC()}})
	return err
}
func (a *Handler) PricedCart(c *gin.Context, doc *Cart, optionID string) (gin.H, []gin.H, error) {
	if optionID == "" {
		optionID = "nyahururu"
	}
	option, ok := findOption(optionID)
	if !ok {
		option, _ = findOption("nyahururu")
		optionID = option.ID
	}
	lines := []gin.H{}
	subtotal, count := 0, 0
	checkoutable := false
	if doc != nil {
		checkoutable = len(doc.Items) > 0
		for _, item := range doc.Items {
			var p catalog.Product
			err := a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": item.Product}).Decode(&p)
			if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
				return nil, nil, err
			}
			var v *catalog.Variant
			if err == nil {
				for i := range p.Variants {
					if p.Variants[i].ID == item.Variant {
						v = &p.Variants[i]
						break
					}
				}
			}
			issues := []string{}
			if err != nil || p.Status != "active" {
				issues = append(issues, "product_unavailable")
			}
			if v == nil || v != nil && !v.IsActive {
				issues = append(issues, "variant_unavailable")
			}
			if v != nil && v.IsActive && !v.IsOnRequest {
				if v.Stock == 0 {
					issues = append(issues, "out_of_stock")
				} else if v.Stock < item.Quantity {
					issues = append(issues, "insufficient_stock")
				}
			}
			if len(issues) > 0 {
				checkoutable = false
			}
			line := gin.H{"id": item.ID.Hex(), "productId": item.Product.Hex(), "variantId": item.Variant.Hex(), "slug": p.Slug, "sku": "", "name": p.Name, "brand": p.Brand, "imageUrl": "", "attributes": []any{}, "unitPrice": 0, "quantity": item.Quantity, "lineTotal": 0, "availableStock": 0, "isOnRequest": false, "issues": issues}
			if v != nil {
				line["sku"] = v.SKU
				line["attributes"] = httpx.NonNil(v.Attributes)
				line["unitPrice"] = v.Price
				line["lineTotal"] = v.Price * item.Quantity
				line["availableStock"] = v.Stock
				line["isOnRequest"] = v.IsOnRequest
				if len(v.ImageKeys) > 0 {
					line["imageUrl"] = a.mediaURL(v.ImageKeys[0])
				}
				if v.CompareAtPrice > 0 {
					line["compareAtPrice"] = v.CompareAtPrice
				}
			}
			if p.Name == "" {
				line["name"] = "Unavailable product"
			}
			if !contains(issues, "product_unavailable") {
				subtotal += line["lineTotal"].(int)
				count += item.Quantity
			}
			lines = append(lines, line)
		}
	}
	fee := deliveryFee(subtotal, option)
	total := subtotal + fee
	out := gin.H{"id": "", "lines": lines, "totals": gin.H{"subtotal": subtotal, "discountTotal": 0, "deliveryFee": fee, "total": total, "vatIncluded": vatIncluded(total), "itemCount": count, "amountToFreeDelivery": max(0, freeDeliveryThreshold-subtotal)}, "deliveryOptionId": optionID, "isCheckoutable": checkoutable}
	if doc != nil {
		out["id"] = doc.ID.Hex()
		if doc.Token != "" {
			out["token"] = doc.Token
			c.Header("X-Cart-Token", doc.Token)
		}
	}
	return out, lines, nil
}
func contains(items []string, s string) bool {
	for _, x := range items {
		if x == s {
			return true
		}
	}
	return false
}
