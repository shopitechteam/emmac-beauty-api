package catalog

import (
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Only stock still on hand can be due for an expiry review.
func expiryStatus(date string, onHand int, today, horizon string) string {
	switch {
	case date == "" || onHand <= 0:
		return ""
	case date < today:
		return "expired"
	case date <= horizon:
		return "soon"
	default:
		return ""
	}
}

// This records the earliest date printed on stock still on hand. It does not
// change quantities, prices or reservations.
func (a *Handler) setStockExpiry(c *gin.Context) {
	productID, ok := idParam(c)
	if !ok {
		return
	}
	variantID, err := bson.ObjectIDFromHex(c.Param("variantId"))
	if err != nil {
		bad(c, "Invalid variantId")
		return
	}
	var input struct {
		NextExpiryDate *string `json:"nextExpiryDate"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.NextExpiryDate == nil {
		bad(c, "nextExpiryDate is required. Use YYYY-MM-DD or an empty string to clear it.")
		return
	}
	date := *input.NextExpiryDate
	if date != "" {
		parsed, err := time.Parse(time.DateOnly, date)
		if err != nil || parsed.Year() < 1 || parsed.Format(time.DateOnly) != date {
			bad(c, "Use YYYY-MM-DD for the expiry date")
			return
		}
	}
	result, err := a.collection("products").UpdateOne(
		c.Request.Context(),
		bson.M{"_id": productID, "status": bson.M{"$ne": "archived"}, "variants": bson.M{"$elemMatch": bson.M{"_id": variantID, "isActive": true}}},
		bson.M{"$set": bson.M{"variants.$.nextExpiryDate": date, "updatedAt": time.Now().UTC()}},
	)
	if err != nil {
		internal(c, err)
		return
	}
	if result.MatchedCount == 0 {
		notFound(c, "Variant")
		return
	}
	success(c, 200, gin.H{"nextExpiryDate": date})
}
