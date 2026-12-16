package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// NewRouter mounts the public, the admin and the tenant routes.
func NewRouter(auth Authenticator) *gin.Engine {
	r := gin.New()
	r.GET("/healthz", healthz)
	r.GET("/", func(c *gin.Context) {
		c.Redirect(http.StatusSeeOther, "/ui")
	})
	r.POST("/ui/login", loginSubmit)

	api := r.Group("/api/v1", RequestID(), Authenticate(auth))
	api.POST("/users", createUser)
	api.DELETE("/users/:id", deleteUser)
	mountResources(api)

	admin := r.Group("/admin")
	admin.Use(Authenticate(auth))
	admin.POST("/seed", seed)

	tenants := r.Group("/tenants/:tenant", TenantMiddleware())
	tenants.GET("/profile", tenantProfile) // want: unauthenticated-endpoint

	r.POST("/imports", startImport) // want: unauthenticated-endpoint
	return r
}

func mountResources(g gin.IRouter) {
	g.POST("/groups", createGroup)
	g.GET("/groups/:id", getGroup)
}
