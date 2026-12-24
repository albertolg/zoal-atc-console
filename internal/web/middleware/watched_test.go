package middleware_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/web/middleware"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

var errStoreDown = errors.New("connection refused")

// watchedStore is a memoryStore whose parts can fail, and which remembers how
// long a client was marked for.
type watchedStore struct {
	*memoryStore
	countDown, distinctDown, markedDown bool
	markedFor                           map[string]time.Duration
}

func newWatchedStore() *watchedStore {
	return &watchedStore{
		memoryStore: &memoryStore{count: map[string]int64{}, distinct: map[string]map[string]bool{}, marked: map[string]bool{}},
		markedFor:   map[string]time.Duration{},
	}
}

func (s *watchedStore) Count(ctx context.Context, key string, window time.Duration) (int64, error) {
	if s.countDown {
		return 0, errStoreDown
	}
	return s.memoryStore.Count(ctx, key, window)
}

func (s *watchedStore) Distinct(ctx context.Context, key, member string, window time.Duration) (int64, error) {
	if s.distinctDown {
		return 0, errStoreDown
	}
	return s.memoryStore.Distinct(ctx, key, member, window)
}

func (s *watchedStore) Mark(ctx context.Context, key string, ttl time.Duration) error {
	s.markedFor[key] = ttl
	return s.memoryStore.Mark(ctx, key, ttl)
}

func (s *watchedStore) Marked(ctx context.Context, key string) (bool, error) {
	if s.markedDown {
		return false, errStoreDown
	}
	return s.memoryStore.Marked(ctx, key)
}

const (
	truth       = `{"latitude_deg":45.1}` + "\n"
	instanceKey = "zoal_instance"
)

// watched is a board of two reads, a map and a flight's route, that both
// answer truth.
func watched(store middleware.ThrottleStore, limits middleware.Limits, token string) http.Handler {
	throttle := middleware.NewThrottle(store, limits, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return board(middleware.Watched(throttle, token))
}

func board(watch gin.HandlerFunc) http.Handler {
	engine := gin.New()
	answer := func(c *gin.Context) { view.Fresh(c, map[string]float64{"latitude_deg": 45.1}) }
	engine.GET("/map", watch, answer)
	engine.GET("/flights/:flight", watch, answer)
	return engine
}

func instanceIn(t *testing.T, answer *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range answer.Result().Cookies() {
		if cookie.Name == instanceKey {
			return cookie
		}
	}
	return nil
}

func carrying(value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: instanceKey, Value: value}) }
}

func from(address string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = address }
}

// The read that reaches the limit is still a person's; the next one is fed,
// under the same status, and so is every one after it.
func TestTheReadPastTheLimitIsFedAndLooksTheSame(t *testing.T) {
	store := newWatchedStore()
	handler := watched(store, middleware.Limits{PerMinute: 2, RoutesPerTenM: 100, SuspiciousFor: time.Hour}, "")

	for range 2 {
		assert.Equal(t, truth, ask(handler, "/map").Body.String())
	}
	fed := ask(handler, "/map")
	assert.Equal(t, http.StatusOK, fed.Code)
	assert.Equal(t, "application/json", fed.Header().Get("Content-Type"))
	assert.NotEqual(t, truth, fed.Body.String())
	assert.Contains(t, fed.Body.String(), `"latitude_deg":`)
	assert.Equal(t, fed.Body.String(), ask(handler, "/map").Body.String(), "a second read must not give it away")
	assert.Equal(t, time.Hour, store.markedFor["ip:192.0.2.1"])
}

// A crawler that changes its address and keeps its cookies is still the
// crawler; one at a new address with no cookies is somebody else.
func TestAFedBrowserIsFedFromAnyAddress(t *testing.T) {
	handler := watched(newWatchedStore(), middleware.Limits{PerMinute: 1, RoutesPerTenM: 100, SuspiciousFor: time.Hour}, "")
	issued := instanceIn(t, ask(handler, "/map", from("192.0.2.7:4000")))
	require.NotNil(t, issued)
	require.NotEqual(t, truth, ask(handler, "/map", from("192.0.2.7:4000"), carrying(issued.Value)).Body.String())

	assert.NotEqual(t, truth, ask(handler, "/map", from("203.0.113.1:4000"), carrying(issued.Value)).Body.String())
	assert.Equal(t, truth, ask(handler, "/map", from("203.0.113.2:4000")).Body.String())
}

func TestReadingFlightAfterFlightIsFedOverHTTP(t *testing.T) {
	handler := watched(newWatchedStore(), middleware.Limits{PerMinute: 100, RoutesPerTenM: 2, SuspiciousFor: time.Hour}, "")
	for _, path := range []string{"/flights/a", "/flights/b", "/flights/a", "/map"} {
		require.Equal(t, truth, ask(handler, path).Body.String(), path)
	}
	assert.NotEqual(t, truth, ask(handler, "/flights/c").Body.String(), "a third flight")
}

