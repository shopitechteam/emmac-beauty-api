package reviews

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func (a *Handler) create(c *gin.Context) {
	var input struct {
		ProductID string   `json:"productId"`
		Rating    int      `json:"rating"`
		Comment   string   `json:"comment"`
		ImageKeys []string `json:"imageKeys"`
	}
	if c.ShouldBindJSON(&input) != nil {
		httpx.Bad(c, "Invalid review")
		return
	}
	product, err := bson.ObjectIDFromHex(input.ProductID)
	if err != nil || input.Rating < 1 || input.Rating > 5 {
		httpx.Bad(c, "Choose a product and a rating from 1 to 5")
		return
	}
	input.Comment = strings.TrimSpace(input.Comment)
	if len([]rune(input.Comment)) < 10 || len([]rune(input.Comment)) > 2000 {
		httpx.Bad(c, "Review must be 10 to 2000 characters")
		return
	}
	ctx := c.Request.Context()
	if len(input.ImageKeys) > 4 {
		httpx.Bad(c, "At most four review photos are allowed")
		return
	}
	storage := service.NewStorage(a.cfg)
	for _, key := range input.ImageKeys {
		if !strings.HasPrefix(key, "reviews/") || !storage.Uploaded(ctx, key, false) {
			httpx.Bad(c, "Review photo was not uploaded")
			return
		}
	}
	count, err := a.store.Collection("products").CountDocuments(ctx, bson.M{"_id": product, "status": "active"})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if count == 0 {
		httpx.NotFound(c, "Product")
		return
	}
	u := auth.CurrentUser(c)
	purchased, err := a.hasPurchased(ctx, u.ID, product)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	status := "pending"
	if purchased {
		status = "published"
	}
	now := time.Now().UTC()
	r := review{ID: bson.NewObjectID(), Product: product, User: u.ID, Rating: input.Rating, Comment: input.Comment, VerifiedPurchase: purchased, Status: status, ImageKeys: input.ImageKeys, VideoKeys: []string{}, Likes: []bson.ObjectID{}, Dislikes: []bson.ObjectID{}, Replies: []reply{}, CreatedAt: now, UpdatedAt: now}
	_, err = a.collection().InsertOne(ctx, r)
	if mongo.IsDuplicateKeyError(err) {
		httpx.Failure(c, 409, "CONFLICT", "You have already reviewed this product")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if status == "published" {
		if err = a.syncProductRating(ctx, product); err != nil {
			httpx.Internal(c, err)
			return
		}
	}
	httpx.Success(c, 201, a.publicReview(r, map[bson.ObjectID]domain.User{u.ID: u}, u.ID))
}

func without(ids []bson.ObjectID, id bson.ObjectID) []bson.ObjectID {
	out := make([]bson.ObjectID, 0, len(ids))
	for _, value := range ids {
		if value != id {
			out = append(out, value)
		}
	}
	return out
}

func (a *Handler) vote(like bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := bson.ObjectIDFromHex(c.Param("id"))
		if err != nil {
			httpx.Bad(c, "Invalid review id")
			return
		}
		ctx := c.Request.Context()
		var r review
		err = a.collection().FindOne(ctx, bson.M{"_id": id, "status": "published"}).Decode(&r)
		if errors.Is(err, mongo.ErrNoDocuments) {
			httpx.NotFound(c, "Review")
			return
		}
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		u := auth.CurrentUser(c)
		if like {
			if containsID(r.Likes, u.ID) {
				r.Likes = without(r.Likes, u.ID)
			} else {
				r.Likes = append(r.Likes, u.ID)
				r.Dislikes = without(r.Dislikes, u.ID)
			}
		} else {
			if containsID(r.Dislikes, u.ID) {
				r.Dislikes = without(r.Dislikes, u.ID)
			} else {
				r.Dislikes = append(r.Dislikes, u.ID)
				r.Likes = without(r.Likes, u.ID)
			}
		}
		r.LikeCount = len(r.Likes)
		r.DislikeCount = len(r.Dislikes)
		r.HelpfulScore = r.LikeCount - r.DislikeCount
		now := time.Now().UTC()
		res, err := a.collection().UpdateOne(ctx, bson.M{"_id": id, "updatedAt": r.UpdatedAt}, bson.M{"$set": bson.M{"likes": r.Likes, "dislikes": r.Dislikes, "likeCount": r.LikeCount, "dislikeCount": r.DislikeCount, "helpfulScore": r.HelpfulScore, "updatedAt": now}})
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if res.ModifiedCount == 0 {
			httpx.Failure(c, 409, "CONFLICT", "Review changed; please try again")
			return
		}
		r.UpdatedAt = now
		users, err := a.usersFor(ctx, []review{r})
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		httpx.Success(c, 200, a.publicReview(r, users, u.ID))
	}
}

func (a *Handler) moderate(c *gin.Context) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		httpx.Bad(c, "Invalid review id")
		return
	}
	var input struct {
		Status string `json:"status"`
	}
	if c.ShouldBindJSON(&input) != nil || (input.Status != "published" && input.Status != "rejected" && input.Status != "pending") {
		httpx.Bad(c, "Invalid review status")
		return
	}
	ctx := c.Request.Context()
	var r review
	err = a.collection().FindOne(ctx, bson.M{"_id": id}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.NotFound(c, "Review")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if r.Status != input.Status {
		now := time.Now().UTC()
		_, err = a.collection().UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"status": input.Status, "moderatedAt": now, "moderatedBy": auth.CurrentUser(c).ID, "updatedAt": now}})
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		r.Status = input.Status
		r.UpdatedAt = now
	}
	// Repeating the same moderation action also repairs an interrupted rating
	// sync after the review status was already saved.
	if err = a.syncProductRating(ctx, r.Product); err != nil {
		httpx.Internal(c, err)
		return
	}
	users, err := a.usersFor(ctx, []review{r})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, a.publicReview(r, users, auth.CurrentUser(c).ID))
}

func (a *Handler) syncProductRating(ctx context.Context, id bson.ObjectID) error {
	stats, err := a.statsFor(ctx, id)
	if err != nil {
		return err
	}
	_, err = a.store.Collection("products").UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"ratingAverage": math.Round(stats.AverageRating*10) / 10, "reviewCount": stats.TotalReviews, "updatedAt": time.Now().UTC()}})
	return err
}
