// Package content serves the shop's editorial content: hero and promo banners,
// and newsletter sign-ups.
package content

import (
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type Handler struct {
	cfg      config.Config
	store    *repository.Store
	identity *auth.Handler
}

func New(cfg config.Config, store *repository.Store, identity *auth.Handler) *Handler {
	return &Handler{cfg: cfg, store: store, identity: identity}
}

func (a *Handler) collection(name string) *mongo.Collection { return a.store.Collection(name) }

func (a *Handler) Register(v *gin.RouterGroup, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	v.GET("/banners", a.liveBanners)
	v.POST("/newsletter", rateLimit("newsletter", 10, time.Hour), a.subscribe)
	v.POST("/newsletter/unsubscribe", rateLimit("newsletter", 10, time.Hour), a.unsubscribe)

	admin := v.Group("/admin", a.identity.Require(), a.identity.AdminOnly())
	admin.GET("/banners", a.listBanners)
	admin.POST("/banners", a.createBanner)
	admin.PATCH("/banners/reorder", a.reorderBanners)
	admin.PATCH("/banners/:id", a.updateBanner)
	admin.DELETE("/banners/:id", a.deleteBanner)
	admin.GET("/newsletter", a.listSubscribers)
	admin.GET("/newsletter/stats", a.subscriberStats)
	admin.DELETE("/newsletter/:id", a.deleteSubscriber)
}