// A browser is named once and keeps its name. A cookie the console could not
// have issued is not a name: a client that made one up per read would never
// be counted under it.
func TestABrowserIsGivenAnInstanceOnceAndKeepsIt(t *testing.T) {
	store := newWatchedStore()
	handler := watched(store, middleware.DefaultLimits, "")

	issued := instanceIn(t, ask(handler, "/map"))
	require.NotNil(t, issued)
	assert.True(t, issued.HttpOnly, "a script on the page cannot read it")
	assert.Equal(t, "/", issued.Path)
	assert.Positive(t, issued.MaxAge, "it outlives the browser's session")

	assert.Nil(t, instanceIn(t, ask(handler, "/map", carrying(issued.Value))), "not issued again")
	assert.Equal(t, int64(2), store.count["instance:"+issued.Value+":reads"],
		"both reads are counted under the one name")

	for name, forged := range map[string]string{
		"too short": "abc", "not hexadecimal": strings.Repeat("z", len(issued.Value)),
	} {
		again := instanceIn(t, ask(handler, "/map", carrying(forged)))
		require.NotNil(t, again, name)
		assert.NotEqual(t, forged, again.Value, name)
		assert.NotContains(t, store.count, "instance:"+forged+":reads", name)
	}
}

// Behind the tunnel every socket comes from the same place. A client is
// counted by the address the tunnel saw, which it cannot write itself, before
// the one a proxy recorded, before the socket's.
func TestAClientIsCountedByTheAddressItCameFrom(t *testing.T) {
	for name, c := range map[string]struct {
		dress []func(*http.Request)
		want  string
	}{
		"the tunnel's header first": {[]func(*http.Request){
			header("CF-Connecting-IP", " 198.51.100.1 "), header("X-Forwarded-For", "198.51.100.2")}, "198.51.100.1"},
		"then the first hop": {[]func(*http.Request){
			header("X-Forwarded-For", " 198.51.100.2 , 10.0.0.1")}, "198.51.100.2"},
		"a hop left blank is no address": {[]func(*http.Request){
			header("X-Forwarded-For", " , 10.0.0.1"), from("192.0.2.7:4000")}, "192.0.2.7"},
		"then the socket":         {[]func(*http.Request){from("192.0.2.7:4000")}, "192.0.2.7"},
		"an IPv6 socket":          {[]func(*http.Request){from("[2001:db8::1]:4000")}, "2001:db8::1"},
		"a socket without a port": {[]func(*http.Request){from("192.0.2.7")}, "192.0.2.7"},
	} {
		t.Run(name, func(t *testing.T) {
			store := newWatchedStore()
			ask(watched(store, middleware.DefaultLimits, ""), "/map", c.dress...)
			assert.Equal(t, int64(1), store.count["ip:"+c.want+":reads"], "counted: %v", store.count)
		})
	}
}

// The board is an operator's tool before it is anything else: a store that
// does not answer never turns a person's board false.
func TestAStoreThatCannotBeReachedTellsTheTruth(t *testing.T) {
	limits := middleware.Limits{PerMinute: 1, RoutesPerTenM: 1, SuspiciousFor: time.Hour}
	t.Run("nothing answers", func(t *testing.T) {
		store := newWatchedStore()
		store.countDown, store.distinctDown, store.markedDown = true, true, true
		handler := watched(store, limits, "")
		for range 5 {
			assert.Equal(t, truth, ask(handler, "/flights/a").Body.String())
		}
	})
	t.Run("the routes are not counted", func(t *testing.T) {
		store := newWatchedStore()
		store.distinctDown = true
		handler := watched(store, middleware.Limits{PerMinute: 100, RoutesPerTenM: 1, SuspiciousFor: time.Hour}, "")
		for _, flight := range []string{"a", "b", "c"} {
			assert.Equal(t, truth, ask(handler, "/flights/"+flight).Body.String())
		}
	})
}

// With a token set everybody who reads has presented it, and with no throttle
// there is nothing to count with: neither names the client or feeds it.
func TestAReadNobodyCountsIsServedAsItIs(t *testing.T) {
	store := newWatchedStore()
	tight := middleware.Limits{PerMinute: 1, RoutesPerTenM: 1, SuspiciousFor: time.Hour}
	for name, handler := range map[string]http.Handler{
		"a token is set": watched(store, tight, "s3cret"),
		"no throttle":    board(middleware.Watched(nil, "")),
	} {
		for range 3 {
			answer := ask(handler, "/map")
			assert.Equal(t, truth, answer.Body.String(), name)
			assert.Nil(t, instanceIn(t, answer), name)
		}
	}
	assert.Empty(t, store.count)
}

// A throttle given no limits must not feed the first person to open the board.
func TestAThrottleGivenNoLimitsTakesTheDefaults(t *testing.T) {
	throttle := middleware.NewThrottle(newWatchedStore(), middleware.Limits{}, nil)
	names := []string{"ip:192.0.2.7"}
	for range middleware.DefaultLimits.PerMinute {
		require.False(t, throttle.Suspicious(t.Context(), names, ""))
	}
	assert.True(t, throttle.Suspicious(t.Context(), names, ""))
}
