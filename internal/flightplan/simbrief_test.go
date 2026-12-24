package flightplan_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
)

// One SimBrief answer, cut down to the fields a controller says out loud, with
// the synthetic navlog rows SimBrief really does put in the middle of a route.
const ofp = `{
  "fetch": {"status": "Success"},
  "origin": {"icao_code": "cyow", "plan_rwy": "25"},
  "destination": {"icao_code": "cyyz", "plan_rwy": "06l", "pos_lat": "43.6772", "pos_long": "-79.6306"},
  "general": {"initial_altitude": "24000", "route": "DCT PLYMH V300 KEDAK DCT"},
  "aircraft": {"icaocode": "b738"},
  "navlog": {"fix": [
    {"ident": "PLYMH", "type": "wpt", "pos_lat": "45.1", "pos_long": "-75.9"},
    {"ident": "TOC", "type": "ltlg", "pos_lat": "45.3", "pos_long": "-76.4"},
    {"ident": "KEDAK", "type": "wpt", "pos_lat": "44.2", "pos_long": "-78.1"},
    {"ident": "NOWHERE", "type": "wpt", "pos_lat": "0", "pos_long": "0"}
  ]}
}`

func fetcher(t *testing.T, status int, body string) (*flightplan.SimBrief, *string) {
	t.Helper()
	asked := new(string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = r.URL.RawQuery
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return flightplan.NewSimBrief(flightplan.SimBriefConfig{
		Endpoint: server.URL, HTTP: server.Client(),
		Now: func() time.Time { return time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC) },
	}), asked
}

func TestTheFiledPlanIsReadDownToWhatAControllerSays(t *testing.T) {
	client, asked := fetcher(t, http.StatusOK, ofp)

	plan, err := client.Fetch(context.Background(), "123456")
	require.NoError(t, err)

	assert.Contains(t, *asked, "userid=123456", "the pilot's own identity and nothing else")
	assert.NotContains(t, *asked, "callsign")
	assert.Equal(t, "CYOW", plan.Origin, "upper cased, because a clearance is read out")
	assert.Equal(t, "CYYZ", plan.Destination)
	assert.InDelta(t, 24000, plan.CruiseAltFt, 0.5)
	assert.Equal(t, "B738", plan.AircraftICAO)
	assert.Equal(t, "DCT PLYMH V300 KEDAK DCT", plan.Route)
	assert.Equal(t, "PLYMH", plan.FirstFix(), "DCT is not a place")
	assert.Equal(t, "simbrief", plan.Source)
	assert.Equal(t, "25", plan.DepartureRunway, "the runways the plan was made for")
	assert.Equal(t, "06L", plan.ArrivalRunway)
}

// SimBrief writes top-of-climb and step-climb rows into the navlog as
// latitude/longitude points. They are arithmetic on a fuel burn rather than
// places, and clearing an aircraft direct to one would send it somewhere that
// is in nobody's database, including the pilot's own FMS.
func TestArithmeticIsNotAFix(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK, ofp)

	plan, err := client.Fetch(context.Background(), "123456")
	require.NoError(t, err)

	var idents []string
	for _, fix := range plan.Fixes {
		idents = append(idents, fix.Ident)
	}
	assert.Equal(t, []string{"PLYMH", "KEDAK"}, idents,
		"TOC is not a fix, and null island is not a place anybody filed")
}

// A pilot who has not filed today is the ordinary case. SimBrief answers 200
// and says so in its own field, which must not read as a broken console.
func TestNoPlanFiledIsAnAnswerRatherThanAFailure(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK, `{"fetch":{"status":"Error: No flight plan"}}`)

	_, err := client.Fetch(context.Background(), "123456")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "No flight plan")
}

func TestFetchingNeedsSomebodyToFetchFor(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK, ofp)
	_, err := client.Fetch(context.Background(), "  ")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pilot ID")
}

// A plan with nowhere to go is not a plan a clearance limit can be read out of,
// which is the only reason this console wants one at all.
func TestAPlanWithNoDestinationClearsNobody(t *testing.T) {
	plan := flightplan.Plan{FlightID: "f1", FiledAt: time.Now()}
	require.Error(t, plan.Validate())

	plan.Destination = "CYYZ"
	require.NoError(t, plan.Validate())
}

func TestTheFirstFixSkipsWhatIsNotAPlace(t *testing.T) {
	assert.Equal(t, "SUNOL", (&flightplan.Plan{Route: "DCT SUNOL/N0120F110 DCT"}).FirstFix(),
		"the speed and level a planner appends are not part of the name")
	assert.Equal(t, "", (&flightplan.Plan{Route: strings.TrimSpace("  ")}).FirstFix())
}

