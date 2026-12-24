package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/fleet"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/web"
	"github.com/x-z7a/zoal-atc-console/internal/web/controller"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
	"github.com/x-z7a/zoal-atc-console/internal/web/middleware"
	"github.com/x-z7a/zoal-atc-console/internal/web/model"
)

func board(t *testing.T, flow event.FlowSource, cfg dashboard.Config) *dashboard.Dashboard {
	t.Helper()
	dash, err := dashboard.New(flow, &fakePictures{}, cfg)
	require.NoError(t, err)
	return dash
}

func get(t *testing.T, handler http.Handler, path string, dress ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	for _, d := range dress {
		d(request)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func bearer(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

func TestTheBoardServesItsPageAssetsAndEventFlow(t *testing.T) {
	now := time.Now().UTC()
	recent, err := event.New("event-0", event.TypeControllerInput, now, map[string]string{"turn": "zero"})
	require.NoError(t, err)
	envelope, err := event.New("event-1", event.TypeTurnCompleted, now, map[string]string{"turn": "one"})
	require.NoError(t, err)
	flow := &fakeFlow{
		recent: []event.FlowRecord{{EntryID: "1-0", Stream: "controller-input-ground", Event: recent}},
		follow: []event.FlowRecord{{EntryID: "2-0", Stream: "stt-completed", Event: envelope}},
	}
	handler := web.New(web.Router{Dashboard: board(t, flow, dashboard.Config{})}, nil)

	page := get(t, handler, "/dashboard")
	assert.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "id=\"root\"")
	assert.Contains(t, page.Body.String(), "/dashboard/assets/dashboard.js?v=")
	assert.Equal(t, "no-store", page.Header().Get("Cache-Control"))

	asset := get(t, handler, "/dashboard/assets/dashboard.js?v=20261128-theme")
	assert.Equal(t, http.StatusOK, asset.Code)
	assert.Equal(t, "no-store", asset.Header().Get("Cache-Control"))
	assert.Contains(t, asset.Header().Get("Content-Type"), "javascript")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	stream := get(t, handler, "/v1/dashboard/events", func(r *http.Request) { *r = *r.WithContext(ctx) })
	assert.Equal(t, "text/event-stream", stream.Header().Get("Content-Type"))
	assert.Contains(t, stream.Body.String(), "event: snapshot")
	assert.Contains(t, stream.Body.String(), "id: 2-0\nevent: flow")
	assert.Contains(t, stream.Body.String(), "stt-completed")
	readAfter := flow.readAfter()
	require.NotEmpty(t, readAfter)
	assert.Equal(t, "1-0", readAfter[0], "followed from the newest entry the snapshot carried")

	assert.Equal(t, http.StatusTemporaryRedirect, get(t, handler, "/").Code)
	assert.Equal(t, "/dashboard", get(t, handler, "/").Header().Get("Location"))
}

func TestTheEventFlowReplaysFromTheBeginningWhenHistoryIsEmpty(t *testing.T) {
	flow := &fakeFlow{}
	handler := web.New(web.Router{Dashboard: board(t, flow, dashboard.Config{})}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	get(t, handler, "/v1/dashboard/events", func(r *http.Request) { *r = *r.WithContext(ctx) })
	readAfter := flow.readAfter()
	require.NotEmpty(t, readAfter)
	assert.Equal(t, "0-0", readAfter[0])
}

func TestTheSnapshotIsJSONNoCacheKeeps(t *testing.T) {
	handler := web.New(web.Router{Dashboard: board(t, &fakeFlow{}, dashboard.Config{Instance: "console-1"})}, nil)
	recorder := get(t, handler, "/v1/dashboard/snapshot")
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	var snapshot dashboard.Snapshot
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &snapshot))
	assert.Equal(t, "console-1", snapshot.Instance)
}

func secured(t *testing.T) http.Handler {
	t.Helper()
	return web.New(web.Router{
		Token:     "s3cret",
		Dashboard: board(t, &fakeFlow{}, dashboard.Config{}),
		Operator:  &model.Operator{Streams: &unreachable{}},
		Fleet:     &fakeFleet{holding: true},
	}, nil)
}

// Every route or none. A snapshot carries the same aircraft the page does, the
// event stream carries what the pilots said, and the operator's numbers say
// which facilities a fleet is working.
func TestEveryOperatorRouteNeedsTheCredential(t *testing.T) {
	handler := secured(t)
	for _, path := range []string{
		"/dashboard", "/dashboard/assets/app.js",
		"/v1/dashboard/snapshot", "/v1/dashboard/events", "/v1/dashboard/positions",
		"/v1/dashboard/positions/stream", "/v1/dashboard/chart", "/v1/dashboard/flights/f1/route",
		"/metrics", "/v1/dead-letters", "/v1/trace?id=turn-1", "/v1/traffic/ai/aircraft",
	} {
		recorder := get(t, handler, path)
		assert.Equal(t, http.StatusUnauthorized, recorder.Code, path)
		assert.Contains(t, recorder.Header().Get("WWW-Authenticate"), "Basic realm=",
			"%s must ask, or an operator has no way to answer", path)
	}
}

// A browser can only carry a credential for a page, its assets and its event
// stream as a basic one; a script sends the same token as a bearer. The
// username is not part of it.
func TestTheCredentialIsABasicPasswordOrABearer(t *testing.T) {
	handler := secured(t)
	basic := func(password string) func(*http.Request) {
		return func(r *http.Request) { r.SetBasicAuth("whoever", password) }
	}
	assert.Equal(t, http.StatusOK, get(t, handler, "/v1/dashboard/snapshot", basic("s3cret")).Code)
	assert.Equal(t, http.StatusUnauthorized, get(t, handler, "/v1/dashboard/snapshot", basic("guess")).Code)
	assert.Equal(t, http.StatusOK, get(t, handler, "/v1/dashboard/snapshot", bearer("s3cret")).Code)
	assert.Equal(t, http.StatusOK, get(t, handler, "/metrics", bearer("s3cret")).Code)
	assert.Equal(t, http.StatusOK, get(t, handler, "/metrics", basic("s3cret")).Code)
}

// With no credential configured everything is open, which is why the console
// warns when it serves a network without one.
func TestWithNoCredentialTheBoardIsOpen(t *testing.T) {
	handler := web.New(web.Router{Dashboard: board(t, &fakeFlow{}, dashboard.Config{})}, nil)
	assert.Equal(t, http.StatusOK, get(t, handler, "/v1/dashboard/snapshot").Code)
}

// The guide is published from the plugin repository (#1198). /docs is still
// the address pilots were given, so it and every page it used to serve send
// the reader to the same page there, without the credential.
func TestDocsRedirectsToThePublishedGuide(t *testing.T) {
	handler := secured(t)
	for path, want := range map[string]string{
		"/docs":               controller.GuideURL,
		"/docs/quick-start":   controller.GuideURL,
		"/docs/using-atc":     controller.GuideURL + "using-atc/",
		"/docs/limitations":   controller.GuideURL + "limitations/",
		"/docs/other-traffic": controller.GuideURL + "other-traffic/",
		"/docs/about":         controller.GuideURL + "about/",
	} {
		recorder := get(t, handler, path)
		assert.Equal(t, http.StatusMovedPermanently, recorder.Code, path)
		assert.Equal(t, want, recorder.Header().Get("Location"), path)
	}
	assert.Equal(t, http.StatusUnauthorized, get(t, handler, "/dashboard").Code,
		"the guide's redirect must not open the board")
	assert.Equal(t, http.StatusNotFound, get(t, handler, "/docs/no-such-page").Code)
	for _, path := range []string{"/v1/docs", "/v1/docs/limitations", "/docs/assets/docs.js"} {
		assert.NotEqual(t, http.StatusOK, get(t, handler, path).Code, path)
	}
}

func TestAWrongMethodIsNotAllowed(t *testing.T) {
	handler := web.New(web.Router{Dashboard: board(t, &fakeFlow{}, dashboard.Config{})}, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/dashboard/snapshot", nil))
	assert.Equal(t, http.StatusMethodNotAllowed, recorder.Code)
}

func streamed(t *testing.T, handler http.Handler, path string) (string, *bufio.Reader) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
	require.NoError(t, err)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })
	return response.Header.Get("Content-Type"), bufio.NewReader(response.Body)
}

