package view_test

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

func open(t *testing.T) (*view.Stream, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	return view.OpenStream(c), recorder
}

// A proxy that buffers or caches a stream shows the board nothing until it
// ends, which it never does.
func TestAStreamTellsEveryProxyNotToHoldIt(t *testing.T) {
	stream, recorder := open(t)
	stream.Flush()
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	assert.Equal(t, "no-cache, no-transform", recorder.Header().Get("Cache-Control"))
	assert.Equal(t, "no", recorder.Header().Get("X-Accel-Buffering"))
	assert.True(t, recorder.Flushed)
}

// The id is what a browser sends back when it reconnects, so an event that is
// not a place in the journal must carry none.
func TestAnEventCarriesAnIDOnlyWhenItHasOne(t *testing.T) {
	stream, recorder := open(t)
	require.NoError(t, stream.Event("7-0", "flow", map[string]string{"text": "line one\nline two"}))
	require.NoError(t, stream.Event("", "snapshot", 1))
	require.NoError(t, stream.Heartbeat())
	stream.Fail(errors.New(`redis said "no"`))
	assert.Equal(t, "id: 7-0\nevent: flow\ndata: {\"text\":\"line one\\nline two\"}\n\n"+
		"event: snapshot\ndata: 1\n\n"+
		": heartbeat\n\n"+
		"event: error\ndata: {\"error\":\"redis said \\\"no\\\"\"}\n\n", recorder.Body.String())
}

func TestAPayloadThatIsNotJSONWritesNoHalfEvent(t *testing.T) {
	stream, recorder := open(t)
	require.Error(t, stream.Event("7-0", "flow", math.NaN()))
	assert.Empty(t, recorder.Body.String())
}

// clocked is an answer that carries the time it was made, as the board's does.
type clocked struct {
	At    int `json:"at"`
	Value int `json:"value"`
}

// watch runs Watch on the bubble's clock for a browser that stays for stay,
// and returns what it was sent. read is given how many times it was asked
// before.
func watch(t *testing.T, stay time.Duration, read func(int) (any, error), compare func(any) any) string {
	t.Helper()
	var body string
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), stay)
		defer cancel()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
		asked := 0
		view.Watch(c, "positions", func(context.Context) (any, error) {
			asked++
			return read(asked - 1)
		}, compare)
		require.Error(t, ctx.Err(), "the stream ended before the browser went")
		body = recorder.Body.String()
	})
	return body
}

func withoutClock(answer any) any {
	out := answer.(clocked)
	out.At = 0
	return out
}

func TestAWatchedAnswerIsPushedOnlyWhenItMoves(t *testing.T) {
	values := []int{1, 1, 2, 2, 1}
	body := watch(t, 5*view.WatchEvery-time.Millisecond, func(n int) (any, error) {
		return clocked{At: n, Value: values[n]}, nil
	}, withoutClock)
	assert.Equal(t, "event: positions\ndata: {\"at\":0,\"value\":1}\n\n"+
		"event: positions\ndata: {\"at\":2,\"value\":2}\n\n"+
		"event: positions\ndata: {\"at\":4,\"value\":1}\n\n", body,
		"the clock alone is no change, and the answer is sent with its clock")
}

func TestWithNothingToCompareByTheAnswerItselfIsCompared(t *testing.T) {
	body := watch(t, 3*view.WatchEvery-time.Millisecond, func(n int) (any, error) {
		return clocked{At: n, Value: 1}, nil
	}, nil)
	assert.Equal(t, 3, strings.Count(body, "event: positions\n"))
}

// A stream with nothing to say is closed by the tunnel in front of it, so it
// says so, and no more often than it has to.
func TestAQuietStreamIsKeptOpen(t *testing.T) {
	quiet := func(int) (any, error) { return clocked{Value: 1}, nil }
	before := watch(t, view.WatchHeartbeat-time.Millisecond, quiet, nil)
	assert.NotContains(t, before, ": heartbeat")

	minute := watch(t, time.Minute, quiet, nil)
	assert.Equal(t, 1, strings.Count(minute, "event: positions\n"))
	assert.Equal(t, 3, strings.Count(minute, ": heartbeat\n\n"))
}

// One read that fails is not the end of the board: the browser is told, and
// the next answer that moved is sent on the same stream.
func TestAReadThatFailsIsToldAndTriedAgain(t *testing.T) {
	body := watch(t, 4*view.WatchEvery-time.Millisecond, func(n int) (any, error) {
		if n == 1 {
			return nil, errors.New("connection refused")
		}
		return clocked{Value: max(n, 2)}, nil
	}, nil)
	assert.Equal(t, "event: positions\ndata: {\"at\":0,\"value\":2}\n\n"+
		"event: error\ndata: {\"error\":\"connection refused\"}\n\n"+
		"event: positions\ndata: {\"at\":0,\"value\":3}\n\n", body)
}

// A read cut short because the browser left is nobody's error.
func TestABrowserThatLeavesIsSentNoError(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	ctx, leave := context.WithCancel(t.Context())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	view.Watch(c, "positions", func(ctx context.Context) (any, error) {
		leave()
		return nil, ctx.Err()
	}, nil)
	assert.Empty(t, recorder.Body.String())
}
