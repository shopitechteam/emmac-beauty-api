package cart

import (
	"errors"
	"fmt"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/catalog"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"net/http"
	"time"
)

func (a *Handler) getCart(c *gin.Context) {
	doc, err := a.FindCart(c, false)
	if err != nil {
		internal(c, err)
		return
	}
	out, _, err := a.PricedCart(c, doc, c.Query("deliveryOptionId"))
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, out)
}
func (a *Handler) addCartItem(c *gin.Context) {
	var in struct {
		ProductID string `json:"productId"`
		VariantID string `json:"variantId"`
		Quantity  int    `json:"quantity"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Quantity < 1 || in.Quantity > 99 {
		bad(c, "Invalid cart item")
		return
	}
	pid, e1 := bson.ObjectIDFromHex(in.ProductID)
	vid, e2 := bson.ObjectIDFromHex(in.VariantID)
	if e1 != nil || e2 != nil {
		bad(c, "Invalid product or variant")
		return
	}
	var p catalog.Product
	err := a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": pid, "status": "active"}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Product")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	var variant *catalog.Variant
	for i := range p.Variants {
		if p.Variants[i].ID == vid && p.Variants[i].IsActive {
			variant = &p.Variants[i]
			break
		}
	}
	if variant == nil {
		notFound(c, "Variant")
		return
	}
	doc, err := a.FindCart(c, true)
	if err != nil {
		internal(c, err)
		return
	}
	inBag := 0
	for _, item := range doc.Items {
		if item.Product == pid && item.Variant == vid {
			inBag = item.Quantity
		}
	}
	if reason := stockLimit(*variant, min(99, inBag+in.Quantity), inBag); reason != "" {
		failure(c, http.StatusConflict, "INSUFFICIENT_STOCK", reason)
		return
	}
	matched := false
	for i := range doc.Items {
		if doc.Items[i].Product == pid && doc.Items[i].Variant == vid {
			doc.Items[i].Quantity = min(99, doc.Items[i].Quantity+in.Quantity)
			matched = true
			break
		}
	}
	if !matched {
		doc.Items = append(doc.Items, CartItem{ID: bson.NewObjectID(), Product: pid, Variant: vid, Quantity: in.Quantity, AddedAt: time.Now().UTC()})
	}
	if err = a.SaveCart(c, doc); err != nil {
		internal(c, err)
		return
	}
	out, _, err := a.PricedCart(c, doc, "")
	if err != nil {
		internal(c, err)
		return
	}
	success(c, http.StatusCreated, out)
}
func (a *Handler) updateCartItem(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("itemId"))
	if err != nil {
		bad(c, "Invalid itemId")
		return
	}
	var in struct {
		Quantity int `json:"quantity"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Quantity < 1 || in.Quantity > 99 {
		bad(c, "Invalid quantity")
		return
	}
	doc, err := a.FindCart(c, false)
	if err != nil {
		internal(c, err)
		return
	}
	if doc == nil {
		notFound(c, "Cart item")
		return
	}
	index := -1
	for i := range doc.Items {
		if doc.Items[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		notFound(c, "Cart item")
		return
	}
	// Lowering a quantity is always allowed, even above what is left in stock.
	if item := doc.Items[index]; in.Quantity > item.Quantity {
		var p catalog.Product
		err := a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": item.Product}).Decode(&p)
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			internal(c, err)
			return
		}
		for _, v := range p.Variants {
			if v.ID == item.Variant {
				if reason := stockLimit(v, in.Quantity, item.Quantity); reason != "" {
					failure(c, http.StatusConflict, "INSUFFICIENT_STOCK", reason)
					return
				}
			}
		}
	}
	doc.Items[index].Quantity = in.Quantity
	if err = a.SaveCart(c, doc); err != nil {
		internal(c, err)
		return
	}
	out, _, err := a.PricedCart(c, doc, "")
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, out)
}
func (a *Handler) removeCartItem(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("itemId"))
	if err != nil {
		bad(c, "Invalid itemId")
		return
	}
	doc, err := a.FindCart(c, false)
	if err != nil {
		internal(c, err)
		return
	}
	if doc == nil {
		notFound(c, "Cart item")
		return
	}
	items := []CartItem{}
	for _, item := range doc.Items {
		if item.ID != id {
			items = append(items, item)
		}
	}
	if len(items) == len(doc.Items) {
		notFound(c, "Cart item")
		return
	}
	doc.Items = items
	if err = a.SaveCart(c, doc); err != nil {
		internal(c, err)
		return
	}
	out, _, err := a.PricedCart(c, doc, "")
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, out)
}
func (a *Handler) clearCart(c *gin.Context) {
	doc, err := a.FindCart(c, false)
	if err != nil {
		internal(c, err)
		return
	}
	if doc != nil {
		doc.Items = []CartItem{}
		if err = a.SaveCart(c, doc); err != nil {
			internal(c, err)
			return
		}
	}
	out, _, err := a.PricedCart(c, doc, "")
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, out)
}
func (a *Handler) mergeCart(c *gin.Context) {
	token := c.GetHeader("X-Cart-Token")
	if token == "" {
		a.getCart(c)
		return
	}
	var guest Cart
	err := a.collection("carts").FindOne(c.Request.Context(), bson.M{"token": token}).Decode(&guest)
	if errors.Is(err, mongo.ErrNoDocuments) {
		a.getCart(c)
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	doc, err := a.FindCart(c, true)
	if err != nil {
		internal(c, err)
		return
	}
	for _, item := range guest.Items {
		found := false
		for i := range doc.Items {
			if doc.Items[i].Product == item.Product && doc.Items[i].Variant == item.Variant {
				doc.Items[i].Quantity = min(99, doc.Items[i].Quantity+item.Quantity)
				found = true
				break
			}
		}
		if !found {
			doc.Items = append(doc.Items, item)
		}
	}
	if err = a.SaveCart(c, doc); err != nil {
		internal(c, err)
		return
	}
	_, _ = a.collection("carts").DeleteOne(c.Request.Context(), bson.M{"_id": guest.ID})
	out, _, err := a.PricedCart(c, doc, "")
	if err != nil {
		internal(c, err)
		return
	}
	success(c, 200, out)
}

// stockLimit says why qty of v cannot be in the bag, or "" if it can. The bag
// holds no stock: this only keeps shoppers from asking for more than is left.
func stockLimit(v catalog.Variant, qty, inBag int) string {
	if v.IsOnRequest || qty <= v.Stock {
		return ""
	}
	if v.Stock <= 0 {
		return "This item is sold out."
	}
	reason := fmt.Sprintf("Only %d left in stock.", v.Stock)
	if inBag > 0 {
		reason += fmt.Sprintf(" You already have %d in your bag.", inBag)
	}
	return reason
}
