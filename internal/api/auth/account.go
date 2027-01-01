package auth

import (
	"errors"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"net/http"
	"strings"
	"time"
)

var errSessionChanged = errors.New("account session changed")

func (a *Handler) authResponse(c *gin.Context, u user) (gin.H, error) {
	now := time.Now().UTC()
	access, err := a.auth.AccessToken(u.ID.Hex(), u.Email, u.Roles, u.SessionVersion, a.cfg.AccessTTL)
	if err != nil {
		return nil, err
	}
	refresh, err := randomToken(48)
	if err != nil {
		return nil, err
	}
	saved, err := a.store.Users().AddRefresh(c.Request.Context(), u, refreshRecord{TokenHash: service.HashToken(refresh), ExpiresAt: now.Add(a.cfg.RefreshTTL), CreatedAt: now})
	if err != nil {
		return nil, err
	}
	if !saved {
		return nil, errSessionChanged
	}
	expiresIn := a.cfg.AccessTTLLabel
	if expiresIn == "" {
		expiresIn = a.cfg.AccessTTL.String()
	}
	return gin.H{"user": publicUser(u), "tokens": gin.H{"accessToken": access, "refreshToken": refresh, "tokenType": "Bearer", "expiresIn": expiresIn}}, nil
}
func (a *Handler) issue(c *gin.Context, u user, status int) {
	response, err := a.authResponse(c, u)
	if errors.Is(err, errSessionChanged) {
		httpx.Failure(c, 401, "UNAUTHORIZED", "Please sign in again")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpx.Success(c, status, response)
}
func (a *Handler) register(c *gin.Context) {
	var in authInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid request body")
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if !service.ValidRegistration(in.Email, in.Password) {
		httpx.Bad(c, "Valid email and a password with upper, lower and numeric characters are required")
		return
	}
	if n, err := a.store.Users().CountByEmail(c.Request.Context(), in.Email); err != nil {
		httpx.Internal(c, err)
		return
	} else if n > 0 {
		httpx.Failure(c, 409, "CONFLICT", "Email is already registered")
		return
	}
	hash, err := a.auth.HashPassword(in.Password)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	now := time.Now().UTC()
	u := user{ID: bson.NewObjectID(), Email: in.Email, PasswordHash: hash, FirstName: strings.TrimSpace(in.FirstName), LastName: strings.TrimSpace(in.LastName), Phone: strings.TrimSpace(in.Phone), Roles: []string{"customer"}, Status: "active", CreatedAt: now, UpdatedAt: now, RefreshTokens: []refreshRecord{}}
	err = a.store.Users().CreateLocal(c.Request.Context(), u)
	if mongo.IsDuplicateKeyError(err) {
		httpx.Failure(c, 409, "CONFLICT", "Email is already registered")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	a.issue(c, u, http.StatusCreated)
}
func (a *Handler) login(admin bool, limitAccount accountLimit) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in authInput
		if c.ShouldBindJSON(&in) != nil || in.Email == "" || in.Password == "" {
			httpx.Bad(c, "Email and password are required")
			return
		}
		email := strings.ToLower(strings.TrimSpace(in.Email))
		if len(email) > 254 || len(in.Password) > 128 {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Invalid email or password")
			return
		}
		if limitAccount != nil && !limitAccount(c, email) {
			return
		}
		u, err := a.store.Users().ByEmail(c.Request.Context(), email)
		if errors.Is(err, mongo.ErrNoDocuments) {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Invalid email or password")
			return
		}
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if u.Status != "active" || !a.auth.CheckPassword(u.PasswordHash, in.Password) || admin && !IsStaff(u.Roles) {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Invalid email or password")
			return
		}
		_ = a.store.Users().RecordLogin(c.Request.Context(), u.ID)
		a.issue(c, u, 200)
	}
}