// The callsign is the single most important field in this file for a facility
// with more than one pilot in it: a transmission that names nobody is heard by
// everybody, and answered by whoever guesses it was for them.
func TestTheFiledCallsignIsWhatTheStripSays(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK,
		`{"fetch":{"status":"Success"},"destination":{"icao_code":"cyyz"},"atc":{"callsign":"aca123"}}`)

	plan, err := client.Fetch(context.Background(), "1")
	require.NoError(t, err)
	assert.Equal(t, "ACA123", plan.Callsign, "read out on the radio, so upper cased")
}

// A dispatcher who left the callsign blank still filed an airline and a flight
// number, which is how a callsign is built when nobody wrote one down.
func TestACallsignIsBuiltFromTheAirlineAndTheNumber(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK,
		`{"fetch":{"status":"Success"},"destination":{"icao_code":"cyyz"},`+
			`"general":{"icao_airline":"ACA","flight_number":"123"}}`)

	plan, err := client.Fetch(context.Background(), "1")
	require.NoError(t, err)
	assert.Equal(t, "ACA123", plan.Callsign)
}

// And neither is guessed at. A plan with no callsign in it leaves the console
// with whatever the simulator says the aircraft is called.
func TestNoFiledCallsignIsNotInvented(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK,
		`{"fetch":{"status":"Success"},"destination":{"icao_code":"cyyz"},"general":{"icao_airline":"ACA"}}`)

	plan, err := client.Fetch(context.Background(), "1")
	require.NoError(t, err)
	assert.Empty(t, plan.Callsign)
}

// The bug that lost a real pilot their whole flight plan.
//
// SimBrief's JSON is converted from its XML, and an element with no content
// converts to an empty object rather than an empty string. A private flight has
// no airline, so it comes back as "icao_airline":{} — and because a decode
// failure fails the whole document, one empty element cost the pilot every
// other field in it:
//
//	no flight plan: simbrief: decode: json: cannot unmarshal object into
//	Go struct field .general.icao_airline of type string
func TestAnEmptyElementDoesNotLoseTheWholePlan(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK, `{
	  "fetch": {"status": "Success"},
	  "origin": {"icao_code": "cyyz"},
	  "destination": {"icao_code": "cyul", "pos_lat": "45.4706", "pos_long": "-73.7408"},
	  "general": {"initial_altitude": "29000", "route": "DCT VERBO DCT", "icao_airline": {}, "flight_number": {}},
	  "atc": {"callsign": {}},
	  "aircraft": {"icaocode": "sf50"},
	  "navlog": {"fix": [{"ident": "VERBO", "type": "wpt", "pos_lat": "45.1", "pos_long": "-74.5"}]}
	}`)

	plan, err := client.Fetch(context.Background(), "123456")
	require.NoError(t, err, "one empty element must not cost the pilot the document")
	assert.Equal(t, "CYYZ", plan.Origin)
	assert.Equal(t, "CYUL", plan.Destination)
	assert.InDelta(t, 29000, plan.CruiseAltFt, 0.5)
	assert.Equal(t, "SF50", plan.AircraftICAO)
	assert.Equal(t, "DCT VERBO DCT", plan.Route)
	assert.Equal(t, "VERBO", plan.FirstFix())
	assert.Empty(t, plan.Callsign, "there was no airline and no callsign, and none is invented")
	require.Len(t, plan.Fixes, 1)
}

// Every other shape that conversion produces, in one place. A null, an array
// and a number all mean something other than "fail the document".
func TestSimBriefsOtherEmptyShapesAreReadForWhatTheyMean(t *testing.T) {
	client, _ := fetcher(t, http.StatusOK, `{
	  "fetch": {"status": "Success"},
	  "origin": {"icao_code": null},
	  "destination": {"icao_code": "cyul", "pos_lat": 45.4706, "pos_long": []},
	  "general": {"initial_altitude": 29000, "route": {}},
	  "aircraft": {"icaocode": "sf50"}
	}`)

	plan, err := client.Fetch(context.Background(), "123456")
	require.NoError(t, err)
	assert.Empty(t, plan.Origin, "a null element is an element with nothing in it")
	assert.Equal(t, "CYUL", plan.Destination)
	assert.InDelta(t, 45.4706, plan.DestLatDeg, 0.0001, "a number is carried through as written")
	assert.Zero(t, plan.DestLonDeg)
	assert.InDelta(t, 29000, plan.CruiseAltFt, 0.5)
	assert.Empty(t, plan.Route)
}
