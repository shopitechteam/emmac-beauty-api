package cart

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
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
func (a *Handler) requireAuth() gin.HandlerFunc             { return a.identity.Require() }
func (a *Handler) mediaURL(key string) string               { return service.NewStorage(a.cfg).PublicURL(key) }

var currentUser = auth.CurrentUser
var success = httpx.Success
var failure = httpx.Failure
var bad = httpx.Bad
var internal = httpx.Internal
var notFound = httpx.NotFound
