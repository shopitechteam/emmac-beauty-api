package config

import (
	"errors"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Host              string
	Port              string
	Version           string
	MongoURI          string
	Database          string
	RedisURL          string
	RedisTLS          bool
	JWTSecret         string
	GoogleClientID    string
	AccessTTL         time.Duration
	AccessTTLLabel    string
	RefreshTTL        time.Duration
	BcryptCost        int
	CORSOrigins       map[string]bool
	TrustedProxyCIDRs []string
	APIKeys           map[string]bool
	BodyLimit         int64
	RateLimitMax      int64
	RateLimitWindow   time.Duration
	Production        bool
	PublicURL         string
	R2AccountID       string
	R2AccessKeyID     string
	R2SecretAccessKey string
	R2Bucket          string
	R2UploadTTL       time.Duration
	Mpesa             MpesaConfig
}

type MpesaConfig struct {
	BaseURL         string
	ConsumerKey     string
	ConsumerSecret  string
	Shortcode       string
	Passkey         string
	TransactionType string
	PartyB          string
	CallbackURL     string
	CallbackToken   string
	CallbackIPs     map[string]bool
}

func (c MpesaConfig) Ready() bool {
	callback, err := url.Parse(c.CallbackURL)
	return err == nil && callback.Scheme == "https" && callback.Host != "" && len(c.CallbackToken) >= 32 && c.ConsumerKey != "" && c.ConsumerSecret != "" && c.Shortcode != "" && c.Passkey != "" && c.PartyB != ""
}