// The board and a flight's route are pushed to the browser as event streams,
// once on connecting and again only when they change.
func TestThePositionsAndARouteArePushedAsStreams(t *testing.T) {
	handler := web.New(web.Router{Dashboard: board(t, &fakeFlow{}, dashboard.Config{})}, nil)

	kind, reader := streamed(t, handler, "/v1/dashboard/positions/stream")
	assert.Equal(t, "text/event-stream", kind)
	line, _ := reader.ReadString('\n')
	assert.Equal(t, "event: positions\n", line)
	line, _ = reader.ReadString('\n')
	var positions dashboard.PositionsView
	require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &positions))

	kind, reader = streamed(t, handler, "/v1/dashboard/flights/flight-a/route/stream")
	assert.Equal(t, "text/event-stream", kind)
	line, _ = reader.ReadString('\n')
	assert.Equal(t, "event: route\n", line)
	line, _ = reader.ReadString('\n')
	assert.Contains(t, line, `"flight_id":"flight-a"`)
}

func TestTheChartIsAskedForTheBoxInView(t *testing.T) {
	var asked dashboard.Box
	handler := web.New(web.Router{Dashboard: board(t, &fakeFlow{}, dashboard.Config{Charts: &chartOf{asked: &asked}})}, nil)
	recorder := get(t, handler, "/v1/dashboard/chart?s=20&w=105&n=22&e=107&z=9")
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, dashboard.Box{South: 20, West: 105, North: 22, East: 107, Zoom: 9}, asked)
}

