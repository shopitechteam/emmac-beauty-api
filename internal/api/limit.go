package api

import (
	"context"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// Increment and expire together so an interruption cannot leave permanent keys.
var rateIncrement = redis.NewScript(`
local count = redis.call("INCR", KEYS[1])
if count == 1 then
  redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
return count
`)

type rateBucket struct {
	count int64
	until time.Time
}

type rateFallback struct {
	mu           sync.Mutex
	buckets      map[string]rateBucket
	nextSweep    time.Time
	retryRedisAt atomic.Int64
}

func (l *rateFallback) allow(key string, max int64, now, until time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = make(map[string]rateBucket)
	}
	if !now.Before(l.nextSweep) {
		for key, bucket := range l.buckets {
			if !now.Before(bucket.until) {
				delete(l.buckets, key)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}
	bucket, exists := l.buckets[key]
	if !exists && len(l.buckets) >= 32768 {
		return false
	}
	if bucket.count >= max {
		return false
	}
	bucket.count++
	bucket.until = until
	l.buckets[key] = bucket
	return true
}

func (a *App) allowRate(ctx context.Context, scope, identity string, max int64, window time.Duration) (bool, time.Duration) {
	now := time.Now()
	start := now.Truncate(window)
	until := start.Add(window)
	retry := until.Sub(now)
	key := "rl:v2:" + scope + ":" + strconv.FormatInt(start.UnixMilli(), 10) + ":" + identity
	if a.redis != nil && now.UnixNano() >= a.limits.retryRedisAt.Load() {
		// Stay responsive if the counter service is slow or temporarily offline.
		redisCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		count, err := rateIncrement.Run(redisCtx, a.redis, []string{key}, (retry + time.Second).Milliseconds()).Int64()
		cancel()
		if err == nil {
			// Mirror requests locally so an outage does not reset this instance's current budget.
			a.limits.allow(key, max, now, until)
			return count <= max, retry
		}
		a.limits.retryRedisAt.Store(now.Add(5 * time.Second).UnixNano())
	}
	return a.limits.allow(key, max, now, until), retry
}

func rejectRate(c *gin.Context, retry time.Duration) {
	c.Header("Retry-After", strconv.FormatInt(int64((retry+time.Second-1)/time.Second), 10))
	c.Header("Cache-Control", "no-store")
	failure(c, 429, "RATE_LIMIT_EXCEEDED", "Too many requests. Please try again later.")
}

func networkIdentity(c *gin.Context) string {
	addr, err := netip.ParseAddr(c.ClientIP())
	if err != nil {
		return "unknown"
	}
	addr = addr.Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr.WithZone(""), 64).Masked().String()
	}
	return addr.String()
}

func (a *App) rateLimit(scope string, max int64, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity := networkIdentity(c)
		// The global request budget always applies to the network peer.
		if id := currentUser(c).ID; scope != "api" && !id.IsZero() {
			identity = id.Hex()
		}
		if ok, retry := a.allowRate(c.Request.Context(), scope, identity, max, window); !ok {
			rejectRate(c, retry)
			return
		}
		c.Next()
	}
}

func (a *App) loginAccountLimit(c *gin.Context, email string) bool {
	ok, retry := a.allowRate(c.Request.Context(), "auth-account", service.HashToken(email), 10, 5*time.Minute)
	if !ok {
		rejectRate(c, retry)
	}
	return ok
}
