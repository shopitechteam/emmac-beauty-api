package cart

import (
	"errors"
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
	found := false
	for _, v := range p.Variants {
		if v.ID == vid && v.IsActive {
			found = true
			break
		}
	}
	if !found {
		notFound(c, "Variant")
		return
	}
	doc, err := a.FindCart(c, true)
	if err != nil {
		internal(c, err)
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
	found := false
	for i := range doc.Items {
		if doc.Items[i].ID == id {
			doc.Items[i].Quantity = in.Quantity
			found = true
			break
		}
	}
	if !found {
		notFound(c, "Cart item")
		return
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
