package cart

import (
	"github.com/gin-gonic/gin"
)

func (a *Handler) Register(v *gin.RouterGroup) {
	v.GET("/delivery-options", func(c *gin.Context) {
		opts := []gin.H{}
		for _, o := range deliveryOptions {
			areas := o.Areas
			if areas == nil {
				areas = []string{}
			}
			opts = append(opts, gin.H{"id": o.ID, "label": o.Label, "description": o.Description, "price": o.Price, "eta": o.ETA, "isPickup": o.IsPickup, "freeFrom": o.FreeFrom, "minOrder": o.MinOrder, "areas": areas})
		}
		success(c, 200, gin.H{"options": opts, "freeDeliveryThreshold": freeDeliveryThreshold, "vatRate": 0.16})
	})
	g := v.Group("/cart", a.optionalAuth())
	g.GET("", a.getCart)
	g.POST("/items", a.addCartItem)
	g.PATCH("/items/:itemId", a.updateCartItem)
	g.DELETE("/items/:itemId", a.removeCartItem)
	g.DELETE("", a.clearCart)
	g.POST("/merge", a.requireAuth(), a.mergeCart)
}
func (a *Handler) optionalAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("Authorization") != "" {
			a.requireAuth()(c)
		}
		if !c.IsAborted() {
			c.Next()
		}
	}
}
