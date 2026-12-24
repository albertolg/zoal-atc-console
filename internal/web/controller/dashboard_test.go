package controller_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/web"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

var errDown = errors.New("connection refused")

// request sends one request through the console's own route table, for a client
// that stays as long as ctx.
func request(ctx context.Context, handler http.Handler, method, path, body string, dress ...func(*http.Request)) *httptest.ResponseRecorder {
	asked := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	for _, d := range dress {
		d(asked)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, asked)
	return recorder
}

func get(t *testing.T, handler http.Handler, path string, dress ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	return request(t.Context(), handler, http.MethodGet, path, "", dress...)
}

func boardOf(t *testing.T, flow event.FlowSource, pictures dashboard.Pictures, cfg dashboard.Config) http.Handler {
	t.Helper()
	board, err := dashboard.New(flow, pictures, cfg)
	require.NoError(t, err)
	return web.New(web.Router{Dashboard: board}, nil)
}

// sky answers each read with the next revision of one picture, and fails from
// the read numbered down on; zero never fails.
type sky struct {
	read uint64
	down uint64
}

func (s *sky) Pictures(context.Context) ([]surveillance.Picture, error) {
	s.read++
	if s.down != 0 && s.read >= s.down {
		return nil, errDown
	}
	return []surveillance.Picture{{FacilityID: "CYYZ", Revision: s.read}}, nil
}

// journal is an event journal whose reads were decided beforehand. Once they
// run out the browser leaves.
type journal struct {
	recent []event.FlowRecord
	reads  []journalRead
	after  []string
	leave  context.CancelFunc
}

type journalRead struct {
	records []event.FlowRecord
	err     error
}

func (j *journal) RecentFlow(context.Context, int64) ([]event.FlowRecord, error) {
	return j.recent, nil
}

func (j *journal) ReadFlow(ctx context.Context, after string, _ int64, _ time.Duration) ([]event.FlowRecord, error) {
	j.after = append(j.after, after)
	if len(j.reads) == 0 {
		j.leave()
		return nil, ctx.Err()
	}
	next := j.reads[0]
	j.reads = j.reads[1:]
	return next.records, next.err
}

func entry(t *testing.T, id string, kind event.Type) event.FlowRecord {
	t.Helper()
	envelope, err := event.New("event-"+id, kind, time.Now().UTC(), map[string]string{})
	require.NoError(t, err)
	return event.FlowRecord{EntryID: id, Stream: "stream", Event: envelope}
}

type sent struct{ id, name, data string }

// sentIn is every message of an event stream, a comment by its text.
func sentIn(body string) []sent {
	var out []sent
	for block := range strings.SplitSeq(strings.TrimSuffix(body, "\n\n"), "\n\n") {
		var one sent
		for line := range strings.SplitSeq(block, "\n") {
			field, value, _ := strings.Cut(line, ": ")
			switch field {
			case "id":
				one.id = value
			case "event":
				one.name = value
			case "data":
				one.data = value
			case "":
				one.name = value
			}
		}
		out = append(out, one)
	}
	return out
}

func names(messages []sent) []string {
	out := make([]string, 0, len(messages))
	for _, message := range messages {
		out = append(out, strings.TrimSpace(message.name+" "+message.id))
	}
	return out
}

func follow(t *testing.T, flow *journal, pictures dashboard.Pictures, path string, dress ...func(*http.Request)) []sent {
	t.Helper()
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	flow.leave = leave
	answer := request(ctx, boardOf(t, flow, pictures, dashboard.Config{}), http.MethodGet, path, "", dress...)
	require.Equal(t, http.StatusOK, answer.Code)
	require.Equal(t, "text/event-stream", answer.Header().Get("Content-Type"))
	return sentIn(answer.Body.String())
}

func lastSeen(id string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Last-Event-ID", id) }
}

// A browser that lost its connection goes on from the entry it last saw, so
// nothing said while it was away is missing. One with no place of its own goes
// on from the snapshot it is about to be given.
func TestAReconnectingBrowserGoesOnFromWhereItWas(t *testing.T) {
	for name, c := range map[string]struct {
		path  string
		dress []func(*http.Request)
		want  string
	}{
		"the browser's own header":          {"/v1/dashboard/events", []func(*http.Request){lastSeen("3-0")}, "3-0"},
		"a script's query":                  {"/v1/dashboard/events?after=4-0", nil, "4-0"},
		"the header before the query":       {"/v1/dashboard/events?after=4-0", []func(*http.Request){lastSeen("5-0")}, "5-0"},
		"a blank header is no place":        {"/v1/dashboard/events?after=4-0", []func(*http.Request){lastSeen("  ")}, "4-0"},
		"neither":                           {"/v1/dashboard/events", nil, "9-0"},
		"the end, as Redis spells the word": {"/v1/dashboard/events?after=$", nil, "9-0"},
	} {
		t.Run(name, func(t *testing.T) {
			flow := &journal{recent: []event.FlowRecord{entry(t, "9-0", event.TypeTurnCompleted)}}
			follow(t, flow, &sky{}, c.path, c.dress...)
			assert.Equal(t, []string{c.want}, flow.after)
		})
	}
}