var tight = middleware.Limits{PerMinute: 3, RoutesPerTenM: 2, SuspiciousFor: time.Hour}

func chartFrom(t *testing.T, handler http.Handler, from string, token string) dashboard.Chart {
	t.Helper()
	recorder := get(t, handler, "/v1/dashboard/chart?s=20&w=105&n=22&e=107&z=9", func(r *http.Request) {
		r.RemoteAddr = from + ":40000"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
	})
	require.Equal(t, http.StatusOK, recorder.Code, "a crawler is never refused")
	var chart dashboard.Chart
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &chart))
	require.Len(t, chart.Airports, 1)
	return chart
}

// #1183: a client reading the board faster than a person can is not refused,
// which would only send it looking for another way in. It is answered, in the
// same shape, with places that are not where they are.
func TestACrawlerIsFedFalseDataRatherThanRefused(t *testing.T) {
	var asked dashboard.Box
	handler := web.New(web.Router{
		Dashboard: board(t, &fakeFlow{}, dashboard.Config{Charts: &chartOf{asked: &asked}}),
		Throttle:  middleware.NewThrottle(newCounts(), tight, nil),
	}, nil)

	for range 3 {
		assert.Equal(t, "VVNB", chartFrom(t, handler, "192.0.2.7", "").Airports[0].ICAO, "within the limit")
	}
	fed := chartFrom(t, handler, "192.0.2.7", "")
	moved := math.Hypot(fed.Airports[0].Latitude-21.22, fed.Airports[0].Longitude-105.81)
	assert.Greater(t, moved, 0.06, "the airport is miles from where it is")
	again := chartFrom(t, handler, "192.0.2.7", "")
	assert.Equal(t, fed, again, "and the same miles every time")

	assert.Equal(t, 21.22, chartFrom(t, handler, "198.51.100.9", "").Airports[0].Latitude, "another client is told the truth")
}

// An operator holding the token is never counted.
func TestAnOperatorWithTheTokenIsNeverFed(t *testing.T) {
	var asked dashboard.Box
	handler := web.New(web.Router{
		Token:     "s3cret",
		Dashboard: board(t, &fakeFlow{}, dashboard.Config{Charts: &chartOf{asked: &asked}}),
		Throttle:  middleware.NewThrottle(newCounts(), tight, nil),
	}, nil)
	for range 10 {
		assert.Equal(t, 21.22, chartFrom(t, handler, "192.0.2.7", "s3cret").Airports[0].Latitude)
	}
}

