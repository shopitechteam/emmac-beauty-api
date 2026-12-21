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

var reviewStatuses = map[string]bool{"pending": true, "published": true, "rejected": true}

func reviewIDParam(c *gin.Context) (bson.ObjectID, bool) {
	id, err := bson.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		httpx.Bad(c, "Invalid review id")
		return bson.NilObjectID, false
	}
	return id, true
}

func (a *Handler) findReview(c *gin.Context, id bson.ObjectID) (review, bool) {
	var r review
	err := a.collection().FindOne(c.Request.Context(), bson.M{"_id": id}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.NotFound(c, "Review")
		return r, false
	}
	if err != nil {
		httpx.Internal(c, err)
		return r, false
	}
	return r, true
}

func (a *Handler) respondAdmin(c *gin.Context, r review) {
	items, err := a.adminReviews(c.Request.Context(), []review{r}, auth.CurrentUser(c).ID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 200, items[0])
}

// setStatus moves one review and records who did it. The product's rating is
// synced by the caller, once per product, after all moves.
func (a *Handler) setStatus(ctx context.Context, r *review, status, note string, by bson.ObjectID) error {
	if r.Status == status && note == "" {
		return nil
	}
	now := time.Now().UTC()
	set := bson.M{"status": status, "moderatedAt": now, "moderatedBy": by, "updatedAt": now}
	if note != "" {
		set["moderationNote"] = note
		r.ModerationNote = note
	}
	if _, err := a.collection().UpdateOne(ctx, bson.M{"_id": r.ID}, bson.M{"$set": set}); err != nil {
		return err
	}
	r.Status = status
	r.UpdatedAt = now
	return nil
}

func (a *Handler) moderate(c *gin.Context) {
	id, ok := reviewIDParam(c)
	if !ok {
		return
	}
	var input struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if c.ShouldBindJSON(&input) != nil || !reviewStatuses[input.Status] {
		httpx.Bad(c, "Invalid review status")
		return
	}
	r, ok := a.findReview(c, id)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if err := a.setStatus(ctx, &r, input.Status, strings.TrimSpace(input.Note), auth.CurrentUser(c).ID); err != nil {
		httpx.Internal(c, err)
		return
	}
	// Repeating the same moderation action also repairs an interrupted rating
	// sync after the review status was already saved.
	if err := a.syncProductRating(ctx, r.Product); err != nil {
		httpx.Internal(c, err)
		return
	}
	a.respondAdmin(c, r)
}

// bulkModerate works through a batch of the queue in one request.
func (a *Handler) bulkModerate(c *gin.Context) {
	var input struct {
		IDs    []string `json:"ids"`
		Status string   `json:"status"`
		Note   string   `json:"note"`
	}
	if c.ShouldBindJSON(&input) != nil || !reviewStatuses[input.Status] || len(input.IDs) == 0 || len(input.IDs) > 100 {
		httpx.Bad(c, "Choose 1 to 100 reviews and a valid status")
		return
	}
	ids := bson.A{}
	for _, raw := range input.IDs {
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			httpx.Bad(c, "Invalid review id")
			return
		}
		ids = append(ids, id)
	}
	ctx := c.Request.Context()
	cur, err := a.collection().Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows := []review{}
	if err = cur.All(ctx, &rows); err != nil {
		httpx.Internal(c, err)
		return
	}
	by := auth.CurrentUser(c).ID
	note := strings.TrimSpace(input.Note)
	products := map[bson.ObjectID]bool{}
	updated := 0
	for i := range rows {
		if rows[i].Status != input.Status {
			updated++
		}
		if err = a.setStatus(ctx, &rows[i], input.Status, note, by); err != nil {
			httpx.Internal(c, err)
			return
		}
		products[rows[i].Product] = true
	}
	for product := range products {
		if err = a.syncProductRating(ctx, product); err != nil {
			httpx.Internal(c, err)
			return
		}
	}
	httpx.Success(c, 200, gin.H{"updated": updated, "matched": len(rows)})
}

// feature pins a published review to the top of its product's list.
func (a *Handler) feature(c *gin.Context) {
	id, ok := reviewIDParam(c)
	if !ok {
		return
	}
	var input struct {
		IsFeatured *bool `json:"isFeatured"`
	}
	if c.ShouldBindJSON(&input) != nil || input.IsFeatured == nil {
		httpx.Bad(c, "isFeatured is required")
		return
	}
	r, ok := a.findReview(c, id)
	if !ok {
		return
	}
	if *input.IsFeatured && r.Status != "published" {
		httpx.Failure(c, 409, "CONFLICT", "Publish this review before featuring it")
		return
	}
	now := time.Now().UTC()
	if _, err := a.collection().UpdateOne(c.Request.Context(), bson.M{"_id": id}, bson.M{"$set": bson.M{"isFeatured": *input.IsFeatured, "updatedAt": now}}); err != nil {
		httpx.Internal(c, err)
		return
	}
	r.IsFeatured, r.UpdatedAt = *input.IsFeatured, now
	a.respondAdmin(c, r)
}

// reply posts the shop's public answer under a review.
func (a *Handler) reply(c *gin.Context) {
	id, ok := reviewIDParam(c)
	if !ok {
		return
	}
	var input struct {
		Comment string `json:"comment"`
	}
	if c.ShouldBindJSON(&input) != nil {
		httpx.Bad(c, "Write a reply")
		return
	}
	comment := strings.TrimSpace(input.Comment)
	if n := len([]rune(comment)); n < 2 || n > 1000 {
		httpx.Bad(c, "A reply must be 2 to 1000 characters")
		return
	}
	r, ok := a.findReview(c, id)
	if !ok {
		return
	}
	now := time.Now().UTC()
	item := reply{ID: bson.NewObjectID(), User: auth.CurrentUser(c).ID, AuthorType: "seller", Comment: comment, CreatedAt: now}
	if _, err := a.collection().UpdateOne(c.Request.Context(), bson.M{"_id": id}, bson.M{"$push": bson.M{"replies": item}, "$inc": bson.M{"replyCount": 1}, "$set": bson.M{"updatedAt": now}}); err != nil {
		httpx.Internal(c, err)
		return
	}
	r.Replies = append(r.Replies, item)
	r.UpdatedAt = now
	a.respondAdmin(c, r)
}

// remove deletes a review for good, for spam or abuse. Rejecting keeps it on
// record; this does not.
func (a *Handler) remove(c *gin.Context) {
	id, ok := reviewIDParam(c)
	if !ok {
		return
	}
	r, ok := a.findReview(c, id)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := a.collection().DeleteOne(ctx, bson.M{"_id": id}); err != nil {
		httpx.Internal(c, err)
		return
	}
	if err := a.syncProductRating(ctx, r.Product); err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Status(204)
}

func (a *Handler) syncProductRating(ctx context.Context, id bson.ObjectID) error {
	stats, err := a.statsFor(ctx, id)
	if err != nil {
		return err
	}
	_, err = a.store.Collection("products").UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"ratingAverage": math.Round(stats.AverageRating*10) / 10, "reviewCount": stats.TotalReviews, "updatedAt": time.Now().UTC()}})
	return err
}
