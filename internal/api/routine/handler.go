package routine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const maxTurns = 400

var (
	chatID      = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
	turnID      = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	productPath = regexp.MustCompile(`^/products/[a-z0-9-]+$`)
)

type conversation struct {
	ID        string    `bson:"_id" json:"id"`
	Owner     string    `bson:"owner" json:"-"`
	Title     string    `bson:"title" json:"title"`
	Audience  string    `bson:"audience,omitempty" json:"audience,omitempty"`
	UpdatedAt time.Time `bson:"updatedAt" json:"updatedAt"`
	Pending   string    `bson:"pending,omitempty" json:"pending,omitempty"`
	Turns     []turn    `bson:"turns" json:"turns,omitempty"`
	Imported  bool      `bson:"imported,omitempty" json:"-"`
}

type turn struct {
	ID   string `bson:"id" json:"id"`
	Text string `bson:"text" json:"text"`
	// PhotoKey is where the photo sent with the question is stored. Clients
	// only learn that there is one, and read it through getPhoto.
	PhotoKey string `bson:"photoKey,omitempty" json:"-"`
	Photo    bool   `bson:"-" json:"photo,omitempty"`
	Reply    *reply `bson:"reply,omitempty" json:"reply,omitempty"`
}

type product struct {
	Name   string `bson:"name" json:"name"`
	Href   string `bson:"href" json:"href"`
	Price  string `bson:"price,omitempty" json:"price,omitempty"`
	Reason string `bson:"reason,omitempty" json:"reason,omitempty"`
}

type routineStep struct {
	When    string   `bson:"when" json:"when"`
	Title   string   `bson:"title" json:"title"`
	Why     string   `bson:"why" json:"why"`
	Product *product `bson:"product,omitempty" json:"product,omitempty"`
}

type routineCard struct {
	Title string        `bson:"title" json:"title"`
	Intro string        `bson:"intro" json:"intro"`
	Steps []routineStep `bson:"steps" json:"steps"`
}

type reply struct {
	Message     string       `bson:"message" json:"message"`
	Suggestions []string     `bson:"suggestions" json:"suggestions"`
	Products    []product    `bson:"products" json:"products"`
	Routine     *routineCard `bson:"routine,omitempty" json:"routine,omitempty"`
}

type handler struct {
	store  *repository.Store
	photos service.PrivatePhotos
}

func Register(v *gin.RouterGroup, store *repository.Store, photos service.PrivatePhotos, identity *auth.Handler, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	h := handler{store: store, photos: photos}
	require := identity.Require()
	g := v.Group("/routine/chats", func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		if c.GetHeader("Authorization") != "" {
			require(c)
			return
		}
		if guestOwner(c) == "" {
			httpx.Failure(c, http.StatusUnauthorized, "UNAUTHORIZED", "Open the Beauty Advisor to start a session")
			return
		}
		c.Next()
	})
	// Reading a chat with its latest context comes just before each paid AI
	// answer, so that is where answers are limited: per minute, and per day.
	answers := func(limit gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			if c.Query("context") == "latest" {
				limit(c)
			}
		}
	}
	g.GET("", h.list)
	g.POST("/claim", rateLimit("routine-claim", 10, time.Minute), h.claim)
	g.GET("/:id",
		answers(rateLimit("routine-answer", 10, time.Minute)),
		answers(rateLimit("routine-answer-day", 100, 24*time.Hour)),
		h.get)
	g.POST("/:id/import", rateLimit("routine-import", 60, time.Minute), h.importChat)
	g.PUT("/:id/turns/:turn", rateLimit("routine-write", 30, time.Minute), h.saveQuestion)
	g.PATCH("/:id/turns/:turn", h.saveReply)
	g.GET("/:id/turns/:turn/photo", h.getPhoto)
	g.DELETE("/:id/turns/:turn/photo", h.deletePhoto)
}

func guestOwner(c *gin.Context) string {
	token, err := hex.DecodeString(c.GetHeader("X-Routine-Guest"))
	if err != nil || len(token) != 32 {
		return ""
	}
	sum := sha256.Sum256(token)
	return "guest:" + hex.EncodeToString(sum[:])
}

func owner(c *gin.Context) string {
	if id := auth.CurrentUser(c).ID; !id.IsZero() {
		return "user:" + id.Hex()
	}
	return guestOwner(c)
}

func (h handler) collection() *mongo.Collection { return h.store.Collection("routine_chats") }

