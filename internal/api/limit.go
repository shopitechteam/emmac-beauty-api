package api

import (
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// Redis is shared by all API processes. When unavailable, requests continue
// because MongoDB remains the source of truth for commerce writes.
func (a *App) rateLimit(prefix string, max int64, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.redis == nil {
			c.Next()
			return
		}
		peer, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			peer = c.Request.RemoteAddr
		}
		if strings.HasPrefix(prefix, "review-") || strings.HasPrefix(prefix, "account-") {
			if id := currentUser(c).ID; !id.IsZero() {
				peer = id.Hex()
			}
		}
		key := "rl:" + prefix + ":" + strconv.FormatInt(time.Now().Unix()/int64(window.Seconds()), 10) + ":" + peer
		count, err := a.redis.Incr(c.Request.Context(), key).Result()
		if err == nil && count == 1 {
			_ = a.redis.Expire(c.Request.Context(), key, window+time.Second).Err()
		}
		if err == nil && count > max {
			failure(c, 429, "RATE_LIMIT_EXCEEDED", "Too many requests")
			return
		}
		c.Next()
	}
}
