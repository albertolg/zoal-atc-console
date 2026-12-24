package tower_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	towerChannel     contract.FrequencyHz = 118800000
	groundChannel    contract.FrequencyHz = 121900000
	departureChannel contract.FrequencyHz = 128175000
)

// observedAt is eight minutes before the harness clock, so the field's report
// is current.
var observedAt = time.Date(2026, 1, 1, 11, 52, 0, 0, time.UTC)

// Ottawa, with the two runways that cross. 07/25 is the one these scenarios
// work; 14/32 exists so a crossing has somewhere to happen.
var places = map[string][2]float64{
	"threshold07": {45.3132, -75.6813},
	"threshold25": {45.3283, -75.6489},
	"onrunway":    {45.32075, -75.6651},
	"holdshort25": {45.327551, -75.648194},
	// A hold line for 07/25, a hundred metres from the centreline. That is
	// where an aircraft correctly holding short actually stands — inside the
	// margin that used to mean "on the runway", which is why a crossing that
	// had not started could never be told from one in progress.
	"holdshort07":  {45.321499, -75.665806},
	"taxiwayclear": {45.3300, -75.6600},
	// On the approach to 25, which comes in from the northeast: a mile out and
	// five miles out along the extended centreline.
	"shortfinal25": {45.332909, -75.63089},
	"fivemile25":   {45.355952, -75.540838},
	// Nine miles west of the field, on no final at all: where SKW3911 called
	// Santa Ana Tower from (T47).
	"ninemileswest": {45.3283, -75.8623},
}

func cyow() contract.Surface {
	return contract.Surface{
		AirportID: "CYOW",
		Name:      "Ottawa Macdonald-Cartier",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "07", LatitudeDeg: places["threshold07"][0], LongitudeDeg: places["threshold07"][1]},
				{Ident: "25", LatitudeDeg: places["threshold25"][0], LongitudeDeg: places["threshold25"][1]},
			}, WidthFt: 200},
			{Ends: []contract.RunwayEnd{
				{Ident: "14", LatitudeDeg: 45.3306, LongitudeDeg: -75.6764},
				{Ident: "32", LatitudeDeg: 45.3155, LongitudeDeg: -75.6597},
			}, WidthFt: 200},
		},
	}
}

// cyyz is Toronto's parallel pair, where "15/33" names two runways and only
// the suffix tells them apart.
func cyyz() contract.Surface {
	return contract.Surface{
		AirportID: "CYYZ",
		Name:      "Toronto Lester B Pearson Intl",
		Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{
				{Ident: "15L", LatitudeDeg: 43.6928180, LongitudeDeg: -79.6433064},
				{Ident: "33R", LatitudeDeg: 43.6708054, LongitudeDeg: -79.6145525},
			}, WidthFt: 200},
			{Ends: []contract.RunwayEnd{
				{Ident: "15R", LatitudeDeg: 43.6860582, LongitudeDeg: -79.6527035},
				{Ident: "33L", LatitudeDeg: 43.6679725, LongitudeDeg: -79.6290810},
			}, WidthFt: 200},
		},
	}
}

// oneRunway is a field with nothing to choose between, where a pilot who names
// no runway still means one.
func oneRunway() contract.Surface {
	field := cyow()
	field.AirportID = "CYND"
	field.Runways = field.Runways[:1]
	return field
}

func surfaces() contract.Surfaces {
	return contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
		switch strings.ToUpper(airport) {
		case "CYOW":
			return cyow(), true, nil
		case "CYND":
			return oneRunway(), true, nil
		case "CYYZ":
			return cyyz(), true, nil
		default:
			return contract.Surface{}, false, nil
		}
	})
}

var positions = map[string][]contract.StationView{
	"CYOW": {
		{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
		{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
		{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 128175000},
	},
	// A field with a tower and nobody else on it.
	"CYND": {
		{ID: "CYND_TWR", Facility: "CYND", Role: contract.RoleTower, FrequencyHz: towerChannel},
	},
}

func stations() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		return positions[strings.ToUpper(strings.TrimSpace(icao))], nil
	})
}

func reporting(at time.Time, wind contract.Wind) contract.Weather {
	return contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
		return contract.Observation{Station: station, ObservedAt: at, Wind: wind}, true, nil
	})
}

// authority is the scenarios' runway authority, and one that can be out of
// reach.
type authority struct {
	*scenario.Runways
	fail bool
}

func newAuthority() *authority {
	return &authority{Runways: scenario.NewRunways()}
}

