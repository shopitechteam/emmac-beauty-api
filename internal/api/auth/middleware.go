package auth

import (
	"errors"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"strings"
)

func (a *Handler) Require() gin.HandlerFunc {
	return func(c *gin.Context) {
		auth := strings.TrimSpace(c.GetHeader("Authorization"))
		if !strings.HasPrefix(auth, "Bearer ") {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Authentication required")
			return
		}
		claims, err := a.auth.ParseAccessToken(strings.TrimPrefix(auth, "Bearer "))
		if err != nil {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Authentication required")
			return
		}
		id, err := bson.ObjectIDFromHex(claims.Subject)
		if err != nil {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Authentication required")
			return
		}
		u, err := a.store.Users().ActiveByID(c.Request.Context(), id)
		if errors.Is(err, mongo.ErrNoDocuments) {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Authentication required")
			return
		}
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if claims.Version != u.SessionVersion {
			httpx.Failure(c, 401, "UNAUTHORIZED", "Authentication required")
			return
		}
		c.Set("user", u)
		c.Next()
	}
}

// Optional attaches a valid active user when present, while keeping public
// catalogue reads available to signed-out shoppers.
func (a *Handler) Optional() gin.HandlerFunc {
	return func(c *gin.Context) {
		header := strings.TrimSpace(c.GetHeader("Authorization"))
		if strings.HasPrefix(header, "Bearer ") {
			claims, err := a.auth.ParseAccessToken(strings.TrimPrefix(header, "Bearer "))
			if err == nil {
				if id, parseErr := bson.ObjectIDFromHex(claims.Subject); parseErr == nil {
					if u, findErr := a.store.Users().ActiveByID(c.Request.Context(), id); findErr == nil && claims.Version == u.SessionVersion {
						c.Set("user", u)
					}
				}
			}
		}
		c.Next()
	}
}
func (a *Handler) AdminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !service.HasRole(CurrentUser(c).Roles, "admin") {
			httpx.Failure(c, 403, "FORBIDDEN", "Insufficient permissions")
			return
		}
		c.Next()
	}
}
func CurrentUser(c *gin.Context) domain.User {
	value, _ := c.Get("user")
	u, _ := value.(user)
	return u
}
