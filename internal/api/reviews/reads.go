package reviews

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func productID(c *gin.Context) (bson.ObjectID, bool) {
	id, err := bson.ObjectIDFromHex(c.Param("productId"))
	if err != nil {
		httpx.Bad(c, "Invalid productId")
		return bson.NilObjectID, false
	}
	return id, true
}

func (a *Handler) listProduct(c *gin.Context) {
	id, ok := productID(c)
	if !ok {
		return
	}
	filter := bson.M{"product": id, "status": "published"}
	if raw := c.Query("rating"); raw != "" {
		rating, err := strconv.Atoi(raw)
		if err != nil || rating < 1 || rating > 5 {
			httpx.Bad(c, "Invalid rating")
			return
		}
		filter["rating"] = rating
	}
	if c.Query("withPhotos") == "true" {
		filter["imageKeys.0"] = bson.M{"$exists": true}
	}
	if c.Query("verifiedOnly") == "true" {
		filter["verifiedPurchase"] = true
	}
	page, limit := httpx.PageLimit(c)
	total, err := a.collection().CountDocuments(c.Request.Context(), filter)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	sort := bson.D{{Key: "isFeatured", Value: -1}, {Key: "createdAt", Value: -1}}
	switch c.DefaultQuery("sort", "recent") {
	case "recent":
	case "oldest":
		sort = bson.D{{Key: "isFeatured", Value: -1}, {Key: "createdAt", Value: 1}}
	case "helpful":
		sort = bson.D{{Key: "isFeatured", Value: -1}, {Key: "helpfulScore", Value: -1}, {Key: "createdAt", Value: -1}}
	case "rating_high":
		sort = bson.D{{Key: "isFeatured", Value: -1}, {Key: "rating", Value: -1}, {Key: "createdAt", Value: -1}}
	case "rating_low":
		sort = bson.D{{Key: "isFeatured", Value: -1}, {Key: "rating", Value: 1}, {Key: "createdAt", Value: -1}}
	default:
		httpx.Bad(c, "Invalid sort")
		return
	}
	cur, err := a.collection().Find(c.Request.Context(), filter, options.Find().SetSort(sort).SetSkip((page-1)*limit).SetLimit(limit))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	defer cur.Close(c.Request.Context())
	rows := []review{}
	if err = cur.All(c.Request.Context(), &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	users, err := a.usersFor(c.Request.Context(), rows)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	current := auth.CurrentUser(c).ID
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, a.publicReview(r, users, current))
	}
	httpx.PageResponse(c, items, total, page, limit)
}

func (a *Handler) usersFor(ctx context.Context, rows []review) (map[bson.ObjectID]domain.User, error) {
	users := map[bson.ObjectID]domain.User{}
	ids := bson.A{}
	seen := map[bson.ObjectID]bool{}
	for _, r := range rows {
		if !seen[r.User] {
			ids = append(ids, r.User)
			seen[r.User] = true
		}
		for _, reply := range r.Replies {
			if !seen[reply.User] {
				ids = append(ids, reply.User)
				seen[reply.User] = true
			}
		}
	}
	if len(ids) == 0 {
		return users, nil
	}
	cur, err := a.store.Collection("users").Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, options.Find().SetProjection(bson.M{"firstName": 1, "lastName": 1}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var u domain.User
		if err = cur.Decode(&u); err != nil {
			return nil, err
		}
		users[u.ID] = u
	}
	return users, cur.Err()
}

type stats struct {
	ProductID            string  `json:"productId"`
	AverageRating        float64 `json:"averageRating"`
	TotalReviews         int     `json:"totalReviews"`
	OneStar              int     `json:"oneStar"`
	TwoStars             int     `json:"twoStars"`
	ThreeStars           int     `json:"threeStars"`
	FourStars            int     `json:"fourStars"`
	FiveStars            int     `json:"fiveStars"`
	OneStarPercentage    int     `json:"oneStarPercentage"`
	TwoStarsPercentage   int     `json:"twoStarsPercentage"`
	ThreeStarsPercentage int     `json:"threeStarsPercentage"`
	FourStarsPercentage  int     `json:"fourStarsPercentage"`
	FiveStarsPercentage  int     `json:"fiveStarsPercentage"`
	VerifiedCount        int     `json:"verifiedCount"`
	WithPhotos           int     `json:"withPhotos"`
	RecommendPercent     int     `json:"recommendPercent"`
}

