package api

import "github.com/gin-gonic/gin"

// CRUDHandler is implemented by every resource handler that exposes the
// standard list/get/create/delete set.
type CRUDHandler interface {
	List(c *gin.Context)
	Get(c *gin.Context)
	Create(c *gin.Context)
	Delete(c *gin.Context)
}

func registerCRUD(g *gin.RouterGroup, path string, h CRUDHandler) {
	grp := g.Group(path)
	grp.GET("", h.List)
	grp.GET("/:id", h.Get)
	grp.POST("", authMW(), h.Create)
	grp.DELETE("/:id", authMW(), h.Delete)
}
