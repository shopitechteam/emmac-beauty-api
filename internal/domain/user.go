package domain

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type RefreshRecord struct {
	TokenHash string    `bson:"tokenHash"`
	ExpiresAt time.Time `bson:"expiresAt"`
	CreatedAt time.Time `bson:"createdAt"`
}

type SavedAddress struct {
	ID          string `bson:"id" json:"id"`
	Label       string `bson:"label" json:"label"`
	FirstName   string `bson:"firstName" json:"firstName"`
	LastName    string `bson:"lastName" json:"lastName"`
	Phone       string `bson:"phone" json:"phone"`
	AddressLine string `bson:"addressLine" json:"addressLine"`
	Town        string `bson:"town" json:"town"`
	County      string `bson:"county" json:"county"`
	IsDefault   bool   `bson:"isDefault" json:"isDefault"`
}

type User struct {
	ID             bson.ObjectID   `bson:"_id"`
	Email          string          `bson:"email"`
	PasswordHash   string          `bson:"passwordHash"`
	GoogleSubject  string          `bson:"googleSubject,omitempty"`
	FirstName      string          `bson:"firstName"`
	LastName       string          `bson:"lastName"`
	Phone          string          `bson:"phone"`
	Addresses      []SavedAddress  `bson:"addresses"`
	Roles          []string        `bson:"roles"`
	Status         string          `bson:"status"`
	EmailVerified  bool            `bson:"emailVerified"`
	RefreshTokens  []RefreshRecord `bson:"refreshTokens"`
	SessionVersion int             `bson:"sessionVersion"`
	// NotificationOptOuts are the messages turned off, such as "sms:orders".
	NotificationOptOuts []string  `bson:"notificationOptOuts,omitempty"`
	CreatedAt           time.Time `bson:"createdAt"`
	UpdatedAt           time.Time `bson:"updatedAt"`
}