// A load balancer is told when the aircraft leg is refusing new aircraft, and
// nothing about any aircraft.
func TestHealthTellsALoadBalancerWhetherToSendPilots(t *testing.T) {
	ready := true
	handler := web.New(web.Router{Token: "s3cret", Operator: &model.Operator{
		Streams: &unreachable{}, Instance: "console-1", AircraftReady: func() bool { return ready },
	}}, nil)
	recorder := get(t, handler, "/healthz")
	assert.Equal(t, http.StatusOK, recorder.Code, "no credential: a load balancer has none")
	assert.Contains(t, recorder.Body.String(), `"status":"ready"`)

	ready = false
	recorder = get(t, handler, "/healthz")
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"status":"degraded"`)
	assert.Equal(t, http.StatusOK, get(t, handler, "/v1/controllers").Code)
}

func TestTheOperatorEndpointsAnswerInTheirOwnFormats(t *testing.T) {
	handler := web.New(web.Router{Operator: &model.Operator{Streams: &empty{}}}, nil)

	metrics := get(t, handler, "/metrics")
	assert.Equal(t, http.StatusOK, metrics.Code)
	assert.Equal(t, "text/plain; version=0.0.4; charset=utf-8", metrics.Header().Get("Content-Type"))
	assert.Contains(t, metrics.Body.String(), "# TYPE atc_console_up gauge\natc_console_up 1\n")

	refused := get(t, handler, "/v1/dead-letters")
	assert.Equal(t, http.StatusOK, refused.Code)
	assert.Contains(t, refused.Body.String(), `"refused":[]`)

	assert.Equal(t, http.StatusBadRequest, get(t, handler, "/v1/trace").Code, "a trace needs something to trace")
	trace := get(t, handler, "/v1/trace?id=turn-404")
	assert.Equal(t, http.StatusOK, trace.Code)
	assert.Contains(t, trace.Body.String(), `"hops":[]`)

	down := web.New(web.Router{Operator: &model.Operator{Streams: &unreachable{}}}, nil)
	assert.Contains(t, get(t, down, "/metrics").Body.String(), "atc_stream_readable 0",
		"shared state not answering is an answer, not an error page")
	assert.Equal(t, http.StatusServiceUnavailable, get(t, down, "/v1/dead-letters").Code)
	assert.Equal(t, http.StatusServiceUnavailable, get(t, down, "/v1/trace?id=turn-1").Code)
}

func send(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
	return recorder
}

// The console flying the fleet boards an aircraft at once; any other puts the
// request in line for it.
func TestAnOperatorBoardsAndRemovesAnAIAircraft(t *testing.T) {
	flown := &fakeFleet{holding: true}
	handler := web.New(web.Router{Fleet: flown}, nil)

	board := `{"callsign":" aca451","icao_type":"BCS3","airport":"cyow","destination":"CYYZ","cruise_ft":23000}`
	recorder := send(t, handler, http.MethodPost, "/v1/traffic/ai/aircraft", board)
	assert.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"flight_id":"ai:op:ACA451"`)
	assert.Equal(t, "CYOW", flown.boarded.Airport, "written the way the navdata writes it")

	assert.Equal(t, http.StatusBadRequest, send(t, handler, http.MethodPost, "/v1/traffic/ai/aircraft", "{").Code)
	assert.Equal(t, http.StatusBadRequest,
		send(t, handler, http.MethodPost, "/v1/traffic/ai/aircraft", `{"callsign":"ACA451"}`).Code)

	list := get(t, handler, "/v1/traffic/ai/aircraft")
	assert.JSONEq(t, `{"aircraft":["ai:op:ACA451"]}`, list.Body.String())

	assert.Equal(t, http.StatusNoContent, send(t, handler, http.MethodDelete, "/v1/traffic/ai/aircraft/ai:op:ACA451", "").Code)
	missing := send(t, handler, http.MethodDelete, "/v1/traffic/ai/aircraft/ai:op:nobody", "")
	assert.Equal(t, http.StatusNotFound, missing.Code)
	assert.Contains(t, missing.Body.String(), "the ai fleet does not fly ai:op:nobody")

	flown.refuse = fleet.Refuse(fleet.Unplaceable, errors.New("CYOW publishes no stand \"99\""))
	refused := send(t, handler, http.MethodPost, "/v1/traffic/ai/aircraft", board)
	assert.Equal(t, http.StatusUnprocessableEntity, refused.Code)
	assert.Equal(t, "CYOW publishes no stand \"99\"\n", refused.Body.String())

	flown.refuse, flown.holding = nil, false
	queued := send(t, handler, http.MethodPost, "/v1/traffic/ai/aircraft", board)
	assert.Equal(t, http.StatusAccepted, queued.Code)
	assert.Contains(t, queued.Body.String(), `"queued":"board"`)
	leaving := send(t, handler, http.MethodDelete, "/v1/traffic/ai/aircraft/ai:op:other", "")
	assert.Equal(t, http.StatusAccepted, leaving.Code)
	assert.Contains(t, leaving.Body.String(), `"queued":"leave"`)
}

