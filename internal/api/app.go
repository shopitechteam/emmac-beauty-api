package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/cart"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/catalog"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/content"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/notifications"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/orders"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/reviews"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/routine"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/uploads"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/notify"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type App struct {
	cfg      config.Config
	store    *repository.Store
	identity *auth.Handler
	catalog  *catalog.Handler
	cart     *cart.Handler
	orders   *orders.Handler
	reviews  *reviews.Handler
	content  *content.Handler
	notices  *notify.Engine
	redis    *redis.Client
	limits   rateFallback
	started  time.Time
}

func New(ctx context.Context, cfg config.Config) (*App, error) {
	store, err := repository.Open(ctx, cfg.MongoURI, cfg.Database)
	if err != nil {
		return nil, err
	}
	a := &App{cfg: cfg, store: store, started: time.Now()}
	a.initFeatures()
	redisURL := cfg.RedisURL
	if !strings.Contains(redisURL, "://") {
		redisURL = "redis://" + redisURL
	}
	if opts, err := redis.ParseURL(redisURL); err == nil {
		if cfg.RedisTLS && opts.TLSConfig == nil {
			opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		opts.ContextTimeoutEnabled = true
		a.redis = redis.NewClient(opts)
		probe, stop := context.WithTimeout(ctx, 250*time.Millisecond)
		defer stop()
		if err := a.redis.Ping(probe).Err(); err != nil {
			slog.Warn("Redis unavailable; rate limits will use local counters until Redis returns", "error", err)
			a.limits.retryRedisAt.Store(time.Now().Add(5 * time.Second).UnixNano())
		}
	}
	return a, nil
}
func (a *App) Close(ctx context.Context) {
	if a.redis != nil {
		_ = a.redis.Close()
	}
	_ = a.store.Close(ctx)
}
func (a *App) initFeatures() {
	if a.identity == nil {
		a.identity = auth.New(a.cfg, a.store)
	}
	var inventory service.Inventory
	var metrics service.Metrics
	if a.store != nil {
		inventory = service.NewInventory(a.store.Inventory())
		metrics = service.NewMetrics(a.store.Metrics())
	}
	a.catalog = catalog.New(a.cfg, a.store, inventory, a.identity)
	a.cart = cart.New(a.cfg, a.store, a.identity)
	a.orders = orders.New(a.cfg, a.store, inventory, metrics, service.NewDaraja(a.cfg.Mpesa, nil), a.identity, a.cart)
	a.reviews = reviews.New(a.cfg, a.store, a.identity)
	a.content = content.New(a.cfg, a.store, a.identity)
	a.notices = notify.New(a.cfg, a.store)
}

// RunNotifications creates and sends notifications until ctx ends. Every API
// instance runs it: each event is announced, and each message sent, once.
func (a *App) RunNotifications(ctx context.Context) { a.notices.Run(ctx) }

// Warm loads what stock screens keep in memory, so nobody waits for it after
// a restart. A failure only means the first request loads it instead.
func (a *App) Warm(ctx context.Context) {
	if err := a.catalog.Warm(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("stock snapshot", "error", err)
	}
}

func (a *App) ReconcilePendingRestocks(ctx context.Context) error {
	return a.orders.ReconcilePendingRestocks(ctx)
}

func (a *App) ReconcilePayments(ctx context.Context) (int, error) {
	return a.orders.ReconcilePayments(ctx)
}

// RunReconcilers finishes interrupted work every interval until ctx ends:
// stock releases and fulfilments, and, when payments is true, M-Pesa payments.
// Runs never overlap here, and every step is conditional or keyed, so this is
// safe beside cmd/payments or other API instances.
func (a *App) RunReconcilers(ctx context.Context, every time.Duration, payments bool) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		run, cancel := context.WithTimeout(ctx, 4*time.Minute)
		if err := a.ReconcilePendingRestocks(run); err != nil && ctx.Err() == nil {
			slog.Error("stock reconciliation", "error", err)
		}
		if payments {
			checked, err := a.ReconcilePayments(run)
			if err != nil && ctx.Err() == nil {
				slog.Error("payment reconciliation", "error", err)
			} else if checked > 0 {
				slog.Info("payments reconciled", "orders", checked)
			}
		}
		cancel()
	}
}

var success = httpx.Success
var failure = httpx.Failure
var notFound = httpx.NotFound
var currentUser = auth.CurrentUser

