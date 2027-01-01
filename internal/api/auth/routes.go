package auth

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/gin-gonic/gin"
	"time"
)

type accountLimit func(*gin.Context, string) bool

func (a *Handler) Register(v *gin.RouterGroup, rateLimit func(string, int64, time.Duration) gin.HandlerFunc, limitAccount accountLimit) {
	g := v.Group("/auth")
	g.POST("/register", rateLimit("auth-register", 10, time.Minute), a.register)
	g.POST("/login", rateLimit("auth-login", 20, time.Minute), a.login(false, limitAccount))
	g.POST("/google", rateLimit("auth-google", 20, time.Minute), func(c *gin.Context) { a.loginGoogle(c, limitAccount) })
	g.POST("/google-password", a.Require(), rateLimit("account-password", 10, time.Minute), a.setGooglePassword)
	g.POST("/admin/login", rateLimit("auth-login", 20, time.Minute), a.login(true, limitAccount))
	g.POST("/refresh", rateLimit("auth-refresh", 60, time.Minute), a.refresh)
	g.POST("/logout", rateLimit("auth-logout", 60, time.Minute), a.logout)
	g.GET("/me", a.Require(), func(c *gin.Context) { httpx.Success(c, 200, publicUser(CurrentUser(c))) })
	g.PATCH("/me", a.Require(), rateLimit("account-profile", 30, time.Minute), a.updateProfile)
	g.DELETE("/me", a.Require(), rateLimit("account-close", 5, time.Minute), a.closeAccount)
	g.POST("/password", a.Require(), rateLimit("account-password", 10, time.Minute), a.changePassword)
	g.GET("/addresses", a.Require(), a.listAddresses)
	g.POST("/addresses", a.Require(), rateLimit("account-address", 30, time.Minute), a.createAddress)
	g.PATCH("/addresses/:id", a.Require(), rateLimit("account-address", 30, time.Minute), a.updateAddress)
	g.DELETE("/addresses/:id", a.Require(), rateLimit("account-address", 30, time.Minute), a.deleteAddress)
}
