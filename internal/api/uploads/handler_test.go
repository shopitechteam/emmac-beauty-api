package uploads

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/gin-gonic/gin"
)

func TestImageUploadSigning(t *testing.T) {
	a := New(config.Config{R2AccountID: "testaccount", R2AccessKeyID: "testkey", R2SecretAccessKey: "testsecret", R2Bucket: "testbucket", PublicURL: "https://cdn.example.test", R2UploadTTL: 5 * time.Minute})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/uploads/sign", nil)
	a.signUpload(c, "products", "image/webp", false)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), "products/") || !strings.Contains(rec.Body.String(), "uploadUrl") {
		t.Fatalf("sign image: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/uploads/sign", nil)
	a.signUpload(c, "products", "video/mp4", false)
	if rec.Code != 422 {
		t.Fatalf("video uploads should be unavailable in the launch API: %d", rec.Code)
	}
}
