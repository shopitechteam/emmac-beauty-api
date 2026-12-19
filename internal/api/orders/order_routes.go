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
	admin.GET("/:id", a.getAdminOrder)
	admin.PATCH("/:id/status", a.updateOrderStatus)
	admin.POST("/:id/mark-paid", a.markPaid)
	admin.POST("/:id/payment/resolve", a.resolvePaymentReview)
	v.POST("/payments/stk/:token", a.mpesaCallback)
}

var newReference = service.NewOrderReference
