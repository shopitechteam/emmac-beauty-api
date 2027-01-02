package orders

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"time"
)

func (a *Handler) Register(v *gin.RouterGroup, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	g := v.Group("/orders", a.requireAuth())
	g.POST("", rateLimit("checkout", 12, time.Minute), a.placeOrder)
	g.GET("", a.listOrders(false))
	g.GET("/:reference", a.getOwnOrder)
	g.GET("/:reference/receipt", rateLimit("receipt", 60, time.Minute), a.downloadReceipt)
	g.POST("/:reference/cancel", a.cancelOwnOrder)
	g.POST("/:reference/payment/verify", rateLimit("payment-verify", 5, time.Minute), a.verifyOwnPayment)
	// Attendants run orders day to day; settling payments and refunds, and
	// the sales and profit book, stay with the owner.
	staff := v.Group("/admin/orders", a.requireAuth(), a.staffOnly())
	owner := v.Group("/admin/orders", a.requireAuth(), a.adminOnly())
	staff.GET("", a.listOrders(true))
	staff.GET("/summary", a.adminSummary)
	staff.POST("/bulk/status", a.bulkStatus)
	staff.GET("/:id", a.getAdminOrder)
	staff.PATCH("/:id/status", a.updateOrderStatus)
	staff.POST("/:id/mark-paid", a.markPaid)
	owner.POST("/:id/payment/resolve", a.resolvePaymentReview)
	staff.PATCH("/:id/delivery", a.editDelivery)
	staff.POST("/:id/notes", a.addNote)
	staff.POST("/:id/delivery-attempts", a.recordAttempt)
	staff.POST("/:id/returns", a.recordReturn)
	owner.POST("/:id/refunds", a.recordRefund)
	staff.POST("/:id/payment/check", rateLimit("payment-check", 30, time.Minute), a.checkPayment)
	// The till: sales rung up in the shop, and the record book.
	v.POST("/admin/pos/sales", a.requireAuth(), a.staffOnly(), a.createSale)
	v.GET("/admin/sales/summary", a.requireAuth(), a.adminOnly(), a.salesSummary)
	// Closing the day: what the drawer should hold, counted against what it does.
	v.GET("/admin/day-close", a.requireAuth(), a.staffOnly(), a.dayClose)
	v.PUT("/admin/day-close/:date", a.requireAuth(), a.staffOnly(), a.closeDay)
	v.GET("/admin/day-close/history", a.requireAuth(), a.staffOnly(), a.dayCloseHistory)
	// Money out that is not stock: rent, wages, transport.
	v.GET("/admin/expenses", a.requireAuth(), a.adminOnly(), a.listExpenses)
	v.POST("/admin/expenses", a.requireAuth(), a.adminOnly(), a.createExpense)
	v.DELETE("/admin/expenses/:id", a.requireAuth(), a.adminOnly(), a.deleteExpense)
	// Who buys: shop customers by phone and online accounts, from their orders.
	v.GET("/admin/customers", a.requireAuth(), a.staffOnly(), a.customerBook)
	v.GET("/receipts/:token", rateLimit("receipt", 60, time.Minute), a.receipt)
	v.POST("/payments/stk/:token", a.mpesaCallback)
}

var newReference = service.NewOrderReference
