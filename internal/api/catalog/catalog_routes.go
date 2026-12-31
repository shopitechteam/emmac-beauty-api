package catalog

import (
	"github.com/gin-gonic/gin"
)

func (a *Handler) Register(v *gin.RouterGroup) {
	v.GET("/products", a.listProducts(false))
	v.GET("/products/facets", a.productFacets)
	v.GET("/products/:slug", a.getProductBySlug)
	v.GET("/categories", a.listCategories)
	v.GET("/categories/tree", a.categoryTree(false))
	v.GET("/categories/:slug", a.categoryDetail)
	v.GET("/brands", a.listSimple("brands", false))
	v.GET("/brands/:slug", a.getSimpleBySlug("brands", false))
	// Attendants work the stock: the till's product list, receiving, counting
	// and correcting stock, labels and the reorder list. Creating and editing
	// products, prices and the website stay with the owner.
	staff := v.Group("/admin", a.requireAuth(), a.staffOnly())
	staff.GET("/inventory", a.inventoryReport)
	staff.POST("/products/:id/stock", a.adjustStock)
	staff.PUT("/products/:id/variants/:variantId/expiry", a.setStockExpiry)
	staff.GET("/products/:id/stock-movements", a.listStockMovements)
	staff.GET("/stock/deliveries", a.listDeliveries)
	staff.POST("/stock/deliveries", a.receiveDelivery)
	staff.GET("/stock/counts", a.listCounts)
	staff.POST("/stock/counts", a.countStock)
	staff.GET("/stock/reorder", a.reorderList)
	staff.POST("/stock/barcodes", a.assignBarcodes)
	staff.GET("/categories/tree", a.categoryTree(true))
	staff.GET("/brands", a.listSimple("brands", true))
	admin := v.Group("/admin", a.requireAuth(), a.adminOnly())
	admin.GET("/products", a.listProducts(true))
	admin.POST("/products", a.createProduct)
	admin.GET("/products/:id", a.getProductByID)
	admin.PATCH("/products/:id", a.updateProduct)
	admin.DELETE("/products/:id", a.deleteProduct)
	admin.POST("/products/:id/copy", a.copyProduct)
	admin.POST("/products/:id/discount", a.setDiscount)
	admin.PUT("/products/:id/variants/:variantId/media", a.setVariantMedia)
	v.GET("/collections", a.homeShelves)
	v.GET("/collections/:slug", a.shelfBySlug)
	admin.GET("/collections", a.listShelves)
	admin.PATCH("/collections/:id", a.updateShelf)
	admin.GET("/collections/pins/:productId", a.productPins)
	admin.POST("/collections/:id/pin", a.pinProduct)
	admin.DELETE("/collections/:id/pin/:productId", a.unpinProduct)
	for _, name := range []string{"categories", "brands"} {
		n := name
		g := admin.Group("/" + n)
		if n != "brands" {
			g.GET("", a.listSimple(n, true))
		}
		g.POST("", a.createSimple(n))
		g.GET("/:id", a.getSimpleByID(n))
		g.PATCH("/:id", a.updateSimple(n))
		g.DELETE("/:id", a.deleteSimple(n))
		g.PATCH("/reorder", a.reorderSimple(n))
	}
}
