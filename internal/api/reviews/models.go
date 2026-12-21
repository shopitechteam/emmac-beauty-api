package reviews

import (
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type reply struct {
	ID         bson.ObjectID `bson:"_id"`
	User       bson.ObjectID `bson:"user"`
	AuthorType string        `bson:"authorType"`
	Comment    string        `bson:"comment"`
	LikeCount  int           `bson:"likeCount"`
	CreatedAt  time.Time     `bson:"createdAt"`
}
type review struct {
	ID               bson.ObjectID   `bson:"_id"`
	Product          bson.ObjectID   `bson:"product"`
	User             bson.ObjectID   `bson:"user"`
	Order            bson.ObjectID   `bson:"order"`
	Rating           int             `bson:"rating"`
	Comment          string          `bson:"comment"`
	ImageKeys        []string        `bson:"imageKeys"`
	VideoKeys        []string        `bson:"videoKeys"`
	VerifiedPurchase bool            `bson:"verifiedPurchase"`
	Status           string          `bson:"status"`
	IsFeatured       bool            `bson:"isFeatured"`
	Likes            []bson.ObjectID `bson:"likes"`
	Dislikes         []bson.ObjectID `bson:"dislikes"`
	LikeCount        int             `bson:"likeCount"`
	DislikeCount     int             `bson:"dislikeCount"`
	HelpfulScore     int             `bson:"helpfulScore"`
	Replies          []reply         `bson:"replies"`
	ReplyCount       int             `bson:"replyCount"`
	IsEdited         bool            `bson:"isEdited"`
	ModerationNote   string          `bson:"moderationNote,omitempty"`
	CreatedAt        time.Time       `bson:"createdAt"`
	UpdatedAt        time.Time       `bson:"updatedAt"`
}

func containsID(ids []bson.ObjectID, id bson.ObjectID) bool {
	for _, value := range ids {
		if value == id {
			return true
		}
	}
	return false
}

func author(u domain.User) gin.H {
	name := u.FirstName
	if u.LastName != "" {
		name += " " + u.LastName[:1] + "."
	}
	if name == "" {
		name = "Emmac shopper"
	}
	return gin.H{"id": u.ID.Hex(), "name": name, "familyName": u.LastName, "picture": ""}
}

func (a *Handler) publicReview(r review, users map[bson.ObjectID]domain.User, current bson.ObjectID) gin.H {
	u := users[r.User]
	images := make([]string, 0, len(r.ImageKeys))
	videos := make([]string, 0, len(r.VideoKeys))
	storage := service.NewStorage(a.cfg)
	for _, key := range r.ImageKeys {
		if key != "" {
			images = append(images, storage.PublicURL(key))
		}
	}
	for _, key := range r.VideoKeys {
		if key != "" {
			videos = append(videos, storage.PublicURL(key))
		}
	}
	replies := make([]gin.H, 0, len(r.Replies))
	for _, item := range r.Replies {
		who := author(users[item.User])
		if item.AuthorType == "seller" {
			// Staff answer as the shop, not under their own names.
			who = gin.H{"id": "", "name": "Emmac Beauty", "familyName": "", "picture": ""}
		}
		replies = append(replies, gin.H{"id": item.ID.Hex(), "userId": item.User.Hex(), "userType": item.AuthorType, "comment": item.Comment, "likes": item.LikeCount, "likeCount": item.LikeCount, "isEdited": false, "userHasLiked": false, "createdAt": item.CreatedAt, "user": who})
	}
	return gin.H{"id": r.ID.Hex(), "productId": r.Product.Hex(), "userId": r.User.Hex(), "rating": r.Rating, "comment": r.Comment, "verifiedPurchase": r.VerifiedPurchase, "isFeatured": r.IsFeatured, "images": images, "videos": videos, "hasMedia": len(images)+len(videos) > 0, "likes": r.LikeCount, "dislikes": r.DislikeCount, "likeCount": r.LikeCount, "dislikeCount": r.DislikeCount, "helpfulScore": r.HelpfulScore, "userHasLiked": current != bson.NilObjectID && containsID(r.Likes, current), "userHasDisliked": current != bson.NilObjectID && containsID(r.Dislikes, current), "replies": replies, "replyCount": len(replies), "isEdited": r.IsEdited, "status": r.Status, "createdAt": r.CreatedAt, "updatedAt": r.UpdatedAt, "user": author(u)}
}