func (a *App) cors(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Referrer-Policy", "no-referrer")
	c.Writer.Header().Add("Vary", "Origin")
	origin := c.GetHeader("Origin")
	if origin != "" {
		if !a.cfg.CORSOrigins[origin] {
			failure(c, 403, "FORBIDDEN", "Origin not allowed")
			return
		}
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Expose-Headers", "Retry-After")
	}
	if c.Request.Method == http.MethodOptions {
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Cart-Token, X-API-Key, Idempotency-Key")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Status(204)
		c.Abort()
		return
	}
	c.Next()
}

func (a *App) middleware(c *gin.Context) {
	root := "/api/" + strings.Trim(a.cfg.Version, "/")
	path, method := c.Request.URL.Path, c.Request.Method
	health := method == http.MethodGet && (path == root+"/health" || path == root+"/health/ready")
	callbackToken, callbackPath := strings.CutPrefix(path, root+"/payments/stk/")
	callback := method == http.MethodPost && callbackPath && callbackToken != "" && !strings.Contains(callbackToken, "/")
	if len(a.cfg.APIKeys) > 0 && !health && !callback {
		key := c.GetHeader("X-API-Key")
		if key == "" {
			key = c.GetHeader("X-Shopi-API-Key")
		}
		presented := sha256.Sum256([]byte(key))
		ok := false
		for valid := range a.cfg.APIKeys {
			expected := sha256.Sum256([]byte(valid))
			if key != "" && subtle.ConstantTimeCompare(presented[:], expected[:]) == 1 {
				ok = true
			}
		}
		if !ok {
			failure(c, 401, "UNAUTHORIZED", "Invalid API key")
			return
		}
	}
	bodyLimit := a.cfg.BodyLimit
	if bodyLimit == 0 {
		bodyLimit = 1024 * 1024
	}
	if c.Request.ContentLength > bodyLimit {
		failure(c, 413, "PAYLOAD_TOO_LARGE", "Request body too large")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, bodyLimit)
	c.Next()
}

func (a *App) Router() *gin.Engine {
	if a.orders == nil {
		a.initFeatures()
	}
	if a.cfg.Production {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.RemoteIPHeaders = []string{"X-Forwarded-For"}
	if err := r.SetTrustedProxies(a.cfg.TrustedProxyCIDRs); err != nil {
		// Programmatic config must also fail closed on invalid proxy addresses.
		_ = r.SetTrustedProxies(nil)
	}
	rateMax, rateWindow := a.cfg.RateLimitMax, a.cfg.RateLimitWindow
	if rateMax == 0 {
		rateMax = 600
	}
	if rateWindow == 0 {
		rateWindow = time.Minute
	}
	recoverRequest := gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ any) {
		slog.Error("request panic", "method", c.Request.Method, "route", c.FullPath(), "stack", string(debug.Stack()))
		failure(c, 500, "INTERNAL_SERVER_ERROR", "Internal server error")
	})
	r.Use(recoverRequest, a.cors, a.rateLimit("api", rateMax, rateWindow), a.middleware)
	v := r.Group("/api/" + strings.Trim(a.cfg.Version, "/"))
	v.GET("/health", func(c *gin.Context) { success(c, 200, gin.H{"status": "ok"}) })
	v.GET("/health/ready", a.ready)
	a.identity.Register(v, a.rateLimit, a.loginAccountLimit)
	a.identity.RegisterAdmin(v)
	a.catalog.Register(v)
	a.cart.Register(v)
	a.orders.Register(v, a.rateLimit)
	a.reviews.Register(v, a.rateLimit)
	routine.Register(v, a.store, service.NewPrivatePhotos(a.cfg), a.identity, a.rateLimit)
	a.content.Register(v, a.rateLimit)
	notifications.New(a.store, a.identity, a.notices).Register(v, a.rateLimit)
	uploads.New(a.cfg).Register(v, a.identity, a.rateLimit)
	r.NoRoute(func(c *gin.Context) { notFound(c, "Route") })
	return r
}

func (a *App) ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	mongoStatus, redisStatus, status := "ok", "ok", "ok"
	if a.store.Ping(ctx) != nil {
		mongoStatus, status = "unavailable", "unavailable"
	}
	if a.redis == nil || a.redis.Ping(ctx).Err() != nil {
		redisStatus = "unavailable"
		if status == "ok" {
			status = "degraded"
		}
	}
	success(c, 200, gin.H{"status": status, "uptimeSeconds": int(time.Since(a.started).Seconds()), "version": a.cfg.Version, "services": gin.H{"mongodb": mongoStatus, "redis": redisStatus}, "timestamp": time.Now().UTC()})
}
