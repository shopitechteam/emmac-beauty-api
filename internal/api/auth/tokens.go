package auth

import (
	"errors"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"time"
)

func (a *Handler) refresh(c *gin.Context) {
	var in authInput
	if c.ShouldBindJSON(&in) != nil || len(in.RefreshToken) < 32 {
		httpx.Bad(c, "Refresh token is required")
		return
	}
	hash := service.HashToken(in.RefreshToken)
	u, err := a.store.Users().ByRefreshHash(c.Request.Context(), hash)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.Failure(c, 401, "UNAUTHORIZED", "Invalid refresh token")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	valid := false
	for _, t := range u.RefreshTokens {
		if t.TokenHash == hash && time.Now().Before(t.ExpiresAt) {
			valid = true
		}
	}
	if !valid || u.Status != "active" {
		httpx.Failure(c, 401, "UNAUTHORIZED", "Invalid refresh token")
		return
	}
	removed, err := a.store.Users().RemoveRefresh(c.Request.Context(), u.ID, hash)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if !removed {
		httpx.Failure(c, 401, "UNAUTHORIZED", "Invalid refresh token")
		return
	}
	a.issue(c, u, 200)
}
func (a *Handler) logout(c *gin.Context) {
	var in authInput
	if c.ShouldBindJSON(&in) != nil || len(in.RefreshToken) < 32 {
		httpx.Bad(c, "Refresh token is required")
		return
	}
	err := a.store.Users().RemoveRefreshByHash(c.Request.Context(), service.HashToken(in.RefreshToken))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Status(204)
}