func (a *Handler) statsFor(ctx context.Context, id bson.ObjectID) (stats, error) {
	result := stats{ProductID: id.Hex()}
	cur, err := a.collection().Find(ctx, bson.M{"product": id, "status": "published"}, options.Find().SetProjection(bson.M{"rating": 1, "verifiedPurchase": 1, "imageKeys": 1}))
	if err != nil {
		return result, err
	}
	defer cur.Close(ctx)
	counts := [6]int{}
	sum, recommended := 0, 0
	for cur.Next(ctx) {
		var r review
		if err = cur.Decode(&r); err != nil {
			return result, err
		}
		if r.Rating < 1 || r.Rating > 5 {
			continue
		}
		counts[r.Rating]++
		result.TotalReviews++
		sum += r.Rating
		if r.Rating >= 4 {
			recommended++
		}
		if r.VerifiedPurchase {
			result.VerifiedCount++
		}
		if len(r.ImageKeys) > 0 {
			result.WithPhotos++
		}
	}
	if err = cur.Err(); err != nil {
		return result, err
	}
	result.OneStar, result.TwoStars, result.ThreeStars, result.FourStars, result.FiveStars = counts[1], counts[2], counts[3], counts[4], counts[5]
	if result.TotalReviews > 0 {
		n := float64(result.TotalReviews)
		result.AverageRating = float64(sum) / n
		result.OneStarPercentage = int(math.Round(float64(counts[1]) * 100 / n))
		result.TwoStarsPercentage = int(math.Round(float64(counts[2]) * 100 / n))
		result.ThreeStarsPercentage = int(math.Round(float64(counts[3]) * 100 / n))
		result.FourStarsPercentage = int(math.Round(float64(counts[4]) * 100 / n))
		result.FiveStarsPercentage = int(math.Round(float64(counts[5]) * 100 / n))
		result.RecommendPercent = int(math.Round(float64(recommended) * 100 / n))
	}
	return result, nil
}

func (a *Handler) productStats(c *gin.Context) {
	id, ok := productID(c)
	if !ok {
		return
	}
	result, err := a.statsFor(c.Request.Context(), id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, result)
}

func (a *Handler) hasPurchased(ctx context.Context, user, product bson.ObjectID) (bool, error) {
	n, err := a.store.Collection("orders").CountDocuments(ctx, bson.M{"user": user, "items.product": product, "$or": bson.A{bson.M{"payment.status": "paid"}, bson.M{"status": bson.M{"$in": bson.A{"shipped", "delivered"}}}}})
	return n > 0, err
}

func (a *Handler) eligibility(c *gin.Context) {
	id, ok := productID(c)
	if !ok {
		return
	}
	u := auth.CurrentUser(c)
	if u.ID == bson.NilObjectID {
		httpx.Success(c, 200, gin.H{"canReview": false, "reason": "unauthenticated", "hasPurchased": false})
		return
	}
	purchased, err := a.hasPurchased(c.Request.Context(), u.ID, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	var existing review
	err = a.collection().FindOne(c.Request.Context(), bson.M{"product": id, "user": u.ID}).Decode(&existing)
	if err == nil {
		reason := "already-reviewed"
		if existing.Status == "pending" {
			reason = "awaiting-moderation"
		}
		if existing.Status == "rejected" {
			reason = "rejected"
		}
		httpx.Success(c, 200, gin.H{"canReview": false, "reason": reason, "hasPurchased": purchased, "existingReviewId": existing.ID.Hex(), "existingRating": existing.Rating, "existingComment": existing.Comment})
		return
	}
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, gin.H{"canReview": true, "reason": "ok", "hasPurchased": purchased})
}