// Each entry is sent once, in order and under its own id, and reading goes on
// after the last. A quiet journal sends a heartbeat and loses no place.
func TestTheEventsFollowTheJournalEntryByEntry(t *testing.T) {
	flow := &journal{reads: []journalRead{
		{records: []event.FlowRecord{entry(t, "1-0", event.TypeTurnCompleted), entry(t, "2-0", event.TypeControllerInput)}},
		{},
		{records: []event.FlowRecord{entry(t, "3-0", event.TypeTurnCompleted)}},
	}}
	messages := follow(t, flow, &sky{}, "/v1/dashboard/events")
	assert.Equal(t, []string{"snapshot", "flow 1-0", "flow 2-0", "heartbeat", "flow 3-0"}, names(messages))
	assert.Equal(t, []string{"0-0", "2-0", "2-0", "3-0"}, flow.after)

	var record event.FlowRecord
	require.NoError(t, json.Unmarshal([]byte(messages[2].data), &record))
	assert.Equal(t, event.TypeControllerInput, record.Event.Type)
}

// A track that moved makes the snapshot a browser holds an old one, so a new
// one follows the entries, without the journal they were just sent.
func TestATrackThatMovedBringsANewSnapshot(t *testing.T) {
	flow := &journal{
		recent: []event.FlowRecord{entry(t, "1-0", event.TypeTurnCompleted)},
		reads: []journalRead{{records: []event.FlowRecord{
			entry(t, "2-0", event.TypeWorldTrackChanged), entry(t, "3-0", event.TypeTurnCompleted),
		}}},
	}
	messages := follow(t, flow, &sky{}, "/v1/dashboard/events")
	require.Equal(t, []string{"snapshot", "flow 2-0", "flow 3-0", "snapshot"}, names(messages))

	var first, next dashboard.Snapshot
	require.NoError(t, json.Unmarshal([]byte(messages[0].data), &first))
	require.NoError(t, json.Unmarshal([]byte(messages[3].data), &next))
	assert.Len(t, first.RecentFlow, 1)
	assert.Empty(t, next.RecentFlow)
	require.Len(t, next.Pictures, 1)
	assert.Equal(t, uint64(2), next.Pictures[0].Revision, "read again, not sent again")
}

// The stream ends on an error it has told the browser about: the browser
// reconnects with the last id it saw. Going on would skip what was not read.
func TestAJournalThatFailsEndsTheStreamWithAnError(t *testing.T) {
	t.Run("reading the journal", func(t *testing.T) {
		flow := &journal{reads: []journalRead{
			{records: []event.FlowRecord{entry(t, "1-0", event.TypeTurnCompleted)}}, {err: errDown},
		}}
		messages := follow(t, flow, &sky{}, "/v1/dashboard/events")
		require.Equal(t, []string{"snapshot", "flow 1-0", "error"}, names(messages))
		assert.JSONEq(t, `{"error":"connection refused"}`, messages[2].data)
		assert.Len(t, flow.after, 2, "nothing is read after the failure")
	})
	t.Run("taking the new snapshot", func(t *testing.T) {
		flow := &journal{reads: []journalRead{
			{records: []event.FlowRecord{entry(t, "1-0", event.TypeWorldTrackChanged)}},
		}}
		messages := follow(t, flow, &sky{down: 2}, "/v1/dashboard/events")
		assert.Equal(t, []string{"snapshot", "flow 1-0", "error"}, names(messages))
		assert.Len(t, flow.after, 1, "nothing is read after the failure")
	})
}

type tailsDown struct{}

func (*tailsDown) Tail(context.Context, string, int64) ([]event.Delivery, error) { return nil, errDown }

type charts struct {
	asked []dashboard.Box
	err   error
}

func (c *charts) Chart(_ context.Context, box dashboard.Box) (dashboard.Chart, error) {
	c.asked = append(c.asked, box)
	return dashboard.Chart{Airports: []dashboard.ChartAirport{{ICAO: "CYYZ"}}}, c.err
}

