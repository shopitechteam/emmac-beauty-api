package uploads

import (
	"errors"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/emmac-bebox/emmac-bebox-api/internal/api/httpx"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/service"
	"github.com/gin-gonic/gin"
)

var uploadFolders = map[string]bool{"categories": true, "products": true, "brands": true, "banners": true}

type Handler struct{ cfg config.Config }

func New(cfg config.Config) *Handler { return &Handler{cfg: cfg} }

func (a *Handler) Register(v *gin.RouterGroup, identity *auth.Handler, rateLimit func(string, int64, time.Duration) gin.HandlerFunc) {
	v.POST("/admin/uploads/sign", identity.Require(), identity.AdminOnly(), rateLimit("upload-sign", 60, time.Minute), a.signAdminUpload)
	v.POST("/uploads/reviews/sign", identity.Require(), rateLimit("review-upload-sign", 20, time.Hour), a.signReviewUpload)
}

func (a *Handler) signReviewUpload(c *gin.Context) {
	var in struct {
		ContentType string `json:"contentType"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Bad(c, "Invalid upload")
		return
	}
	a.signUpload(c, "reviews", in.ContentType, true)
}

func (a *Handler) signAdminUpload(c *gin.Context) {
	var in struct {
		Folder      string `json:"folder"`
		ContentType string `json:"contentType"`
	}
	if c.ShouldBindJSON(&in) != nil || !uploadFolders[in.Folder] {
		httpx.Bad(c, "Invalid upload folder")
		return
	}
	a.signUpload(c, in.Folder, in.ContentType, false)
}

func (a *Handler) signUpload(c *gin.Context, folder, contentType string, review bool) {
	result, err := service.NewStorage(a.cfg).Sign(c.Request.Context(), folder, contentType, review)
	switch {
	case errors.Is(err, service.ErrUnsupportedContentType):
		httpx.Bad(c, "Unsupported content type")
	case errors.Is(err, service.ErrStorageUnavailable):
		httpx.Failure(c, 503, "SERVICE_UNAVAILABLE", "Object storage is not configured")
	case err != nil:
		httpx.Internal(c, err)
	default:
		httpx.Success(c, 201, gin.H{"uploadUrl": result.URL, "key": result.Key, "publicUrl": result.PublicURL, "expiresInSeconds": result.ExpiresInSeconds, "maxBytes": result.MaxBytes, "contentType": result.ContentType})
	}
}