// listAdmin is the moderation queue: every status, with the product each
// review belongs to, since the queue mixes products together.
func (a *Handler) listAdmin(c *gin.Context) {
	filter := bson.M{}
	if status := c.Query("status"); status != "" {
		if status != "pending" && status != "published" && status != "rejected" {
			httpx.Bad(c, "Invalid review status")
			return
		}
		filter["status"] = status
	}
	if raw := c.Query("productId"); raw != "" {
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			httpx.Bad(c, "Invalid productId")
			return
		}
		filter["product"] = id
	}
	if raw := c.Query("rating"); raw != "" {
		rating, err := strconv.Atoi(raw)
		if err != nil || rating < 1 || rating > 5 {
			httpx.Bad(c, "Invalid rating")
			return
		}
		filter["rating"] = rating
	}
	if c.Query("verifiedOnly") == "true" {
		filter["verifiedPurchase"] = true
	}
	if c.Query("withPhotos") == "true" {
		filter["imageKeys.0"] = bson.M{"$exists": true}
	}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		filter["comment"] = bson.M{"$regex": regexp.QuoteMeta(q), "$options": "i"}
	}
	sort := bson.D{{Key: "createdAt", Value: -1}}
	switch c.DefaultQuery("sort", "recent") {
	case "recent":
	case "oldest":
		sort = bson.D{{Key: "createdAt", Value: 1}}
	case "helpful":
		sort = bson.D{{Key: "helpfulScore", Value: -1}, {Key: "createdAt", Value: -1}}
	case "rating_high":
		sort = bson.D{{Key: "rating", Value: -1}, {Key: "createdAt", Value: -1}}
	case "rating_low":
		sort = bson.D{{Key: "rating", Value: 1}, {Key: "createdAt", Value: -1}}
	case "photos":
		filter["imageKeys.0"] = bson.M{"$exists": true}
	default:
		httpx.Bad(c, "Invalid sort")
		return
	}
	ctx := c.Request.Context()
	page, limit := httpx.PageLimit(c)
	total, err := a.collection().CountDocuments(ctx, filter)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cur, err := a.collection().Find(ctx, filter, options.Find().SetSort(sort).SetSkip((page-1)*limit).SetLimit(limit))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	defer cur.Close(ctx)
	rows := []review{}
	if err = cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	items, err := a.adminReviews(ctx, rows, auth.CurrentUser(c).ID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.PageResponse(c, items, total, page, limit)
}

// adminReviews renders reviews with their authors and products attached.
func (a *Handler) adminReviews(ctx context.Context, rows []review, current bson.ObjectID) ([]gin.H, error) {
	users, err := a.usersFor(ctx, rows)
	if err != nil {
		return nil, err
	}
	ids := bson.A{}
	for _, r := range rows {
		ids = append(ids, r.Product)
	}
	products := map[bson.ObjectID]gin.H{}
	if len(ids) > 0 {
		cur, err := a.store.Collection("products").Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, options.Find().SetProjection(bson.M{"name": 1, "slug": 1}))
		if err != nil {
			return nil, err
		}
		var found []struct {
			ID   bson.ObjectID `bson:"_id"`
			Name string        `bson:"name"`
			Slug string        `bson:"slug"`
		}
		if err = cur.All(ctx, &found); err != nil {
			return nil, err
		}
		for _, p := range found {
			products[p.ID] = gin.H{"id": p.ID.Hex(), "name": p.Name, "slug": p.Slug}
		}
	}
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		item := a.publicReview(r, users, current)
		if p, ok := products[r.Product]; ok {
			item["product"] = p
		} else {
			item["product"] = gin.H{"id": r.Product.Hex(), "name": "Deleted product", "slug": ""}
		}
		item["moderationNote"] = r.ModerationNote
		items = append(items, item)
	}
	return items, nil
}

func (a *Handler) counts(c *gin.Context) {
	ctx := c.Request.Context()
	cur, err := a.collection().Aggregate(ctx, mongo.Pipeline{{{Key: "$group", Value: bson.M{"_id": "$status", "n": bson.M{"$sum": 1}}}}})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	var rows []struct {
		ID string `bson:"_id"`
		N  int    `bson:"n"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	out := gin.H{"pending": 0, "published": 0, "rejected": 0, "total": 0}
	total := 0
	for _, r := range rows {
		out[r.ID] = r.N
		total += r.N
	}
	out["total"] = total
	httpx.Success(c, 200, out)
}
