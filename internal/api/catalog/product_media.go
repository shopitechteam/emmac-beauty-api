package catalog

import (
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const maxVariantImages = 12

// setVariantMedia replaces one variant's photos (in display order; the first
// is the cover), video and video poster, and touches nothing else on the
// product. Keys already on the product are trusted; new ones must have been
// uploaded through a signed upload. Removed files stay in storage, so an
// undo or another variant using the same photo still works.
func (a *Handler) setVariantMedia(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	variantID, err := bson.ObjectIDFromHex(c.Param("variantId"))
	if err != nil {
		bad(c, "Invalid variant id")
		return
	}
	var in struct {
		ImageKeys      []string `json:"imageKeys"`
		VideoKey       string   `json:"videoKey"`
		VideoPosterKey string   `json:"videoPosterKey"`
	}
	if c.ShouldBindJSON(&in) != nil || in.ImageKeys == nil {
		bad(c, "Send imageKeys (an empty list removes every photo)")
		return
	}
	var p Product
	err = a.collection("products").FindOne(c.Request.Context(), bson.M{"_id": id, "variants._id": variantID}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		notFound(c, "Variant")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	known := map[string]bool{}
	for _, v := range p.Variants {
		for _, key := range v.ImageKeys {
			known[key] = true
		}
		known[v.VideoKey], known[v.VideoPosterKey] = true, true
	}
	delete(known, "")
	keys, seen := []string{}, map[string]bool{}
	for _, key := range in.ImageKeys {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	if len(keys) > maxVariantImages {
		bad(c, "A variant can have up to 12 photos")
		return
	}
	video, poster := strings.TrimSpace(in.VideoKey), strings.TrimSpace(in.VideoPosterKey)
	if poster != "" && video == "" {
		bad(c, "A video poster needs a video")
		return
	}
	check := func(key string, isVideo bool) bool {
		if key == "" || known[key] {
			return true
		}
		return a.checkKey(c, key, isVideo) == nil
	}
	for _, key := range keys {
		if !check(key, false) {
			bad(c, "A photo was not uploaded, or is not a JPEG, PNG, WebP or AVIF under 8 MB")
			return
		}
	}
	if !check(video, true) || !check(poster, false) {
		bad(c, "The video or its poster was not uploaded, or has an invalid type or size")
		return
	}
	res, err := a.collection("products").UpdateOne(c.Request.Context(), bson.M{"_id": id, "variants._id": variantID}, bson.M{"$set": bson.M{
		"variants.$.imageKeys":      keys,
		"variants.$.videoKey":       video,
		"variants.$.videoPosterKey": poster,
		"updatedAt":                 time.Now().UTC(),
	}})
	if err != nil {
		internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		notFound(c, "Variant")
		return
	}
	a.getProductByID(c)
}
