package view

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
)

// JSON writes body as JSON. It is encoded the way every client of this console
// has always read it: a document and a newline.
func JSON(c *gin.Context, status int, body any) {
	c.Header("Content-Type", "application/json")
	c.Status(status)
	_ = json.NewEncoder(c.Writer).Encode(body)
}

// Fresh writes body as JSON that no cache may keep: the board's reads change
// every few seconds and carry every aircraft the facility can see.
func Fresh(c *gin.Context, body any) {
	c.Header("Cache-Control", "no-store")
	JSON(c, http.StatusOK, body)
}

// Failed writes err as a JSON error, for a script that reads JSON whatever
// happened.
func Failed(c *gin.Context, status int, err error) {
	JSON(c, status, map[string]string{"error": err.Error()})
}

// Text writes a short plain-text answer, which is what a refusal is: the
// aircraft reads at most 8KiB of a refused handshake, and a person at a
// browser reads one line.
func Text(c *gin.Context, status int, message string) {
	http.Error(c.Writer, message, status)
}

// Empty is an answer with nothing to say.
func Empty(c *gin.Context, status int) {
	c.Status(status)
	c.Writer.WriteHeaderNow()
}

// Redirect sends the reader elsewhere.
func Redirect(c *gin.Context, status int, location string) {
	c.Redirect(status, location)
}
