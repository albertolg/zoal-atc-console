package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// The dashboard's reads carry every flight's callsign, route, waypoints and
// position. A client reading them faster than a person watching a board can is
// counted, and once it is suspicious it is answered with data of the same shape
// and false values. It is never refused, because a refused crawler tries
// another way in.
//
// An operator who presents the dashboard's token is never counted.

// ThrottleStore keeps the counts every console behind the load balancer shares.
// Counts kept per process would multiply every limit by the number of replicas,
// and a client marked by one replica would get true answers from another, which
// would reveal the false ones.
type ThrottleStore interface {
	// Count adds one to key's count for the window it falls in and returns
	// the count.
	Count(ctx context.Context, key string, window time.Duration) (int64, error)
	// Distinct adds member to key's set for the window and returns the set's
	// size.
	Distinct(ctx context.Context, key, member string, window time.Duration) (int64, error)
	// Mark marks key for ttl; Marked reports whether it is.
	Mark(ctx context.Context, key string, ttl time.Duration) error
	Marked(ctx context.Context, key string) (bool, error)
}

// Limits are what a person at the board does not exceed. The board is one event
// stream, a route stream per flight opened and chart tiles as the map moves, so
// a minute's reads are tens.
type Limits struct {
	PerMinute     int64
	RoutesPerTenM int64
	SuspiciousFor time.Duration
}

// DefaultLimits are generous to a person and not to a script.
var DefaultLimits = Limits{PerMinute: 240, RoutesPerTenM: 60, SuspiciousFor: 6 * time.Hour}

const instanceCookie = "zoal_instance"

// Throttle decides, per request, whether the client gets the truth.
type Throttle struct {
	store  ThrottleStore
	limits Limits
	log    *slog.Logger
}

// NewThrottle counts reads in store. Zero limits are DefaultLimits, and a nil
// log is the default logger.
func NewThrottle(store ThrottleStore, limits Limits, log *slog.Logger) *Throttle {
	if limits == (Limits{}) {
		limits = DefaultLimits
	}
	if log == nil {
		log = slog.Default()
	}
	return &Throttle{store: store, limits: limits, log: log}
}

// identities are the names a client is counted under: the address it comes
// from and the instance cookie its browser carries. Either one over a limit
// marks the client.
func identities(r *http.Request, instance string) []string {
	out := []string{"ip:" + clientAddress(r)}
	if instance != "" {
		out = append(out, "instance:"+instance)
	}
	return out
}

// clientAddress is where a request came from: the tunnel's own header first,
// because Cloudflare sets it and a client cannot, then the first hop the load
// balancer recorded, then the socket.
func clientAddress(r *http.Request) string {
	if address := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); address != "" {
		return address
	}
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		if first := strings.TrimSpace(strings.Split(forwarded, ",")[0]); first != "" {
			return first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// instanceOf is the client's instance ID, issued on its first read and carried
// by its browser on every one after. A client that keeps no cookies is a new
// instance every time and is counted by its address alone.
func instanceOf(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(instanceCookie); err == nil && validInstance(cookie.Value) {
		return cookie.Value
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	id := hex.EncodeToString(raw)
	http.SetCookie(w, &http.Cookie{
		Name: instanceCookie, Value: id, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: int((30 * 24 * time.Hour).Seconds()),
	})
	return id
}

func validInstance(value string) bool {
	if len(value) != 24 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// Suspicious counts one read by each of a client's identities and reports
// whether the client is to be given false data. flight is the flight whose
// route was read, or empty. When the store cannot be reached the answer is
// false, so an operator never sees false data because of a fault.
func (t *Throttle) Suspicious(ctx context.Context, names []string, flight string) bool {
	now := time.Now()
	for _, name := range names {
		if marked, err := t.store.Marked(ctx, name); err == nil && marked {
			return true
		}
	}
	for _, name := range names {
		reads, err := t.store.Count(ctx, name+":reads", time.Minute)
		if err != nil {
			return false
		}
		reason, over := "", false
		if reads > t.limits.PerMinute {
			reason, over = "reads_per_minute", true
		} else if flight != "" {
			routes, err := t.store.Distinct(ctx, name+":routes", flight, 10*time.Minute)
			if err == nil && routes > t.limits.RoutesPerTenM {
				reason, over = "routes_per_ten_minutes", true
			}
		}
		if !over {
			continue
		}
		for _, each := range names {
			_ = t.store.Mark(ctx, each, t.limits.SuspiciousFor)
		}
		t.log.Warn("dashboard client marked suspicious: it is fed false data from now on",
			"identities", names, "reason", reason, "reads_this_minute", reads,
			"until", now.Add(t.limits.SuspiciousFor).UTC().Format(time.RFC3339))
		return true
	}
	return false
}

// Watched wraps a board read. A client within the limits is served; a
// suspicious one is served the same controller's answer, poisoned. With a token
// set, or a nil throttle, nothing is counted: every reader has already
// presented the token.
func Watched(t *Throttle, token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if t == nil || token != "" {
			c.Next()
			return
		}
		names := identities(c.Request, instanceOf(c.Writer, c.Request))
		if !t.Suspicious(c.Request.Context(), names, strings.TrimSpace(c.Param("flight"))) {
			c.Next()
			return
		}
		poisoned := view.NewPoisonWriter(c.Writer)
		c.Writer = poisoned
		c.Next()
		poisoned.Finish()
	}
}