func (h handler) list(c *gin.Context) {
	page, limit := httpx.PageLimit(c)
	if page > 1_000_000 {
		httpx.Bad(c, "Invalid page")
		return
	}
	ctx := c.Request.Context()
	filter := bson.M{"owner": owner(c)}
	cur, err := h.collection().Find(ctx, filter, options.Find().
		SetSort(bson.D{{Key: "updatedAt", Value: -1}, {Key: "_id", Value: -1}}).
		SetProjection(bson.M{"turns": 0}).SetSkip((page-1)*limit).SetLimit(limit+1))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	chats := []conversation{}
	if err := cur.All(ctx, &chats); err != nil {
		httpx.Internal(c, err)
		return
	}
	more := int64(len(chats)) > limit
	if more {
		chats = chats[:limit]
	}
	signedIn := !auth.CurrentUser(c).ID.IsZero()
	hasGuestChats := false
	if guest := guestOwner(c); signedIn && guest != "" {
		err := h.collection().FindOne(ctx, bson.M{"owner": guest}, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			httpx.Internal(c, err)
			return
		}
		hasGuestChats = err == nil
	}
	httpx.Success(c, http.StatusOK, gin.H{"items": chats, "hasMore": more, "signedIn": signedIn, "hasGuestChats": hasGuestChats})
}

func (h handler) claim(c *gin.Context) {
	guest := guestOwner(c)
	if auth.CurrentUser(c).ID.IsZero() || guest == "" {
		httpx.Failure(c, http.StatusForbidden, "FORBIDDEN", "Sign in on the device with your guest chats")
		return
	}
	_, err := h.collection().UpdateMany(c.Request.Context(), bson.M{"owner": guest}, bson.M{"$set": bson.M{"owner": owner(c)}})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, http.StatusOK, gin.H{"saved": true})
}

func record(c *gin.Context) (bson.M, bool) {
	id := c.Param("id")
	if !chatID.MatchString(id) {
		httpx.Bad(c, "Invalid conversation ID")
		return nil, false
	}
	return bson.M{"_id": id, "owner": owner(c)}, true
}

func (h handler) read(c *gin.Context, filter bson.M) (conversation, error) {
	var chat conversation
	projection := bson.M{}
	if c.Query("context") == "latest" {
		projection["turns"] = bson.M{"$slice": -16}
	}
	err := h.collection().FindOne(c.Request.Context(), filter, options.FindOne().SetProjection(projection)).Decode(&chat)
	return chat, err
}

func writeChat(c *gin.Context, chat conversation, err error) {
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
		httpx.NotFound(c, "Conversation")
	case err != nil:
		httpx.Internal(c, err)
	default:
		for i := range chat.Turns {
			chat.Turns[i].Photo = chat.Turns[i].PhotoKey != ""
		}
		httpx.Success(c, http.StatusOK, chat)
	}
}

func (h handler) get(c *gin.Context) {
	if filter, ok := record(c); ok {
		chat, err := h.read(c, filter)
		writeChat(c, chat, err)
	}
}

func validAudience(value string) bool { return value == "" || value == "him" || value == "her" }

func validText(value string) bool {
	return strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= 800
}

func makeTitle(text string) string {
	title := []rune(strings.Join(strings.Fields(text), " "))
	return string(title[:min(80, len(title))])
}

// asked reports whether the chat already holds this question.
func asked(chat conversation, entry turn) bool {
	for _, saved := range chat.Turns {
		if saved.ID == entry.ID && saved.Text == entry.Text {
			return true
		}
	}
	return false
}

func (h handler) saveQuestion(c *gin.Context) {
	filter, ok := record(c)
	if !ok {
		return
	}
	id := c.Param("turn")
	var input struct {
		Text     string `json:"text"`
		Audience string `json:"audience"`
		Create   bool   `json:"create"`
		Photo    string `json:"photo"` // base64 JPEG, optional
	}
	if c.ShouldBindJSON(&input) != nil || !turnID.MatchString(id) || !validText(input.Text) || !validAudience(input.Audience) {
		httpx.Bad(c, "Enter a question of up to 800 characters")
		return
	}
	entry := turn{ID: id, Text: strings.TrimSpace(input.Text)}
	now := time.Now().UTC()
	ctx := c.Request.Context()
	keep := func(conversation) {}
	if input.Photo != "" {
		data, ok := decodePhoto(input.Photo)
		if !ok {
			httpx.Bad(c, "This photo could not be used. Try another one")
			return
		}
		// A repeated request must not upload the photo twice.
		if chat, err := h.read(c, filter); err == nil && asked(chat, entry) {
			writeChat(c, chat, nil)
			return
		}
		key, err := h.photos.Save(ctx, "advisor", data)
		if err != nil {
			photoUnavailable(c, err)
			return
		}
		entry.PhotoKey = key
		kept := false
		defer func() {
			if !kept {
				h.forget(ctx, key)
			}
		}()
		keep = func(chat conversation) {
			for _, t := range chat.Turns {
				kept = kept || t.PhotoKey == key
			}
		}
	}
	lastSlot := "turns." + strconv.Itoa(maxTurns-1)
	match := bson.M{"_id": filter["_id"], "owner": filter["owner"], "pending": bson.M{"$exists": false}, "turns.id": bson.M{"$ne": id}, lastSlot: bson.M{"$exists": false}}
	update := bson.M{"$push": bson.M{"turns": entry}, "$set": bson.M{"pending": id, "updatedAt": now}}
	result, err := h.collection().UpdateOne(ctx, match, update)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if result.MatchedCount == 0 && input.Create {
		chat := conversation{ID: c.Param("id"), Owner: owner(c), Title: makeTitle(entry.Text), Audience: input.Audience, UpdatedAt: now, Pending: id, Turns: []turn{entry}}
		if _, err := h.collection().InsertOne(ctx, chat); err != nil && !mongo.IsDuplicateKeyError(err) {
			httpx.Internal(c, err)
			return
		}
	}
	chat, err := h.read(c, filter)
	if err == nil {
		keep(chat)
		if asked(chat, entry) {
			writeChat(c, chat, nil)
			return
		}
		if len(chat.Turns) >= maxTurns {
			httpx.Failure(c, http.StatusConflict, "CHAT_FULL", "This conversation is full. Start a new chat to continue")
			return
		}
		httpx.Failure(c, http.StatusConflict, "CHAT_CHANGED", "This conversation has changed. Reopen it before sending another question")
		return
	}
	writeChat(c, chat, err)
}

