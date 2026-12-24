package view_test

import (
	"encoding/json"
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
