package view_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/web/model"
	"github.com/x-z7a/zoal-atc-console/internal/web/view"
)

// A route keeps its shape and loses everything it is worth crawling for: the
// waypoints are elsewhere and renamed, the route string names fixes nothing
// publishes, the flight is still the flight it was asked for.
func TestAPoisonedRouteKeepsItsShape(t *testing.T) {
	served := `{"flight_id":"ai:tt:5806:20261128","callsign":"POE2616","origin":"KBOS","destination":"CYYZ",` +
		`"route":"BOMET8 TALEB DCT KANIK","fixes":[{"ident":"TALEB","latitude_deg":45.1,"longitude_deg":-75.2,"altitude_ft":11000}],` +
		`"path":[[45.1,-75.2],[45.3,-75.6]]}`
	var got map[string]any
	require.NoError(t, json.Unmarshal(view.Poison([]byte(served)), &got))

	assert.Equal(t, "ai:tt:5806:20261128", got["flight_id"], "the identifier a client joins on")
	assert.Equal(t, "POE2616", got["callsign"])
	assert.NotEqual(t, "KBOS", got["origin"])
	assert.Len(t, got["origin"], 4)

	route := strings.Fields(got["route"].(string))
	require.Len(t, route, 4)
	assert.Equal(t, "DCT", route[2])
	assert.NotEqual(t, "TALEB", route[1])

	fix := got["fixes"].([]any)[0].(map[string]any)
	assert.NotEqual(t, "TALEB", fix["ident"])
	assert.Len(t, fix["ident"], 5)
	assert.Greater(t, math.Abs(fix["latitude_deg"].(float64)-45.1)+math.Abs(fix["longitude_deg"].(float64)+75.2), 0.06)
	assert.NotEqual(t, 11000.0, fix["altitude_ft"])

	path := got["path"].([]any)
	require.Len(t, path, 2)
	first := path[0].([]any)
	assert.Greater(t, math.Hypot(first[0].(float64)-45.1, first[1].(float64)+75.2), 0.06)

	assert.Equal(t, view.Poison([]byte(served)), view.Poison([]byte(served)), "the same answer every time")
}

// An event stream is poisoned event by event, so it still streams.
func TestAPoisonedStreamStillStreams(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	poisoned := view.NewPoisonWriter(c.Writer)
	poisoned.Header().Set("Content-Type", "text/event-stream")
	_, err := fmt.Fprint(poisoned, "event: route\ndata: {\"flight_id\":\"f1\",\"fixes\":[{\"ident\":\"TALEB\",\"latitude_deg\":45.1}]}\n")
	require.NoError(t, err)
	assert.Empty(t, recorder.Body.String(), "half an event is held")
	_, err = fmt.Fprint(poisoned, "\n: heartbeat\n\n")
	require.NoError(t, err)
	poisoned.Flush()

	body := recorder.Body.String()
	assert.True(t, strings.HasPrefix(body, "event: route\ndata: {"), body)
	assert.Contains(t, body, `"flight_id":"f1"`)
	assert.NotContains(t, body, "TALEB")
	assert.NotContains(t, body, "45.1,")
	assert.True(t, strings.HasSuffix(body, ": heartbeat\n\n"), body)
	poisoned.Finish()
	assert.Equal(t, http.StatusOK, recorder.Code)
}

// A JSON answer is held until the controller returns, and poisoned whole.
func TestAPoisonedAnswerIsPoisonedWhole(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	poisoned := view.NewPoisonWriter(c.Writer)
	c.Writer = poisoned
	view.Fresh(c, map[string]any{"flight_id": "f1", "latitude_deg": 45.1})
	assert.Empty(t, recorder.Body.String(), "held until the controller returns")
	poisoned.Finish()
	var got map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
	assert.Equal(t, "f1", got["flight_id"])
	assert.NotEqual(t, 45.1, got["latitude_deg"])
}

// poisoned is one field of an answer as a crawler reads it.
func poisoned(t *testing.T, key string, value any) any {
	t.Helper()
	body, err := json.Marshal(map[string]any{key: value})
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(view.Poison(body), &got))
	require.Contains(t, got, key)
	return got[key]
}

// Every number worth crawling for is another number of the same kind: a
// heading no compass has, or an altitude below the sea, would say the answer
// had been altered.
func TestAPoisonedNumberIsWrongAndStillPlausible(t *testing.T) {
	for _, c := range []struct {
		key      string
		low, top float64
		values   []float64
	}{
		{"lat", -90, 90, []float64{-89.95, -45.5, 0, 45.1, 89.95}},
		{"longitude_deg", -180, 180, []float64{-179.99, -75.2, 0, 105.8, 179.99}},
		{"alt_ft", 0, 60000, []float64{5000, 11000, 37000}},
		{"frequency_hz", 100e6, 140e6, []float64{118_700_000, 121_800_000, 133_250_000}},
		{"heading_deg", 0, 360, []float64{1, 90, 271, 359}},
		{"gs_kts", 0, 1000, []float64{140, 251, 470}},
	} {
		for _, value := range c.values {
			got := poisoned(t, c.key, value).(float64)
			assert.NotEqual(t, value, got, "%s %v", c.key, value)
			assert.GreaterOrEqual(t, got, c.low, "%s %v", c.key, value)
			assert.LessOrEqual(t, got, c.top, "%s %v", c.key, value)
		}
	}
	for _, code := range []float64{1200, 4271, 7000} {
		got := poisoned(t, "squawk_code", code).(float64)
		assert.NotEqual(t, code, got)
		assert.Regexp(t, "^[0-7]{1,4}$", fmt.Sprintf("%.0f", got), "a transponder has no 8 or 9")
	}
}

