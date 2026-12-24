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

// Credential is the whole of the operator surface's authorization: every
// route behind it or none. A browser presents the token as the password of a
// basic credential, which is the only form a page, its assets and its event
// stream can all carry without the board growing a login of its own; a
// script sends it as a bearer token. The username is not checked: there is
// one credential and it is the token.
//
// An empty token leaves everything behind it open, which the composition root
// warns about when it serves a network.
func Credential(token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if token == "" || Presented(c.Request, token) {
			c.Next()
			return
		}
		// The realm is what makes a browser ask, which is the only way an
		// operator can present a credential to a page they typed the address
		// of.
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
// client already sends on the upgrade, and nothing else, because the client
// has no other way to send one. A refused client is not a stopped one: it
// redials every second, forever, because its only recovery is a pilot editing
// the local configuration file. The refusal is kept small: the client reads
// at most 8KiB of handshake response before giving up on the connection.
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
