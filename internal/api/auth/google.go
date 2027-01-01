package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type googleCredential struct {
	IDToken     string `json:"idToken"`
	Nonce       string `json:"nonce"`
	Password    string `json:"password"`
	NewPassword string `json:"newPassword"`
}

type googleProfile struct {
	subject, email, firstName, lastName string
}

func googleVerifier(clientID string) *oidc.IDTokenVerifier {
	if clientID == "" {
		return nil
	}
	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 5 * time.Second})
	keys := oidc.NewRemoteKeySet(ctx, "https://www.googleapis.com/oauth2/v3/certs")
	return oidc.NewVerifier("https://accounts.google.com", keys, &oidc.Config{
		ClientID: clientID, SupportedSigningAlgs: []string{oidc.RS256},
	})
}

func (a *Handler) googleIdentity(c *gin.Context) (googleCredential, googleProfile, bool) {
	var in googleCredential
	if a.google == nil {
		httpx.Failure(c, 503, "GOOGLE_UNAVAILABLE", "Google sign-in is unavailable")
		return in, googleProfile{}, false
	}
	if c.ShouldBindJSON(&in) != nil || in.IDToken == "" || len(in.IDToken) > 8192 || len(in.Nonce) != 43 {
		httpx.Bad(c, "Start Google sign-in again")
		return in, googleProfile{}, false
	}
	profile, err := verifyGoogleIdentity(c.Request.Context(), a.google, a.cfg.GoogleClientID, in)
	if err != nil {
		httpx.Failure(c, 401, "INVALID_GOOGLE_CREDENTIAL", "Google couldn't verify this sign-in. Please try again.")
		return in, googleProfile{}, false
	}
	return in, profile, true
}

func verifyGoogleIdentity(ctx context.Context, verifier *oidc.IDTokenVerifier, clientID string, in googleCredential) (googleProfile, error) {
	rejected := errors.New("invalid Google identity")
	token, err := verifier.Verify(ctx, in.IDToken)
	if err != nil || token.Subject == "" || len(token.Subject) > 255 ||
		subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(in.Nonce)) != 1 {
		return googleProfile{}, rejected
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
		First    string `json:"given_name"`
		Last     string `json:"family_name"`
		Party    string `json:"azp"`
	}
	if token.Claims(&claims) != nil || !claims.Verified ||
		((claims.Party != "" || len(token.Audience) > 1) && claims.Party != clientID) {
		return googleProfile{}, rejected
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return googleProfile{}, rejected
	}
	return googleProfile{token.Subject, email, limited(claims.First, 80), limited(claims.Last, 80)}, nil
}

func (a *Handler) loginGoogle(c *gin.Context, limitAccount accountLimit) {
	in, identity, ok := a.googleIdentity(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	users := a.store.Users()
	if in.Password != "" && limitAccount != nil && !limitAccount(c, identity.email) {
		return
	}

	// The unique email and Google subject indexes arbitrate concurrent signups and links.
	for range 3 {
		u, err := users.ByGoogleSubject(ctx, identity.subject)
		if err == nil {
			if u.Status != "active" || IsStaff(u.Roles) {
				httpx.Failure(c, 403, "GOOGLE_SIGN_IN_UNAVAILABLE", "Use your existing sign-in method for this account")
				return
			}
			_ = users.RecordLogin(ctx, u.ID)
			a.issue(c, u, http.StatusOK)
			return
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			httpx.Internal(c, err)
			return
		}
		u, err = users.ByEmail(ctx, identity.email)
		if errors.Is(err, mongo.ErrNoDocuments) {
			now := time.Now().UTC()
			u = user{ID: bson.NewObjectID(), Email: identity.email, GoogleSubject: identity.subject,
				FirstName: identity.firstName, LastName: identity.lastName, Roles: []string{"customer"},
				Status: "active", EmailVerified: true, CreatedAt: now, UpdatedAt: now, RefreshTokens: []refreshRecord{}}
			if err := users.CreateGoogle(ctx, u); mongo.IsDuplicateKeyError(err) {
				continue
			} else if err != nil {
				httpx.Internal(c, err)
				return
			}
			a.issue(c, u, http.StatusCreated)
			return
		}
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if u.Status != "active" || IsStaff(u.Roles) || u.GoogleSubject != "" || u.PasswordHash == "" {
			httpx.Failure(c, 403, "GOOGLE_SIGN_IN_UNAVAILABLE", "Use your existing sign-in method for this account")
			return
		}
		// Existing Emmac email registrations need proof that the shopper also owns
		// that account before its orders and chat history are linked to Google.
		if in.Password == "" {
			httpx.Failure(c, 409, "GOOGLE_LINK_PASSWORD_REQUIRED", "Enter your Emmac password to link Google to your account")
			return
		}
		if !a.auth.CheckPassword(u.PasswordHash, in.Password) {
			httpx.Failure(c, 401, "INVALID_PASSWORD", "That Emmac password is incorrect")
			return
		}
		if linked, err := users.LinkGoogle(ctx, u, identity.subject); mongo.IsDuplicateKeyError(err) || (err == nil && !linked) {
			continue
		} else if err != nil {
			httpx.Internal(c, err)
			return
		}
		u.EmailVerified = true
		_ = users.RecordLogin(ctx, u.ID)
		a.issue(c, u, http.StatusOK)
		return
	}
	httpx.Failure(c, 409, "GOOGLE_RETRY", "This sign-in changed in another session. Please try again.")
}

func (a *Handler) setGooglePassword(c *gin.Context) {
	in, identity, ok := a.googleIdentity(c)
	if !ok {
		return
	}
	u := CurrentUser(c)
	if u.GoogleSubject != identity.subject || u.PasswordHash != "" || IsStaff(u.Roles) {
		httpx.Failure(c, 403, "GOOGLE_PASSWORD_UNAVAILABLE", "This account cannot set a password with that Google sign-in")
		return
	}
	if !service.ValidRegistration(u.Email, in.NewPassword) {
		httpx.Bad(c, "Choose a password with at least 8 characters, uppercase, lowercase and a number")
		return
	}
	hash, err := a.auth.HashPassword(in.NewPassword)
	if err != nil {
		httpx.Bad(c, "Choose a password between 8 and 72 bytes")
		return
	}
	saved, err := a.store.Users().SetGooglePassword(c.Request.Context(), u, hash)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if !saved {
		httpx.Failure(c, 409, "PASSWORD_CHANGED", "This account already has a password. Sign in again.")
		return
	}
	httpx.Success(c, http.StatusOK, gin.H{"changed": true})
}
