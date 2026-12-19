package service

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/mail"
	"regexp"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type AccessClaims struct {
	Email   string   `json:"email"`
	Roles   []string `json:"roles"`
	Type    string   `json:"type"`
	Version int      `json:"v"`
	jwt.RegisteredClaims
}

type Auth struct {
	secret     []byte
	bcryptCost int
}

func NewAuth(secret string, bcryptCost int) Auth {
	return Auth{secret: []byte(secret), bcryptCost: bcryptCost}
}

func (s Auth) AccessToken(userID, email string, roles []string, version int, ttl time.Duration) (string, error) {
	now := time.Now().UTC()
	claims := AccessClaims{Email: email, Roles: roles, Type: "access", Version: version, RegisteredClaims: jwt.RegisteredClaims{Subject: userID, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(ttl))}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
}

func (s Auth) ParseAccessToken(raw string) (*AccessClaims, error) {
	claims := new(AccessClaims)
	token, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		if token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, errors.New("unexpected signing algorithm")
		}
		return s.secret, nil
	})
	if err != nil || !token.Valid || claims.Type != "access" {
		return nil, errors.New("invalid access token")
	}
	return claims, nil
}

func (s Auth) HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	return string(hash), err
}

func (s Auth) CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

var lowerPassword = regexp.MustCompile(`[a-z]`)
var upperPassword = regexp.MustCompile(`[A-Z]`)
var digitPassword = regexp.MustCompile(`[0-9]`)

func ValidRegistration(email, password string) bool {
	if _, err := mail.ParseAddress(email); err != nil {
		return false
	}
	return len(password) >= 8 && len(password) <= 128 && lowerPassword.MatchString(password) && upperPassword.MatchString(password) && digitPassword.MatchString(password)
}

func HasRole(roles []string, role string) bool {
	for _, existing := range roles {
		if existing == role {
			return true
		}
	}
	return false
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func NewToken(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}
