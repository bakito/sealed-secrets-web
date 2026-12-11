package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/bakito/sealed-secrets-web/pkg/config"
)

// RequireSecretLoad rejects callers that may not load existing secrets (not in an allowed group, or loading disabled).
func RequireSecretLoad(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !cfg.MayLoadSecrets(c.Request.Header) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Loading secrets is not allowed"})
			return
		}
		c.Next()
	}
}

// Capabilities reports what the current caller may do, so the UI can hide unavailable features.
func Capabilities(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"loadSecrets": cfg.MayLoadSecrets(c.Request.Header)})
	}
}
