package content

import (
	"errors"
	"strings"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type banner struct {
	ID                bson.ObjectID `bson:"_id"`
	Placement         string        `bson:"placement"` // hero | promo
	Eyebrow           string        `bson:"eyebrow"`
	Title             string        `bson:"title"`
	Subtitle          string        `bson:"subtitle"`
	ImageKey          string        `bson:"imageKey"`
	ImageAlt          string        `bson:"imageAlt"`
	CTALabel          string        `bson:"ctaLabel"`
	CTAHref           string        `bson:"ctaHref"`
	SecondaryCTALabel string        `bson:"secondaryCtaLabel"`
	SecondaryCTAHref  string        `bson:"secondaryCtaHref"`
	StartsAt          *time.Time    `bson:"startsAt"`
	EndsAt            *time.Time    `bson:"endsAt"`
	IsActive          bool          `bson:"isActive"`
	Position          int           `bson:"position"`
	CreatedAt         time.Time     `bson:"createdAt"`
	UpdatedAt         time.Time     `bson:"updatedAt"`
}

// live: switched on, and inside its campaign window if it has one.
func (b banner) live(now time.Time) bool {
	return b.IsActive && (b.StartsAt == nil || !now.Before(*b.StartsAt)) && (b.EndsAt == nil || now.Before(*b.EndsAt))
}

func (a *Handler) publicBanner(b banner, now time.Time) gin.H {
	image := ""
	if b.ImageKey != "" {
		image = service.NewStorage(a.cfg).PublicURL(b.ImageKey)
	}
	return gin.H{"id": b.ID.Hex(), "placement": b.Placement, "eyebrow": b.Eyebrow, "title": b.Title, "subtitle": b.Subtitle, "imageUrl": image, "imageAlt": b.ImageAlt, "ctaLabel": b.CTALabel, "ctaHref": b.CTAHref, "secondaryCtaLabel": b.SecondaryCTALabel, "secondaryCtaHref": b.SecondaryCTAHref, "startsAt": b.StartsAt, "endsAt": b.EndsAt, "isActive": b.IsActive, "position": b.Position, "isLive": b.live(now), "createdAt": b.CreatedAt, "updatedAt": b.UpdatedAt}
}

func placementFilter(c *gin.Context) (bson.M, bool) {
	filter := bson.M{}
	if p := c.Query("placement"); p != "" {
		if p != "hero" && p != "promo" {
			httpx.Bad(c, "placement must be hero or promo")
			return nil, false
		}
		filter["placement"] = p
	}
	return filter, true
}

func (a *Handler) findBanners(c *gin.Context, filter bson.M) ([]banner, bool) {
	cur, err := a.collection("banners").Find(c.Request.Context(), filter, options.Find().SetSort(bson.D{{Key: "placement", Value: 1}, {Key: "position", Value: 1}, {Key: "createdAt", Value: 1}}))
	if err != nil {
		httpx.Internal(c, err)
		return nil, false
	}
	rows := []banner{}
	if err = cur.All(c.Request.Context(), &rows); err != nil {
		httpx.Internal(c, err)
		return nil, false
	}
	return rows, true
}

// liveBanners is the storefront read: only banners showing right now.
func (a *Handler) liveBanners(c *gin.Context) {
	filter, ok := placementFilter(c)
	if !ok {
		return
	}
	now := time.Now().UTC()
	filter["isActive"] = true
	filter["$and"] = bson.A{
		bson.M{"$or": bson.A{bson.M{"startsAt": nil}, bson.M{"startsAt": bson.M{"$lte": now}}}},
		bson.M{"$or": bson.A{bson.M{"endsAt": nil}, bson.M{"endsAt": bson.M{"$gt": now}}}},
	}
	rows, ok := a.findBanners(c, filter)
	if !ok {
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, b := range rows {
		out = append(out, a.publicBanner(b, now))
	}
	c.Header("Cache-Control", "public, max-age=60")
	httpx.Success(c, 200, out)
}

func (a *Handler) listBanners(c *gin.Context) {
	filter, ok := placementFilter(c)
	if !ok {
		return
	}
	rows, ok := a.findBanners(c, filter)
	if !ok {
		return
	}
	now := time.Now().UTC()
	out := make([]gin.H, 0, len(rows))
	for _, b := range rows {
		out = append(out, a.publicBanner(b, now))
	}
	httpx.Success(c, 200, out)
}

type bannerInput struct {
	Placement         *string `json:"placement"`
	Eyebrow           *string `json:"eyebrow"`
	Title             *string `json:"title"`
	Subtitle          *string `json:"subtitle"`
	ImageKey          *string `json:"imageKey"`
	ImageAlt          *string `json:"imageAlt"`
	CTALabel          *string `json:"ctaLabel"`
	CTAHref           *string `json:"ctaHref"`
	SecondaryCTALabel *string `json:"secondaryCtaLabel"`
	SecondaryCTAHref  *string `json:"secondaryCtaHref"`
	StartsAt          *string `json:"startsAt"`
	EndsAt            *string `json:"endsAt"`
	IsActive          *bool   `json:"isActive"`
}

// safeHref accepts a path on this shop or an https link. Anything else, such
// as javascript: or a protocol-relative //host, could send a shopper elsewhere.
func safeHref(href string) bool {
	if href == "" {
		return true
	}
	if strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") {
		return true
	}
	return strings.HasPrefix(href, "https://")
}

func optionalTime(raw *string) (*time.Time, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		return nil, err
	}
	t = t.UTC()
	return &t, nil
}

