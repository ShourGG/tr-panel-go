package api

import (
	"net/http"

	"terraria-panel/buildinfo"

	"github.com/gin-gonic/gin"
)

// GetHealth is the storage-independent probe tr.sh uses after an install or
// update. It also reports the running version, which tr.sh's menu [4] checks
// so that a mirror cannot make it install an older release (the same version
// is public in the web UI's bundle anyway).
func GetHealth(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"status":  "ok",
		"service": "tr-panel",
		"version": buildinfo.Version,
	})
}
