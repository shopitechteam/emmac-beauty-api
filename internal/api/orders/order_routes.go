package orders

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"time"
)

func (a *Handler) Register(v *gin.RouterGroup, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	g := v.Group("/orders", a.requireAuth())
	g.POST("", a.placeOrder)
	g.GET("", a.listOrders(false))
	g.GET("/:reference", a.getOwnOrder)
	g.POST("/:reference/cancel", a.cancelOwnOrder)
	g.POST("/:reference/payment/verify", rateLimit("payment-verify", 5, time.Minute), a.verifyOwnPayment)
	admin := v.Group("/admin/orders", a.requireAuth(), a.adminOnly())
	admin.GET("", a.listOrders(true))
	admin.GET("/summary", a.adminSummary)
	admin.POST("/bulk/status", a.bulkStatus)
	admin.GET("/:id", a.getAdminOrder)
	admin.PATCH("/:id/status", a.updateOrderStatus)
	admin.POST("/:id/mark-paid", a.markPaid)
	admin.POST("/:id/payment/resolve", a.resolvePaymentReview)
	admin.PATCH("/:id/delivery", a.editDelivery)
	admin.POST("/:id/notes", a.addNote)
	admin.POST("/:id/delivery-attempts", a.recordAttempt)
	admin.POST("/:id/returns", a.recordReturn)
	admin.POST("/:id/refunds", a.recordRefund)
	admin.POST("/:id/payment/check", rateLimit("payment-check", 30, time.Minute), a.checkPayment)
	// The till: sales rung up in the shop, and the record book.
	v.POST("/admin/pos/sales", a.requireAuth(), a.adminOnly(), a.createSale)
	v.GET("/admin/sales/summary", a.requireAuth(), a.adminOnly(), a.salesSummary)
	v.GET("/receipts/:token", rateLimit("receipt", 60, time.Minute), a.receipt)
	v.POST("/payments/stk/:token", a.mpesaCallback)
}

var newReference = service.NewOrderReference
