package httpx

import (
	"math"
	"strconv"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func NonNil[T any](value []T) []T {
	if value == nil {
		return []T{}
	}
	return value
}

func StringValue(value any) string {
	text, _ := value.(string)
	return text
}

func PageLimit(c *gin.Context) (int64, int64) {
	page, _ := strconv.ParseInt(c.DefaultQuery("page", "1"), 10, 64)
	limit, _ := strconv.ParseInt(c.DefaultQuery("limit", "20"), 10, 64)
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return page, limit
}

func PageResponse(c *gin.Context, items any, total, page, limit int64) {
	Success(c, 200, gin.H{"items": items, "meta": gin.H{"page": page, "limit": limit, "total": total, "pages": int64(math.Ceil(float64(total) / float64(limit))), "hasNextPage": page*limit < total, "hasPreviousPage": page > 1}})
}

func IDParam(c *gin.Context) (bson.ObjectID, bool) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		Failure(c, 400, "BAD_REQUEST", "Invalid id")
		return bson.NilObjectID, false
	}
	return id, true
}
