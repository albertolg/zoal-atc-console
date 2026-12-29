package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// denverDeparture is Ground at Denver with one departure for 34L, asking for what intent
// says at the time.
func denverDeparture(t *testing.T, zones contract.SurfaceZones, callsign string, intent *string) *scenario.Harness {
	t.Helper()
	body, err := os.ReadFile("testdata/kden_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
			return judging(*intent, 0.95, map[string]string{"destination": "runway 34L"}).Invoke(ctx, request)
		}), Zones: zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "34L"}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: callsign, Callsign: callsign})
	return h.Station(contract.StationView{ID: "KDEN_GND", Facility: "KDEN", FrequencyHz: groundChannel}).Tune(groundChannel)
}

// ual1770 landed on 35R, was sent to gate B65 over 35L, and is lent to Tower at the
// line. Its way on goes by Green over the junction behind gate B69.
func ual1770(t *testing.T, zones *authority) *scenario.Harness {
	t.Helper()
	inUse := "34R"
	h := denverFor(t, "UAL1770", "Gate B65", &inUse, zones)
	landed := standing(39.85279, -104.642929, 299.1)
	_, err := h.World(landed).Pilot(t.Context(), "Ground, request taxi to gate B65")
	require.NoError(t, err)
	require.Contains(t, heldAtDenver(t, zones, "UAL1770"), "past a crossing intersection:j98", "the way recorded")
	line := standing(39.86495, -104.65560, 270)
	for range 4 {
		h.Advance(4 * time.Second)
		tick(t, h, line)
	}
	_, err = h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", "35L"))
	require.NoError(t, err)
	return h
}

func heldAtDenver(t *testing.T, zones *authority, flightID string) []string {
	t.Helper()
	held, err := zones.Held(t.Context(), "KDEN", flightID)
	require.NoError(t, err)
	places := make([]string, 0, len(held))
	for _, zone := range held {
		places = append(places, zone.Place)
	}
	return places
}

// giveBack is Tower refusing the crossing for a minute.
func giveBack(t *testing.T, waiting *scenario.Harness) {
	t.Helper()
	outcome, err := waiting.Coordination(t.Context(), aboutTheWay("tower.way_beyond_returned", ""))
	require.NoError(t, err)
	require.Equal(t, "ground_way_beyond_given_back", outcome.NoActionReason)
}

func aboutTheWay(kind, question string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{"runway": "35L", "requestId": question})
	return contract.CoordinationEvent{Kind: kind, From: contract.RoleTower, To: contract.RoleGround, Payload: payload, FromStation: "KDEN_TWR"}
}

var atGateB69 = parked{"UAL1561", 39.859342, -104.666107, 180}

// asks is what Ground tells an aircraft that calls from a place.
func asks(t *testing.T, h *scenario.Harness, at parked, tracks ...contract.Track) string {
	t.Helper()
	outcome, err := h.World(standing(at.lat, at.lon, at.faces, tracks...)).Pilot(t.Context(), "Ground, ready")
	require.NoError(t, err)
	require.NotNil(t, outcome.Transmission)
	return outcome.Transmission.Text
}

// At a simulated Denver UAL1770 gave its way back in minute 133 of the flight, and in
// the same second UAL1561 was pushed onto the one junction the two shared. Its way out
// was full of aircraft coming up Hotel. It stood there to the end, and UAL1770 at the
// line for 35L with it, and eight behind.
func TestAPushDoesNotEndOnAJunctionOfAWayGivenBack(t *testing.T) {
	zones := newAuthority()
	waiting := ual1770(t, zones)
	for _, zone := range contract.ZonesAlong("KDEN", "SWA1030", "taxi", time.Time{}, []string{"n598", "j63", "j72", "n597", "n402"}) {
		zones.give(zone)
	}
	giveBack(t, waiting)

	push := "pushback_request"
	assert.Contains(t, asks(t, denverDeparture(t, zones, "UAL1561", &push), atGateB69), "hold position")
	assert.Empty(t, heldAtDenver(t, zones, "UAL1561"))

	answered, err := waiting.Coordination(t.Context(), aboutTheWay("tower.way_beyond_wanted", "one"))
	require.NoError(t, err)
	require.Len(t, answered.Coordination, 1, "its way is free")
	assert.Equal(t, "ground.way_beyond_held", answered.Coordination[0].Kind)
}

// Pushed before, it is given its route out over the marks: with its way clear, the
// marks of UAL1770 alone kept it there, and it kept UAL1770 at the line. SWA1795 stood
// ahead of it on Green, so it was told to hold first and its route planned again.
func TestAnAircraftPushedOntoAWantedWayIsGivenItsRouteOut(t *testing.T) {
	onGreen := parked{"UAL1561", 39.86006, -104.66602, 270}
	now := scenarioNow
	swa1795 := func() contract.Track { return stopped("SWA1795", 39.86008, -104.67267, now) }
	zones := newAuthority()
	waiting := ual1770(t, zones)
	giveBack(t, waiting)
	intent := "pushback_request"
	ual1561 := denverDeparture(t, zones, "UAL1561", &intent)
	require.Contains(t, asks(t, ual1561, atGateB69), "push back approved", "its whole way out is free")
	asked, err := waiting.Coordination(t.Context(), aboutTheWay("tower.way_beyond_wanted", "one"))
	require.NoError(t, err)
	require.Empty(t, asked.Coordination, "UAL1561 is on it")

	intent = "taxi_request"
	require.Contains(t, asks(t, ual1561, onGreen, swa1795()), "hold position")
	said := ""
	for i := 0; i < 60 && said == ""; i++ {
		now = now.Add(4 * time.Second)
		ual1561.Advance(4 * time.Second)
		if outcome := tick(t, ual1561, standing(onGreen.lat, onGreen.lon, onGreen.faces, swa1795())); outcome.Transmission != nil {
			said = outcome.Transmission.Text
		}
	}
	assert.Contains(t, said, "taxi to runway three four left")

	// Anybody else is still refused.
	other := denverDeparture(t, zones, "UAL2269", &intent)
	assert.NotContains(t, asks(t, other, parked{"UAL2269", 39.86006, -104.66610, 270}), "taxi to runway")
}

// UAL2772 waited 47 minutes at the same line. Tower did not ask while others had the
// runway, up to four and a half minutes at a time, and eight new routes and pushes went
// out over its way as soon as the mark had lapsed.
func TestAPlaceInLineOutlastsAPauseInTheAsking(t *testing.T) {
	zones := newAuthority()
	waiting := ual1770(t, zones)
	giveBack(t, waiting)
	zones.give(contract.Segment("KDEN", "UAL1262", "n1085", "n333"))
	_, err := waiting.Coordination(t.Context(), aboutTheWay("tower.way_beyond_wanted", "one"))
	require.NoError(t, err)
	held, err := zones.Held(t.Context(), "KDEN", "UAL1770")
	require.NoError(t, err)
	marks := 0
	for _, zone := range held {
		if strings.HasPrefix(zone.Place, "wanted for a crossing ") {
			marks++
			assert.Greater(t, zone.Until.Sub(scenarioNow), 4*time.Minute+34*time.Second, zone.Place)
		}
	}
	assert.NotZero(t, marks)
}