// apply copies the fields that were sent onto b and validates the result.
func (a *Handler) apply(c *gin.Context, b *banner, in bannerInput) error {
	text := func(dst *string, src *string, max int, field string) error {
		if src == nil {
			return nil
		}
		value := strings.TrimSpace(*src)
		if len([]rune(value)) > max {
			return errors.New(field + " is too long")
		}
		*dst = value
		return nil
	}
	for _, f := range []struct {
		dst   *string
		src   *string
		max   int
		field string
	}{
		{&b.Placement, in.Placement, 10, "placement"},
		{&b.Eyebrow, in.Eyebrow, 80, "Eyebrow"},
		{&b.Title, in.Title, 160, "Title"},
		{&b.Subtitle, in.Subtitle, 400, "Subtitle"},
		{&b.ImageAlt, in.ImageAlt, 200, "Image description"},
		{&b.CTALabel, in.CTALabel, 60, "Button label"},
		{&b.CTAHref, in.CTAHref, 500, "Button link"},
		{&b.SecondaryCTALabel, in.SecondaryCTALabel, 60, "Second button label"},
		{&b.SecondaryCTAHref, in.SecondaryCTAHref, 500, "Second button link"},
	} {
		if err := text(f.dst, f.src, f.max, f.field); err != nil {
			return err
		}
	}
	if in.ImageKey != nil {
		key := strings.TrimSpace(*in.ImageKey)
		if key != "" && key != b.ImageKey && !service.NewStorage(a.cfg).Uploaded(c.Request.Context(), key, false) {
			return errors.New("The banner image was not uploaded, or is not a supported image")
		}
		b.ImageKey = key
	}
	if in.StartsAt != nil {
		t, err := optionalTime(in.StartsAt)
		if err != nil {
			return errors.New("startsAt must be an ISO date and time")
		}
		b.StartsAt = t
	}
	if in.EndsAt != nil {
		t, err := optionalTime(in.EndsAt)
		if err != nil {
			return errors.New("endsAt must be an ISO date and time")
		}
		b.EndsAt = t
	}
	if in.IsActive != nil {
		b.IsActive = *in.IsActive
	}
	switch {
	case b.Placement != "hero" && b.Placement != "promo":
		return errors.New("placement must be hero or promo")
	case b.Title == "":
		return errors.New("Title is required")
	case b.ImageKey == "":
		return errors.New("A banner image is required")
	case !safeHref(b.CTAHref) || !safeHref(b.SecondaryCTAHref):
		return errors.New("Links must start with / or https://")
	case (b.CTALabel == "") != (b.CTAHref == ""):
		return errors.New("A button needs both a label and a link")
	case (b.SecondaryCTALabel == "") != (b.SecondaryCTAHref == ""):
		return errors.New("The second button needs both a label and a link")
	case b.StartsAt != nil && b.EndsAt != nil && !b.EndsAt.After(*b.StartsAt):
		return errors.New("The end date must be after the start date")
	}
	return nil
}

func (a *Handler) createBanner(c *gin.Context) {
	var in bannerInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid banner")
		return
	}
	now := time.Now().UTC()
	b := banner{ID: bson.NewObjectID(), IsActive: true, CreatedAt: now, UpdatedAt: now}
	if err := a.apply(c, &b, in); err != nil {
		httpx.Bad(c, err.Error())
		return
	}
	// New banners join the end of their placement's rotation.
	count, err := a.collection("banners").CountDocuments(c.Request.Context(), bson.M{"placement": b.Placement})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	b.Position = int(count)
	if _, err = a.collection("banners").InsertOne(c.Request.Context(), b); err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, 201, a.publicBanner(b, now))
}

func (a *Handler) updateBanner(c *gin.Context) {
	id, ok := httpx.IDParam(c)
	if !ok {
		return
	}
	var in bannerInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid banner")
		return
	}
	ctx := c.Request.Context()
	var b banner
	err := a.collection("banners").FindOne(ctx, bson.M{"_id": id}).Decode(&b)
	if errors.Is(err, mongo.ErrNoDocuments) {
		httpx.NotFound(c, "Banner")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	read := b.UpdatedAt
	if err = a.apply(c, &b, in); err != nil {
		httpx.Bad(c, err.Error())
		return
	}
	b.UpdatedAt = time.Now().UTC()
	// Pinned to the version that was read, so two people editing the same
	// banner cannot silently overwrite each other.
	res, err := a.collection("banners").ReplaceOne(ctx, bson.M{"_id": id, "updatedAt": read}, b)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if res.MatchedCount == 0 {
		httpx.Failure(c, 409, "CONFLICT", "This banner was changed by someone else; reload and try again")
		return
	}
	httpx.Success(c, 200, a.publicBanner(b, b.UpdatedAt))
}

func (a *Handler) deleteBanner(c *gin.Context) {
	id, ok := httpx.IDParam(c)
	if !ok {
		return
	}
	res, err := a.collection("banners").DeleteOne(c.Request.Context(), bson.M{"_id": id})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if res.DeletedCount == 0 {
		httpx.NotFound(c, "Banner")
		return
	}
	c.Status(204)
}

// reorderBanners sets the rotation order: ids in the order they should show.
func (a *Handler) reorderBanners(c *gin.Context) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.IDs) == 0 || len(in.IDs) > 50 {
		httpx.Bad(c, "ids are required")
		return
	}
	models := make([]mongo.WriteModel, 0, len(in.IDs))
	for i, raw := range in.IDs {
		id, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			httpx.Bad(c, "Invalid id")
			return
		}
		models = append(models, mongo.NewUpdateOneModel().SetFilter(bson.M{"_id": id}).SetUpdate(bson.M{"$set": bson.M{"position": i}}))
	}
	if _, err := a.collection("banners").BulkWrite(c.Request.Context(), models); err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Status(204)
}
