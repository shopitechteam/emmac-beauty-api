package httpx

import (
	"log/slog"

	"github.com/gin-gonic/gin"
)

func Success(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{"success": true, "data": data})
}

func Failure(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"success": false, "error": gin.H{"code": code, "message": message}})
}

func Bad(c *gin.Context, message string) { Failure(c, 422, "VALIDATION_ERROR", message) }

func Internal(c *gin.Context, err error) {
	slog.Error("request failed", "error", err, "path", c.Request.URL.Path)
	Failure(c, 500, "INTERNAL_SERVER_ERROR", "Internal server error")
}

func NotFound(c *gin.Context, resource string) { Failure(c, 404, "NOT_FOUND", resource+" not found") }