func (a *authority) Hold(ctx context.Context, hold contract.RunwayHold) (contract.RunwayHold, bool, error) {
	if a.fail {
		return contract.RunwayHold{}, false, fmt.Errorf("runway authority is unreachable")
	}
	return a.Runways.Hold(ctx, hold)
}

// held reports what a test set up or expects to find on a piece of pavement.
func (a *authority) held(facility, runway string) (contract.RunwayHold, bool) {
	return a.Held(facility, runway)
}

// givenTo puts a runway in somebody else's hands before the scenario starts.
func (a *authority) givenTo(flightID, runway, purpose string) {
	a.Give(flightID, runway, purpose)
}

// readbackWindow mirrors the package's own readback window, so a scenario can
// step past a deadline the controller set for itself.
const readbackWindow = 20 * time.Second

// judging is a model that reads every transmission the same way, so the
// scenarios exercise Tower's policy rather than a language model.
func judging(kind string, confidence float64, slots map[string]string) contract.LanguageModel {
	return scenario.Judging(kind, confidence, slots)
}

// judgementStub is one transmission as this role's judge reads it.
type judgementStub = scenario.Judgement

// speaking lets one scenario feed several transmissions in sequence, which is
// what a whole-Tower scenario needs: a request, then a readback.
type speaking struct {
	turns []judgementStub
	spoke int
	// readback is what the shared readback check concludes for this scenario.
	// Unset means the pilot read it back correctly.
	readback readbackVerdict
}

func (s *speaking) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	return scenario.ReplyInTurn(request, s.turns, &s.spoke, s.readback)
}

// ottawa is a Tower working CYOW, with the field, the runway authority, the
// position directory and the field's own weather in front of it.
func ottawa(t *testing.T, model contract.LanguageModel) (*scenario.Harness, *authority) {
	t.Helper()
	runways := newAuthority()
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: runways,
		Stations: stations(), Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	return h, runways
}

func working(t *testing.T, facility, station string, deps tower.Dependencies) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(tower.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: station, Facility: facility, FrequencyHz: towerChannel})
	h.Tune(towerChannel)
	return h
}

func towerState(t *testing.T, h *scenario.Harness) tower.State {
	t.Helper()
	snapshot, err := h.State(context.Background())
	require.NoError(t, err)
	var state tower.State
	require.NoError(t, scenario.DecodeState(snapshot, &state))
	return state
}

// at puts the aircraft somewhere, on the ground or in the air.
func at(where string, onGround bool) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: places[where][0], LongitudeDeg: places[where][1], OnGround: onGround,
	}}
}

// withTraffic adds another aircraft to the picture.
func withTraffic(view contract.WorldView, where, callsign string) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "track-" + callsign, Class: contract.TrackParticipant, Callsign: callsign,
		LatitudeDeg: places[where][0], LongitudeDeg: places[where][1], OnGround: true,
	})
	return view
}

// lentToCross is Ground handing the aircraft over for a runway in its way, in
// the shape Ground actually sends.
func lentToCross(runway, destination string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{
		"runway": runway, "callsign": "TEST123",
		"purpose": "crossing", "destination": destination,
	})
	return contract.CoordinationEvent{
		Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower,
		Payload: payload,
	}
}

func groundHandoff(runway string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{"runway": runway, "callsign": "TEST123"})
	return contract.CoordinationEvent{
		Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower,
		Payload: payload,
	}
}

// checksIn is the pilot's first call on this frequency, which for an aircraft
// lent here to cross is all the asking it has to do.
func checksIn(t *testing.T, h *scenario.Harness) atcruntime.Result {
	t.Helper()
	result, err := h.Pilot(context.Background(), "tower, test one two three, holding short")
	require.NoError(t, err)
	return result
}

func coordinated(t *testing.T, effects []contract.CoordinationEffect, kind string) contract.CoordinationEffect {
	t.Helper()
	for _, effect := range effects {
		if effect.Kind == kind {
			return effect
		}
	}
	t.Fatalf("no %s coordination in %v", kind, effects)
	return contract.CoordinationEffect{}
}

// readyThenReadsBack is a pilot asking for a runway and then reading back the
// line-up-and-wait they are given: a takeoff clearance waits for that (T34).
func readyThenReadsBack(runway string) *speaking {
	return &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": runway}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": runway}},
	}}
}

// readsBackLineUp is the pilot saying the line-up back.
func readsBackLineUp(t *testing.T, h *scenario.Harness) {
	t.Helper()
	_, err := h.Pilot(context.Background(), "runway two five, line up and wait, test one two three")
	require.NoError(t, err)
	require.True(t, towerState(t, h).Clearance.ReadBack, "the line-up was read back")
}
