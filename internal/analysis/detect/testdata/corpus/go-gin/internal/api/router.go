package api

import (
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

func NewRouter(uh *UserHandler, ph *ProductHandler, ch *CategoryHandler) *gin.Engine {
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	r.GET("/health", health)

	v1 := r.Group("/api/v1")
	{
		users := v1.Group("/users")
		users.GET("", uh.List)
		users.GET("/:id", authMW(), uh.Get)
		users.POST("", authMW(), uh.Create)
		users.PUT("/:id", authMW(), uh.Update)
		// users.DELETE("/:id", authMW(), uh.Delete) // disabled until GDPR flow lands

		registerCRUD(v1, "/products", ph)
		registerCRUD(v1, "/categories", ch)
	}

	admin := r.Group("/admin", gin.BasicAuth(gin.Accounts{"ops": os.Getenv("ADMIN_PASSWORD")}))
	admin.Any("/cache/flush", flushCache)

	return r
}

func health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func flushCache(c *gin.Context) {
	c.Status(http.StatusAccepted)
}

func authMW() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !strings.HasPrefix(c.GetHeader("Authorization"), "Bearer ") {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	}
}
