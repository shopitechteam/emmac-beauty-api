package reviews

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

func (a *Handler) collection() *mongo.Collection { return a.store.Collection("reviews") }

func (a *Handler) Register(v *gin.RouterGroup, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	g := v.Group("/reviews")
	g.GET("/product/:productId", a.identity.Optional(), a.listProduct)
	g.GET("/product/:productId/stats", a.productStats)
	g.GET("/product/:productId/eligibility", a.identity.Optional(), a.eligibility)
	g.POST("", a.identity.Require(), rateLimit("review-write", 20, time.Hour), a.create)
	g.POST("/:id/like", a.identity.Require(), rateLimit("review-react", 60, time.Minute), a.vote(true))
	g.POST("/:id/dislike", a.identity.Require(), rateLimit("review-react", 60, time.Minute), a.vote(false))
	admin := v.Group("/admin/reviews", a.identity.Require(), a.identity.AdminOnly())
	admin.GET("", a.listAdmin)
	admin.GET("/counts", a.counts)
	admin.PATCH("/bulk", a.bulkModerate)
	admin.PATCH("/:id/status", a.moderate)
	admin.PATCH("/:id/feature", a.feature)
	admin.POST("/:id/replies", a.reply)
	admin.DELETE("/:id", a.remove)
}
