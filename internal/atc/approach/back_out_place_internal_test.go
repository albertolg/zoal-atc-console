package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// jia5221 is that arrival on its base to 27C, 26 miles out, where it was in the recorded
// flight when it was sent back out. CKK225, joining the final ahead of it, was there too.
func jia5221() *flownOn {
	m := ohareApproach(givenRunway{"jia5221": "27C", "ckk225": "27C"})
	m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KORD", Country: "United States", LatitudeDeg: 41.9786, LongitudeDeg: -87.9048, ElevationFt: 680,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: 3, MagneticVariationKnown: true, Procedures: []contract.Procedure{{
				Kind: contract.ProcedureApproach, Ident: "I27C", Approach: contract.ApproachILS, Runways: []string{"27C"},
				Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
					{Fix: "FAF", Path: "IF", AltitudeFt: 5000, AltitudeRule: "@"},
					{Fix: "RW27C", Path: "CF", CourseDeg: 273, AltitudeFt: 700, AltitudeRule: "@"},
				}}},
			}}}, true, nil
	})
	at := time.Date(2026, 12, 26, 9, 31, 43, 0, time.UTC)
	return &flownOn{m: m,
		state: State{SchemaVersion: stateSchema, Identified: true, Facility: "KORD", Runway: "27C", FieldRunway: "27C", AltimeterGiven: true,
			Vectoring: &Vectoring{Runway: "27C", Ident: "I27C", AltitudeFt: 5000, Base: true},
			Assigned:  &Assignment{ID: "base", AltitudeFt: 5000, HeadingDeg: 5, HeadingTrueDeg: 0, At: at.Add(-46 * time.Second), Heard: true, ReadBack: true}},
		input: contract.Input{EventID: "report", OccurredAt: at,
			Flight:  contract.FlightView{ID: "jia5221", Callsign: "JIA5221", ActiveFrequencyHz: 119000000},
			Station: contract.StationView{ID: "KORD_APP", Facility: "KORD", Role: contract.RoleApproach, FrequencyHz: 119000000},
			World: contract.WorldView{
				Ownship: contract.AircraftState{LatitudeDeg: 41.9366, LongitudeDeg: -87.308674, AltitudeFtMSL: 5000,
					HeadingDeg: 16.4, GroundTrackDeg: 16.4, GroundTrackKnown: true, GroundspeedKts: 210, IndicatedAirspeedKts: 210},
				Tracks: []contract.Track{{ID: "ckk225", FlightID: "ckk225", Callsign: "CKK225", LatitudeDeg: 42.003289, LongitudeDeg: -87.383547,
					AltitudeFtMSL: 5000, GroundTrackDeg: 180.6, GroundspeedKts: 180, Class: contract.TrackParticipant, Motion: contract.MotionMoving}}}}}
}

// report is what one report of an arrival has said to it, and its record after.
func (a *flownOn) report(t *testing.T) (*contract.Transmission, State) {
	t.Helper()
	outcome, err := a.m.observe(t.Context(), a.state, a.input)
	require.NoError(t, err)
	outcome, err = perishable(a.state, a.input, outcome)
	require.NoError(t, err)
	raw, err := a.m.Reduce(encodeState(a.state), outcome.Events)
	require.NoError(t, err)
	state, err := decodeState(raw)
	require.NoError(t, err)
	return outcome.Transmission, state
}

// sentBackOut is the turn that sends it back out.
func (a *flownOn) sentBackOut(t *testing.T) (*contract.Transmission, State) {
	t.Helper()
	said, state := a.report(t)
	require.NotNil(t, said)
	require.Equal(t, uint8(1), state.Vectoring.Extensions, "%s", said.Text)
	return said, state
}

// At a simulated O'Hare JIA5221 and EVA608 were each to be turned back out, and heard
// it 45 and 57 seconds after it was decided, behind the headings and levels of others.
// They were 0.22 miles apart by then. The turn back out has the turn onto final's place.
func TestATurnBackOutGoesAheadOfTheHeadingsWaiting(t *testing.T) {
	a := jia5221()
	said, state := a.sentBackOut(t)
	at := a.input.OccurredAt
	assert.Equal(t, at.Add(-turnOnAhead), said.OwedSince)
	assert.Equal(t, at.Add(vectoredFor), said.StaleAt, "it is true no longer than it was")
	assert.Equal(t, contract.CategoryInstruction, said.Category, "and a safety alert still goes first")
	assert.False(t, said.Separates, "as does an instruction for separation")
	require.Len(t, state.Unheard, 1)
	assert.Equal(t, at, state.Unheard[0].Since, "its real age is kept")
}

// Said before something else the aircraft was told and has not heard, it would be flown
// first and undone by the older one.
func TestATurnBackOutDoesNotOvertakeTheAircraftsOwnInstruction(t *testing.T) {
	for name, outstanding := range map[string]func(*State, time.Time){
		"a heading not read back": func(s *State, _ time.Time) { s.Assigned.ReadBack = false },
		"an answer not yet heard": func(s *State, at time.Time) {
			s.Answered = &radarDecision{ID: "answer", At: at, Since: at, Instructs: true}
		},
		"an instruction not yet said": func(s *State, at time.Time) {
			s.Unheard = []radarDecision{{ID: "level", At: at, Since: at, Instructs: true}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := jia5221()
			outstanding(&a.state, a.input.OccurredAt.Add(-time.Minute))
			said, _ := a.sentBackOut(t)
			assert.True(t, said.OwedSince.IsZero())
		})
	}
}

// Traffic called to it and not yet heard is said first: the clock position is from
// before the turn.
func TestATurnBackOutStaysBehindTrafficTheAircraftWasCalled(t *testing.T) {
	a := jia5221()
	called := a.input.OccurredAt.Add(-20 * time.Second)
	a.state.Unheard = []radarDecision{{ID: "traffic", At: called, Since: called, Calls: true}}
	said, _ := a.sentBackOut(t)
	assert.True(t, said.OwedSince.After(called))
	assert.True(t, said.OwedSince.Before(called.Add(time.Second)))
}

// One owed for longer than that keeps the older place.
func TestATurnBackOutOwedForLongerKeepsItsPlace(t *testing.T) {
	a := jia5221()
	a.state.OwedSince = a.input.OccurredAt.Add(-3 * time.Minute)
	said, _ := a.sentBackOut(t)
	assert.Equal(t, a.state.OwedSince, said.OwedSince)
}

// The base stands where it was decided.
func TestABaseKeepsItsPlaceInLine(t *testing.T) {
	a := ohareArrival(16, 6, 90, 4000)
	a.state.AltimeterGiven = true
	a.told(Assignment{HeadingDeg: 85, HeadingTrueDeg: 90, AltitudeFt: 4000})
	a.state.Assigned.At = a.input.OccurredAt.Add(-3 * time.Minute)
	said, state := a.report(t)
	require.NotNil(t, said)
	require.True(t, state.Vectoring.Base, "%s", said.Text)
	assert.True(t, said.OwedSince.IsZero())
}