type fakeFleet struct {
	mu      sync.Mutex
	holding bool
	aboard  []string
	boarded fleet.BoardRequest
	refuse  error
}

func (f *fakeFleet) Aircraft(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.aboard...), nil
}

func (f *fakeFleet) Board(_ context.Context, request fleet.BoardRequest) (fleet.Boarded, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := "ai:op:" + request.Callsign
	if !f.holding {
		return fleet.Boarded{FlightID: id, Queued: true}, nil
	}
	if f.refuse != nil {
		return fleet.Boarded{}, f.refuse
	}
	f.boarded = request
	f.aboard = append(f.aboard, id)
	return fleet.Boarded{FlightID: id, Aircraft: map[string]string{"callsign": request.Callsign}}, nil
}

func (f *fakeFleet) Leave(_ context.Context, id string) (fleet.Left, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.holding {
		return fleet.Left{FlightID: id, Queued: true}, nil
	}
	for i, flown := range f.aboard {
		if flown == id {
			f.aboard = append(f.aboard[:i], f.aboard[i+1:]...)
			return fleet.Left{FlightID: id}, nil
		}
	}
	return fleet.Left{}, fleet.Refuse(fleet.NotFlown, errors.New("the ai fleet does not fly "+id))
}

type fakePictures struct{ pictures []surveillance.Picture }

func (f *fakePictures) SavePicture(context.Context, surveillance.Picture) (bool, error) {
	return true, nil
}
func (f *fakePictures) Pictures(context.Context) ([]surveillance.Picture, error) {
	return f.pictures, nil
}

type fakeFlow struct {
	mu     sync.Mutex
	recent []event.FlowRecord
	follow []event.FlowRecord
	after  []string
}

func (f *fakeFlow) RecentFlow(context.Context, int64) ([]event.FlowRecord, error) {
	return f.recent, nil
}

func (f *fakeFlow) ReadFlow(ctx context.Context, after string, _ int64, _ time.Duration) ([]event.FlowRecord, error) {
	f.mu.Lock()
	f.after = append(f.after, after)
	if len(f.follow) > 0 {
		out := f.follow
		f.follow = nil
		f.mu.Unlock()
		return out, nil
	}
	f.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (f *fakeFlow) readAfter() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.after...)
}

type chartOf struct{ asked *dashboard.Box }

func (c *chartOf) Chart(_ context.Context, box dashboard.Box) (dashboard.Chart, error) {
	*c.asked = box
	return dashboard.Chart{Airports: []dashboard.ChartAirport{{ICAO: "VVNB", Name: "Noi Bai", Latitude: 21.22, Longitude: 105.81, Major: true}}}, nil
}

// counts is a ThrottleStore in memory, one window for everything.
type counts struct {
	mu       sync.Mutex
	count    map[string]int64
	distinct map[string]map[string]bool
	marked   map[string]bool
}

func newCounts() *counts {
	return &counts{count: map[string]int64{}, distinct: map[string]map[string]bool{}, marked: map[string]bool{}}
}

func (c *counts) Count(_ context.Context, key string, _ time.Duration) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.count[key]++
	return c.count[key], nil
}

func (c *counts) Distinct(_ context.Context, key, member string, _ time.Duration) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.distinct[key] == nil {
		c.distinct[key] = map[string]bool{}
	}
	c.distinct[key][member] = true
	return int64(len(c.distinct[key])), nil
}

func (c *counts) Mark(_ context.Context, key string, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.marked[key] = true
	return nil
}

func (c *counts) Marked(_ context.Context, key string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.marked[key], nil
}

type redisStat = redisstore.StreamStat

// empty is shared state holding nothing; unreachable is shared state not
// answering.
type empty struct{}

func (*empty) Stats(context.Context, ...string) ([]redisStat, error) {
	return nil, nil
}
func (*empty) Tail(context.Context, string, int64) ([]event.Delivery, error) { return nil, nil }
func (*empty) TraceFlow(context.Context, string, int64) ([]event.FlowRecord, error) {
	return nil, nil
}

type unreachable struct{}

var errDown = errors.New("connection refused")

func (*unreachable) Stats(context.Context, ...string) ([]redisStat, error) { return nil, errDown }
func (*unreachable) Tail(context.Context, string, int64) ([]event.Delivery, error) {
	return nil, errDown
}
func (*unreachable) TraceFlow(context.Context, string, int64) ([]event.FlowRecord, error) {
	return nil, errDown
}