func validateReply(in *reply) bool {
	data, err := json.Marshal(in)
	if err != nil || len(data) > 20_000 || strings.TrimSpace(in.Message) == "" ||
		len(in.Suggestions) > 3 || len(in.Products) > 3 {
		return false
	}
	for _, item := range in.Products {
		if !productPath.MatchString(item.Href) {
			return false
		}
	}
	if in.Routine != nil {
		if len(in.Routine.Steps) > 5 {
			return false
		}
		for _, step := range in.Routine.Steps {
			if step.Product != nil && !productPath.MatchString(step.Product.Href) {
				return false
			}
		}
	}
	in.Suggestions = httpx.NonNil(in.Suggestions)
	in.Products = httpx.NonNil(in.Products)
	return true
}

func (h handler) saveReply(c *gin.Context) {
	filter, ok := record(c)
	if !ok {
		return
	}
	var in reply
	id := c.Param("turn")
	if c.ShouldBindJSON(&in) != nil || !turnID.MatchString(id) || !validateReply(&in) {
		httpx.Bad(c, "Invalid advisor reply")
		return
	}
	match := bson.M{"_id": filter["_id"], "owner": filter["owner"], "pending": id, "turns.id": id}
	update := bson.M{"$set": bson.M{"turns.$.reply": in, "updatedAt": time.Now().UTC()}, "$unset": bson.M{"pending": ""}}
	if _, err := h.collection().UpdateOne(c.Request.Context(), match, update); err != nil {
		httpx.Internal(c, err)
		return
	}
	chat, err := h.read(c, filter)
	if err != nil {
		writeChat(c, chat, err)
		return
	}
	for _, saved := range chat.Turns {
		if saved.ID == id && saved.Reply != nil {
			httpx.Success(c, http.StatusOK, saved.Reply)
			return
		}
	}
	httpx.NotFound(c, "Question")
}

func (h handler) importChat(c *gin.Context) {
	filter, ok := record(c)
	if !ok {
		return
	}
	var in conversation
	if c.ShouldBindJSON(&in) != nil || len(in.Turns) == 0 || len(in.Turns) > maxTurns || !validAudience(in.Audience) {
		httpx.Bad(c, "Invalid browser conversation")
		return
	}
	seen := map[string]bool{}
	for _, entry := range in.Turns {
		if !turnID.MatchString(entry.ID) || seen[entry.ID] || !validText(entry.Text) || (entry.Reply != nil && !validateReply(entry.Reply)) {
			httpx.Bad(c, "Invalid browser conversation")
			return
		}
		seen[entry.ID] = true
	}
	in.ID, in.Owner, in.Imported, in.Pending = c.Param("id"), owner(c), true, ""
	in.Title = makeTitle(in.Turns[0].Text)
	now := time.Now().UTC()
	if in.UpdatedAt.IsZero() || in.UpdatedAt.After(now) {
		in.UpdatedAt = now
	}
	last := in.Turns[len(in.Turns)-1]
	if last.Reply == nil {
		in.Pending = last.ID
	}
	_, err := h.collection().InsertOne(c.Request.Context(), in)
	if mongo.IsDuplicateKeyError(err) {
		existing, readErr := h.read(c, filter)
		if readErr == nil && existing.Imported && includesImportedTurns(existing.Turns, in.Turns) {
			httpx.Success(c, http.StatusOK, gin.H{"saved": true})
			return
		}
		httpx.Failure(c, http.StatusConflict, "CHAT_EXISTS", "This browser conversation is already linked to another chat")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	httpx.Success(c, http.StatusCreated, gin.H{"saved": true})
}

func includesImportedTurns(saved, imported []turn) bool {
	if len(saved) < len(imported) {
		return false
	}
	for i, entry := range imported {
		if saved[i].ID != entry.ID || saved[i].Text != entry.Text || (entry.Reply != nil && !reflect.DeepEqual(saved[i].Reply, entry.Reply)) {
			return false
		}
	}
	return true
}
