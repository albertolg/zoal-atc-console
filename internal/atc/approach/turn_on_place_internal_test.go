package approach

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ils28C is O'Hare's ILS to 28C, joined at 4,000 feet.
var ils28C = contract.Procedure{
	Kind: contract.ProcedureApproach, Ident: "I28C", Approach: contract.ApproachILS, Runways: []string{"28C"},
	Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
		{Fix: "FAF", Path: "IF", AltitudeFt: 4000, AltitudeRule: "@"},
		{Fix: "RW28C", Path: "CF", CourseDeg: 273, AltitudeFt: 700, AltitudeRule: "@"},
	}}},
}

// skw5674 is an arrival on its base to 28C where it was when it was cleared the
// first time in the recorded flight, and what is said to it.
func skw5674(t *testing.T, state State, at time.Time) (*contract.Transmission, State) {
	t.Helper()
	cleared, state := arrivalTo28C(t, state, at, onItsBase, nil)
	require.NotNil(t, cleared)
	require.NotNil(t, state.Approach, "%s", cleared.Text)
	return cleared, state
}

// onItsBase is where SKW5674 was, 16.7 miles out and flying south to the final.
var onItsBase = contract.AircraftState{LatitudeDeg: 41.98192, LongitudeDeg: -87.520022, AltitudeFtMSL: 4000,
	HeadingDeg: 180.7, GroundTrackDeg: 180.7, GroundTrackKnown: true, GroundspeedKts: 210, IndicatedAirspeedKts: 210}

// arrivalTo28C is one report of an arrival to 28C, and what is said to it.
func arrivalTo28C(t *testing.T, state State, at time.Time, ownship contract.AircraftState, weather contract.Weather) (*contract.Transmission, State) {
	t.Helper()
	m := ohareApproach(givenRunway{"skw5674": "28C"})
	m.weather = weather
	m.stations = contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{{ID: "KORD_TWR", Facility: "KORD", Role: contract.RoleTower, FrequencyHz: 127925000}}, nil
	})
	m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KORD", Country: "United States", LatitudeDeg: 41.9786, LongitudeDeg: -87.9048, ElevationFt: 680,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: 3, MagneticVariationKnown: true, Procedures: []contract.Procedure{ils28C}}, true, nil
	})
	input := contract.Input{EventID: "report " + at.Format(time.TimeOnly), OccurredAt: at,
		Flight:  contract.FlightView{ID: "skw5674", Callsign: "SKW5674", ActiveFrequencyHz: 119000000},
		Station: contract.StationView{ID: "KORD_APP", Facility: "KORD", Role: contract.RoleApproach, FrequencyHz: 119000000},
		World:   contract.WorldView{Ownship: ownship}}
	outcome, err := m.observe(t.Context(), state, input)
	require.NoError(t, err)
	outcome, err = perishable(state, input, outcome)
	require.NoError(t, err)
	after, err := m.Reduce(encodeState(state), outcome.Events)
	require.NoError(t, err)
	state, err = decodeState(after)
	require.NoError(t, err)
	return outcome.Transmission, state
}

func onItsBaseTo28C(at time.Time) State {
	return State{SchemaVersion: stateSchema, Facility: "KORD", Identified: true, Runway: "28C", AltimeterGiven: true,
		Assigned:  &Assignment{ID: "base", AltitudeFt: 4000, HeadingDeg: 184, HeadingTrueDeg: 181, At: at.Add(-2 * time.Minute), Heard: true, ReadBack: true},
		Vectoring: &Vectoring{Runway: "28C", Ident: "I28C", AltitudeFt: 4000, Base: true}}
}

// At a simulated O'Hare SKW5674's clearance was the last of four instructions waiting
// for a busy channel, and was out of date before its turn came. So were 62 of 165. The
// turn onto final goes ahead of the headings and levels waiting there.
func TestATurnOntoFinalGoesAheadOfTheHeadingsWaiting(t *testing.T) {
	at := time.Date(2026, 12, 25, 18, 17, 4, 0, time.UTC)
	cleared, state := skw5674(t, onItsBaseTo28C(at), at)

	require.False(t, cleared.OwedSince.IsZero(), "it stands where it was decided, at the back")
	// The three ahead of it, by how long before it their places in line were taken.
	line := []struct {
		to    string
		since time.Time
	}{
		{"AAL2137", at.Add(-117 * time.Second)}, {"UAL1332", at.Add(-56 * time.Second)}, {"CAO3107", at.Add(-15 * time.Second)},
		{"SKW5674", cleared.OwedSince},
	}
	sort.SliceStable(line, func(i, j int) bool { return line[i].since.Before(line[j].since) })
	assert.Equal(t, "SKW5674", line[0].to)

	assert.Equal(t, at.Add(turnedOnFor), cleared.StaleAt, "it is true no longer than it was")
	assert.Equal(t, at, state.Unheard[0].Since, "its real age is kept")
}

// A clearance put ahead of a heading still in line for the same aircraft would be flown
// first, and the heading after it.
func TestATurnOntoFinalDoesNotOvertakeTheAircraftsOwnInstruction(t *testing.T) {
	at := time.Date(2026, 12, 25, 18, 17, 4, 0, time.UTC)
	for name, outstanding := range map[string]func(*State){
		"a heading not read back":     func(s *State) { s.Assigned.ReadBack = false },
		"an answer not yet heard":     func(s *State) { s.Answered = &radarDecision{ID: "answer", At: at.Add(-time.Minute), Instructs: true} },
		"an instruction not yet said": func(s *State) { s.Unheard = []radarDecision{{ID: "level", At: at.Add(-time.Minute), Instructs: true}} },
	} {
		t.Run(name, func(t *testing.T) {
			state := onItsBaseTo28C(at)
			outstanding(&state)
			cleared, _ := skw5674(t, state, at)
			assert.True(t, cleared.OwedSince.IsZero())
		})
	}
}

// One owed for longer than that keeps the older place.
func TestATurnOntoFinalOwedForLongerKeepsItsPlace(t *testing.T) {
	at := time.Date(2026, 12, 25, 18, 17, 4, 0, time.UTC)
	state := onItsBaseTo28C(at)
	state.OwedSince = at.Add(-3 * time.Minute)
	cleared, _ := skw5674(t, state, at)
	assert.Equal(t, state.OwedSince, cleared.OwedSince)
}