func TestAPoisonedOutlineStaysOnTheMap(t *testing.T) {
	outline := [][2]float64{{89.89, 179.99}, {-89.89, -179.99}, {0, 180}, {51.5, -0.1}}
	got := poisoned(t, "points", outline).([]any)
	require.Len(t, got, len(outline))
	for i, element := range got {
		point := element.([]any)
		require.Len(t, point, 2)
		assert.NotEqual(t, []any{outline[i][0], outline[i][1]}, point)
		assert.LessOrEqual(t, math.Abs(point[0].(float64)), 90.0)
		assert.LessOrEqual(t, math.Abs(point[1].(float64)), 180.0)
	}
}

// A runway is renumbered and keeps its side, so it still reads as a runway.
func TestAPoisonedRunwayKeepsItsShape(t *testing.T) {
	for _, key := range []string{"runway", "arrival_runway"} {
		got := poisoned(t, key, "24L")
		assert.NotEqual(t, "24L", got, key)
		assert.Regexp(t, `^\d\dL$`, got, key)
	}
}

// What a client joins, counts and reads by is left as it was: an answer that
// no longer held together would say it had been altered.
func TestPoisonLeavesAloneWhatHoldsAnAnswerTogether(t *testing.T) {
	served := `{"callsign":"ACA451","connected":true,"count":3,"facility":"CZYZ","filed":null,"origin":"",` +
		`"revision":104729,"text":"cleared to land"}` + "\n"
	assert.Equal(t, served, string(view.Poison([]byte(served))))
	assert.Equal(t, "not json", string(view.Poison([]byte("not json"))))
}

// A refusal is a line of text, and reads as one to a crawler too.
func TestAnAnswerThatIsNotJSONIsHeldAndSentUnaltered(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	fed := view.NewPoisonWriter(c.Writer)
	c.Writer = fed
	view.Text(c, http.StatusBadRequest, "flight is required")
	fed.Finish()
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Equal(t, "flight is required\n", recorder.Body.String())
}

// A poisoned body is another length than the true one, so a length set for the
// true one would cut it short.
func TestAPoisonedAnswerDoesNotClaimTheTrueLength(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	fed := view.NewPoisonWriter(c.Writer)
	fed.Header().Set("Content-Type", "application/json")
	fed.Header().Set("Content-Length", "12")
	_, err := fed.WriteString(`{"lat":45.1}`)
	require.NoError(t, err)
	fed.Finish()
	assert.Empty(t, recorder.Header().Get("Content-Length"))
	assert.NotContains(t, recorder.Body.String(), "45.1}")
}

// gone is a browser that has left: nothing written to it arrives.
type gone struct{ gin.ResponseWriter }

func (*gone) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// The stream behind a poisoned writer stops when its reader leaves, which it
// learns only from the write.
func TestAPoisonedStreamSaysWhenItsReaderHasGone(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Writer = view.NewPoisonWriter(&gone{ResponseWriter: c.Writer})
	stream := view.OpenStream(c)
	assert.ErrorContains(t, stream.Event("", "route", 1), "broken pipe")
}

func TestMetricsAreWrittenInTheTextFormat(t *testing.T) {
	text := view.Prometheus(model.Metrics{Families: []model.Family{
		{Name: "atc_up", Kind: "gauge", Help: "Up.", Samples: []model.Sample{{Value: 1}}},
		{Name: "atc_lag", Kind: "gauge", Help: "Lag.", Samples: []model.Sample{
			{Labels: []model.Label{{Name: "stream", Value: "a"}, {Name: "group", Value: `b"c`}}, Value: 12},
		}},
		{Name: "atc_none", Kind: "gauge", Help: "Nothing yet."},
	}})
	assert.Equal(t, "# HELP atc_up Up.\n# TYPE atc_up gauge\natc_up 1\n"+
		"# HELP atc_lag Lag.\n# TYPE atc_lag gauge\natc_lag{stream=\"a\",group=\"b\\\"c\"} 12\n"+
		"# HELP atc_none Nothing yet.\n# TYPE atc_none gauge\n", text)
}

// The board writes these its own short way, and they are worth as much to a
// crawler as the ones spelled out.
func TestTheBoardsShortNamesArePoisonedToo(t *testing.T) {
	for _, code := range []string{"4271", "1200", "0000", "7777"} {
		got := poisoned(t, "squawk", code)
		assert.NotEqual(t, code, got)
		assert.Regexp(t, "^[0-7]{4}$", got, "a transponder has no 8 or 9")
	}
	for _, key := range []string{"hdg", "trk", "true_deg"} {
		got := poisoned(t, key, 271.0).(float64)
		assert.NotEqual(t, 271.0, got, key)
		assert.GreaterOrEqual(t, got, 0.0, key)
		assert.Less(t, got, 360.0, key)
	}
	for _, key := range []string{"next", "toward", "transition"} {
		assert.Regexp(t, "^[A-Z]{5}$", poisoned(t, key, "TALEB"), key)
		assert.NotEqual(t, "TALEB", poisoned(t, key, "TALEB"), key)
	}
	assert.Equal(t, 5.0, poisoned(t, "tracks", 5), "a count is not a heading")
	assert.Equal(t, 3.0, poisoned(t, "next", 3), "a place in the list of points, not a fix")
}