// Shared state that does not answer is a 503 with a reason a script can read,
// never an empty board that looks like a quiet sky. A stream not yet begun is
// refused the same way, or the browser would take it for an open one.
func TestABoardThatCannotBeReadSaysSo(t *testing.T) {
	handler := boardOf(t, &journal{}, &sky{down: 1}, dashboard.Config{Tails: &tailsDown{}, Charts: &charts{err: errDown}})
	for _, path := range []string{
		"/v1/dashboard/snapshot", "/v1/dashboard/events", "/v1/dashboard/positions",
		"/v1/dashboard/chart", "/v1/dashboard/flights/f1/route",
	} {
		answer := get(t, handler, path)
		assert.Equal(t, http.StatusServiceUnavailable, answer.Code, path)
		assert.Equal(t, "application/json", answer.Header().Get("Content-Type"), path)
		assert.JSONEq(t, `{"error":"connection refused"}`, answer.Body.String(), path)
	}
}

// What the board shows changes every few seconds and is not for a cache to
// keep.
func TestTheBoardsReadsAreAnsweredFresh(t *testing.T) {
	handler := boardOf(t, &journal{}, &sky{}, dashboard.Config{Charts: &charts{}})
	for path, want := range map[string]string{
		"/v1/dashboard/snapshot":               `"facility_id":"CYYZ"`,
		"/v1/dashboard/positions":              `"positions":`,
		"/v1/dashboard/chart":                  `"icao":"CYYZ"`,
		"/v1/dashboard/flights/%20f1%20/route": `"flight_id":"f1"`,
	} {
		answer := get(t, handler, path)
		assert.Equal(t, http.StatusOK, answer.Code, path)
		assert.Equal(t, "no-store", answer.Header().Get("Cache-Control"), path)
		assert.Contains(t, answer.Body.String(), want, path)
	}
}

func TestTheChartIsOfTheBoxAskedFor(t *testing.T) {
	drawn := &charts{}
	handler := boardOf(t, &journal{}, &sky{}, dashboard.Config{Charts: drawn})
	get(t, handler, "/v1/dashboard/chart?s=-21.5&w=170.25&n=-10&e=-170&z=7")
	assert.Equal(t, []dashboard.Box{{South: -21.5, West: 170.25, North: -10, East: -170, Zoom: 7}}, drawn.asked,
		"a box across the antimeridian keeps its sides")
}

func TestARouteNeedsAFlight(t *testing.T) {
	handler := boardOf(t, &journal{}, &sky{}, dashboard.Config{})
	for _, path := range []string{"/v1/dashboard/flights/%20/route", "/v1/dashboard/flights/%20/route/stream"} {
		answer := get(t, handler, path)
		assert.Equal(t, http.StatusBadRequest, answer.Code, path)
		assert.Equal(t, "flight is required\n", answer.Body.String(), path)
	}
}

// Positions carry the time they were made, which is not news: a board on which
// nothing moves is sent once. A flight's route is sent for the flight asked.
func TestABoardOnWhichNothingMovesIsSentOnce(t *testing.T) {
	for path, want := range map[string]sent{
		"/v1/dashboard/positions/stream":        {name: "positions", data: `"generated_at"`},
		"/v1/dashboard/flights/f1/route/stream": {name: "route", data: `"flight_id":"f1"`},
	} {
		synctest.Test(t, func(t *testing.T) {
			handler := boardOf(t, &journal{}, &sky{}, dashboard.Config{})
			ctx, leave := context.WithTimeout(t.Context(), 4*view.WatchEvery)
			defer leave()
			messages := sentIn(request(ctx, handler, http.MethodGet, path, "").Body.String())
			require.Len(t, messages, 1, path)
			assert.Equal(t, want.name, messages[0].name)
			assert.Contains(t, messages[0].data, want.data)
		})
	}
}

func TestTheConsolesAddressOpensTheBoard(t *testing.T) {
	handler := boardOf(t, &journal{}, &sky{}, dashboard.Config{})
	root := get(t, handler, "/")
	require.Equal(t, http.StatusTemporaryRedirect, root.Code, "not permanent: a browser would keep it")
	page := get(t, handler, root.Header().Get("Location"))
	assert.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), `id="root"`)

	assert.Equal(t, http.StatusOK, get(t, handler, "/dashboard/assets/dashboard.css").Code)
	assert.Equal(t, http.StatusNotFound, get(t, handler, "/dashboard/assets/nothing.css").Code)
}
