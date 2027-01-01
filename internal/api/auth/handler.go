package auth

import (
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	cfg    config.Config
	store  *repository.Store
	auth   service.Auth
	google *oidc.IDTokenVerifier
}

func New(cfg config.Config, store *repository.Store) *Handler {
	return &Handler{cfg: cfg, store: store, auth: service.NewAuth(cfg.JWTSecret, cfg.BcryptCost), google: googleVerifier(cfg.GoogleClientID)}
}

type user = domain.User
type refreshRecord = domain.RefreshRecord
type authInput struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	FirstName    string `json:"firstName"`
	LastName     string `json:"lastName"`
	Phone        string `json:"phone"`
	RefreshToken string `json:"refreshToken"`
}

func publicUser(u user) gin.H {
	return gin.H{"id": u.ID.Hex(), "email": u.Email, "firstName": u.FirstName, "lastName": u.LastName, "phone": u.Phone, "roles": u.Roles, "status": u.Status, "emailVerified": u.EmailVerified, "hasPassword": u.PasswordHash != "", "createdAt": u.CreatedAt, "updatedAt": u.UpdatedAt}
}

var randomToken = service.NewToken
