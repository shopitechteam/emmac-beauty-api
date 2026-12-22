package orders

import (
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/cart"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type Handler struct {
	cfg       config.Config
	store     *repository.Store
	inventory service.Inventory
	metrics   service.Metrics
	daraja    *service.Daraja
	identity  *auth.Handler
	cart      *cart.Handler
}

func New(cfg config.Config, store *repository.Store, inventory service.Inventory, metrics service.Metrics, daraja *service.Daraja, identity *auth.Handler, cartHandler *cart.Handler) *Handler {
	return &Handler{cfg: cfg, store: store, inventory: inventory, metrics: metrics, daraja: daraja, identity: identity, cart: cartHandler}
}

func (a *Handler) collection(name string) *mongo.Collection { return a.store.Collection(name) }
func (a *Handler) requireAuth() gin.HandlerFunc             { return a.identity.Require() }
func (a *Handler) adminOnly() gin.HandlerFunc               { return a.identity.AdminOnly() }
func (a *Handler) staffOnly() gin.HandlerFunc               { return a.identity.StaffOnly() }

var currentUser = auth.CurrentUser
var success = httpx.Success
var failure = httpx.Failure
var bad = httpx.Bad
var internal = httpx.Internal
var notFound = httpx.NotFound
var stringValue = httpx.StringValue
var pageLimit = httpx.PageLimit
var pageResponse = httpx.PageResponse
var idParam = httpx.IDParam
var findOption = service.FindDeliveryOption
var deliveryFee = service.DeliveryFee
var vatIncluded = service.VATIncluded