func LoadConfig() (Config, error) {
	_ = godotenv.Load()
	get := func(k, fallback string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return fallback
	}
	secret := os.Getenv("JWT_SECRET")
	if len(secret) < 16 {
		return Config{}, errors.New("JWT_SECRET must contain at least 16 characters")
	}
	access, err := duration(get("JWT_ACCESS_EXPIRES_IN", "15m"))
	if err != nil {
		return Config{}, err
	}
	refresh, err := duration(get("JWT_REFRESH_EXPIRES_IN", "30d"))
	if err != nil {
		return Config{}, err
	}
	cost, err := strconv.Atoi(get("BCRYPT_COST", "12"))
	if err != nil || cost < 4 || cost > 31 {
		return Config{}, errors.New("invalid BCRYPT_COST")
	}
	uploadTTL, err := strconv.Atoi(get("R2_UPLOAD_URL_TTL_SECONDS", "300"))
	if err != nil || uploadTTL < 30 || uploadTTL > 3600 {
		return Config{}, errors.New("invalid R2_UPLOAD_URL_TTL_SECONDS")
	}
	bodyLimit, err := byteLimit(get("BODY_LIMIT", "1mb"))
	if err != nil {
		return Config{}, err
	}
	rateMax, err := strconv.ParseInt(get("RATE_LIMIT_MAX", "600"), 10, 64)
	if err != nil || rateMax < 1 {
		return Config{}, errors.New("invalid RATE_LIMIT_MAX")
	}
	rateWindow, err := strconv.ParseInt(get("RATE_LIMIT_WINDOW_SECONDS", "60"), 10, 64)
	if err != nil || rateWindow < 1 || rateWindow > 86400 {
		return Config{}, errors.New("invalid RATE_LIMIT_WINDOW_SECONDS")
	}
	var trustedProxies []string
	for proxy := range splitSet(os.Getenv("TRUSTED_PROXY_CIDRS")) {
		if addr, err := netip.ParseAddr(proxy); err == nil && addr.Zone() == "" {
			trustedProxies = append(trustedProxies, addr.Unmap().String())
			continue
		}
		prefix, err := netip.ParsePrefix(proxy)
		if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() {
			return Config{}, errors.New("invalid TRUSTED_PROXY_CIDRS entry")
		}
		trustedProxies = append(trustedProxies, prefix.Masked().String())
	}
	mpesaEnv := get("MPESA_ENV", "sandbox")
	if mpesaEnv != "sandbox" && mpesaEnv != "production" {
		return Config{}, errors.New("MPESA_ENV must be sandbox or production")
	}
	transactionType := get("MPESA_TRANSACTION_TYPE", "CustomerPayBillOnline")
	if transactionType != "CustomerPayBillOnline" && transactionType != "CustomerBuyGoodsOnline" {
		return Config{}, errors.New("invalid MPESA_TRANSACTION_TYPE")
	}
	mpesaBase := "https://sandbox.safaricom.co.ke"
	if mpesaEnv == "production" {
		mpesaBase = "https://api.safaricom.co.ke"
	}
	mpesaBase = strings.TrimRight(get("MPESA_BASE_URL", mpesaBase), "/")
	shortcode := os.Getenv("MPESA_SHORTCODE")
	callbackBase := strings.TrimRight(os.Getenv("MPESA_CALLBACK_BASE_URL"), "/")
	callbackToken := os.Getenv("MPESA_CALLBACK_TOKEN")
	callbackURL := ""
	if callbackBase != "" && callbackToken != "" {
		callbackURL = callbackBase + "/api/" + get("API_VERSION", "v1") + "/payments/stk/" + callbackToken
	}
	return Config{
		Host:              get("HOST", "0.0.0.0"),
		Port:              get("PORT", "4000"),
		Version:           get("API_VERSION", "v1"),
		MongoURI:          get("MONGODB_URI", "mongodb://127.0.0.1:27017"),
		Database:          get("DATABASE_NAME", "emmac"),
		RedisURL:          get("REDIS_URL", "redis://127.0.0.1:6379"),
		RedisTLS:          os.Getenv("REDIS_TLS") == "true",
		JWTSecret:         secret,
		GoogleClientID:    strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		AccessTTL:         access,
		AccessTTLLabel:    get("JWT_ACCESS_EXPIRES_IN", "15m"),
		RefreshTTL:        refresh,
		BcryptCost:        cost,
		CORSOrigins:       splitSet(os.Getenv("CORS_ORIGIN")),
		TrustedProxyCIDRs: trustedProxies,
		APIKeys:           splitSet(os.Getenv("API_KEYS")),
		BodyLimit:         bodyLimit,
		RateLimitMax:      rateMax,
		RateLimitWindow:   time.Duration(rateWindow) * time.Second,
		Production:        get("APP_ENV", get("NODE_ENV", "development")) == "production",
		PublicURL:         strings.TrimRight(os.Getenv("R2_PUBLIC_BASE_URL"), "/"),
		R2AccountID:       os.Getenv("R2_ACCOUNT_ID"),
		R2AccessKeyID:     os.Getenv("R2_ACCESS_KEY_ID"),
		R2SecretAccessKey: os.Getenv("R2_SECRET_ACCESS_KEY"),
		R2Bucket:          os.Getenv("R2_BUCKET"),
		R2UploadTTL:       time.Duration(uploadTTL) * time.Second,
		Mpesa: MpesaConfig{
			BaseURL: mpesaBase, ConsumerKey: os.Getenv("MPESA_CONSUMER_KEY"), ConsumerSecret: os.Getenv("MPESA_CONSUMER_SECRET"),
			Shortcode: shortcode, Passkey: os.Getenv("MPESA_PASSKEY"), TransactionType: transactionType,
			PartyB: get("MPESA_PARTY_B", shortcode), CallbackURL: callbackURL, CallbackToken: callbackToken,
			CallbackIPs: splitSet(os.Getenv("MPESA_CALLBACK_IP_ALLOWLIST")),
		},
	}, nil
}

func byteLimit(raw string) (int64, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	multiplier := int64(1)
	for _, suffix := range []struct {
		name  string
		value int64
	}{{"gb", 1 << 30}, {"mb", 1 << 20}, {"kb", 1 << 10}, {"b", 1}} {
		if strings.HasSuffix(s, suffix.name) {
			multiplier = suffix.value
			s = strings.TrimSuffix(s, suffix.name)
			break
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 1 || n > (100<<20)/multiplier {
		return 0, errors.New("invalid BODY_LIMIT")
	}
	return n * multiplier, nil
}

func splitSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out[v] = true
		}
	}
	return out
}
func duration(s string) (time.Duration, error) {
	if strings.HasSuffix(s, "d") {
		n, e := strconv.Atoi(strings.TrimSuffix(s, "d"))
		return time.Duration(n) * 24 * time.Hour, e
	}
	if strings.HasSuffix(s, "w") {
		n, e := strconv.Atoi(strings.TrimSuffix(s, "w"))
		return time.Duration(n) * 7 * 24 * time.Hour, e
	}
	return time.ParseDuration(s)
}
