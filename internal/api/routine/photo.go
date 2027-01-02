package routine

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/jpeg"
	"log/slog"
	"net/http"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const maxPhotoSide = 2000

// decodePhoto accepts a base64 JPEG of a sensible size.
func decodePhoto(value string) ([]byte, bool) {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, false
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(data))
	return data, err == nil && size.Width <= maxPhotoSide && size.Height <= maxPhotoSide
}

// forget removes a photo that no question ended up using.
func (h handler) forget(ctx context.Context, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := h.photos.Delete(ctx, key); err != nil {
		slog.Error("could not delete an unused advisor photo", "error", err)
	}
}

// photoOf finds the photo of one of the caller's own questions.
func (h handler) photoOf(c *gin.Context) (match bson.M, key string, ok bool) {
	filter, valid := record(c)
	if !valid {
		return nil, "", false
	}
	id := c.Param("turn")
	match = bson.M{"_id": filter["_id"], "owner": filter["owner"], "turns.id": id}
	var chat conversation
	err := h.collection().FindOne(c.Request.Context(), match).Decode(&chat)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		httpx.Internal(c, err)
		return nil, "", false
	}
	for _, t := range chat.Turns {
		if t.ID == id && t.PhotoKey != "" {
			return match, t.PhotoKey, true
		}
	}
	httpx.NotFound(c, "Photo")
	return nil, "", false
}

func (h handler) getPhoto(c *gin.Context) {
	_, key, ok := h.photoOf(c)
	if !ok {
		return
	}
	data, err := h.photos.Read(c.Request.Context(), key)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "image/jpeg", data)
}

func (h handler) deletePhoto(c *gin.Context) {
	match, key, ok := h.photoOf(c)
	if !ok {
		return
	}
	// The file goes first: if that fails, the customer can still try again.
	err := h.photos.Delete(c.Request.Context(), key)
	if err == nil {
		_, err = h.collection().UpdateOne(c.Request.Context(), match, bson.M{"$unset": bson.M{"turns.$.photoKey": ""}})
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, http.StatusOK, gin.H{"deleted": true})
}

func photoUnavailable(c *gin.Context, err error) {
	if errors.Is(err, service.ErrStorageUnavailable) {
		httpx.Failure(c, http.StatusServiceUnavailable, "PHOTOS_OFF", "Photos are not available right now. You can describe it in words")
		return
	}
	slog.Error("could not save an advisor photo", "error", err)
	httpx.Failure(c, http.StatusServiceUnavailable, "PHOTO_NOT_SAVED", "Your photo could not be uploaded. Please try again")
}
