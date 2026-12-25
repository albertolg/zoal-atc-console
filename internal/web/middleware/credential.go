package middleware

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// Realm is what a browser shows when it asks an operator for the credential.
const Realm = `Basic realm="zoal-atc console", charset="UTF-8"`

// Credential is the whole of the operator surface's authorization. A browser
// presents the token as the password of a basic credential, the only form a
// page, its assets and its event stream can all carry without a login page. A
// script sends it as a bearer token. The username is not checked.
//
// An empty token leaves everything behind it open, which the composition root
// warns about when it serves a network.
func Credential(token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if token == "" || Presented(c.Request, token) {
			c.Next()
			return
		}
		// The realm is what makes a browser ask for the credential.
		c.Header("WWW-Authenticate", Realm)
		view.Text(c, http.StatusUnauthorized, "unauthorized")
		c.Abort()
	}
}

// Presented reports whether a request carries token, as a basic password or
// a bearer.
func Presented(r *http.Request, token string) bool {
	if _, password, ok := r.BasicAuth(); ok && same(password, token) {
		return true
	}
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && same(bearer, token)
}

// Aircraft is the aircraft leg's credential: the bearer token the shipped
// client sends on the upgrade, which is the only form it can send. A refused
// client redials every second until the pilot edits its configuration file. The
// refusal is kept small, because the client reads at most 8KiB of handshake
// response before giving up on the connection.
func Aircraft(token string, log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		bearer, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if token == "" || (ok && same(bearer, token)) {
			c.Next()
			return
		}
		log.Warn("upgrade refused", "remote_addr", c.Request.RemoteAddr, "reason", "bad or missing bearer token")
		view.Text(c, http.StatusUnauthorized, "unauthorized")
		c.Abort()
	}
}

func same(presented, expected string) bool {
	return subtle.ConstantTimeCompare([]byte(presented), []byte(expected)) == 1
}
