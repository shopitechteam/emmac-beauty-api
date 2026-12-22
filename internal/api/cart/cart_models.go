package cart

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
)

type CartItem struct {
	ID       bson.ObjectID `bson:"_id"`
	Product  bson.ObjectID `bson:"product"`
	Variant  bson.ObjectID `bson:"variant"`
	Quantity int           `bson:"quantity"`
	AddedAt  time.Time     `bson:"addedAt"`
}
type Cart struct {
	ID                   bson.ObjectID `bson:"_id"`
	User                 bson.ObjectID `bson:"user"`
	Token                string        `bson:"token"`
	Items                []CartItem    `bson:"items"`
	ExpiresAt            *time.Time    `bson:"expiresAt"`
	CreatedAt, UpdatedAt time.Time
}
type deliveryOption = service.DeliveryOption

var deliveryOptions = service.DeliveryOptions
var findOption = service.FindDeliveryOption
var deliveryFee = service.DeliveryFee

const freeDeliveryThreshold = service.FreeDeliveryThreshold

var vatIncluded = service.VATIncluded
