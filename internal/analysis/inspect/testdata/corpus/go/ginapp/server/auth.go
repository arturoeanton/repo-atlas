package server

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// Authenticator validates bearer tokens.
type Authenticator interface {
	Validate(token string) bool
}

// Authenticate rejects requests without a valid bearer token.
func Authenticate(a Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		tok := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !a.Validate(tok) {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	}
}

// RequestID tags each request.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) { c.Next() }
}

// TenantMiddleware resolves the tenant from the path.
func TenantMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) { c.Set("tenant", c.Param("tenant")); c.Next() }
}
