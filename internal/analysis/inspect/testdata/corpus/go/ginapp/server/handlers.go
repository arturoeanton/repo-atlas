package server

import (
	"log"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

func healthz(c *gin.Context) { c.Status(http.StatusOK) }

func loginSubmit(c *gin.Context) {
	user := c.PostForm("user")
	password := c.PostForm("password")
	log.Printf("login attempt for %s with %s", user, password) // want: secret-in-log
	log.Printf("login attempt for %s (password %s)", user, mask(password))
	c.Status(http.StatusNoContent)
}

func mask(s string) string { return "****" }

func createUser(c *gin.Context) {
	var in struct{ Name string }
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := store(in.Name); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()}) // want: error-detail-leak
		return
	}
	c.Status(http.StatusCreated)
}

func deleteUser(c *gin.Context) {
	if err := store(c.Param("id")); err != nil {
		slog.Error("delete failed", slog.String("error", err.Error()))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

func seed(c *gin.Context)          { c.Status(http.StatusNoContent) }
func startImport(c *gin.Context)   { c.Status(http.StatusAccepted) }
func createGroup(c *gin.Context)   { c.Status(http.StatusCreated) }
func getGroup(c *gin.Context)      { c.Status(http.StatusOK) }
func tenantProfile(c *gin.Context) { c.Status(http.StatusOK) }

func store(string) error { return nil }
