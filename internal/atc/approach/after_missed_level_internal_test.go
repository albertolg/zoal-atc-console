package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// sentRound is an arrival cleared for the ILS to 28C at O'Hare, whose missed approach
// climbs to 4,000 feet, sent round by Tower and climbing through 1,900. The level it had
// here before its approach was 5,000.
func sentRound(t *testing.T) *flownOn {
	t.Helper()
	a := ohareArrival(-1, 0.5, 5, 1900)
	missed := ils28C
	missed.Segments = []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: append(append([]contract.ProcedureLeg{}, ils28C.Segments[0].Legs...),
		contract.ProcedureLeg{Path: "CA", CourseDeg: 273, AltitudeFt: 1500, AltitudeRule: "+", Missed: true},
		contract.ProcedureLeg{Fix: "KEEGN", Path: "DF", AltitudeFt: 4000, AltitudeRule: "@", Missed: true})}}
	a.m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KORD", Country: "United States", LatitudeDeg: 41.9786, LongitudeDeg: -87.9048, ElevationFt: 680,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: 3, MagneticVariationKnown: true, Procedures: []contract.Procedure{missed}}, true, nil
	})
	a.m.covering = contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
		return []contract.StationView{a.input.Station}, nil
	})
	a.m.levels = recordedLevels{"own": {FlightID: "own", AltitudeFt: 5000, Role: contract.RoleApproach, Station: "KORD_APP"}}
	a.state.Vectoring = nil
	a.state.Approach = &Clearance{ID: "cleared", Kind: "ils", Ident: "I28C", Runway: "28C", At: a.input.OccurredAt.Add(-5 * time.Minute), Heard: true, ReadBack: true}
	a.state.HandedTo = "tower"

	handed := a.input
	handed.Kind = contract.InputCoordination
	handed.Coordination = &contract.CoordinationEvent{Kind: towerHandoff, From: contract.RoleTower, To: contract.RoleApproach}
	a.dispatchedAndRecorded(t, handed)
	require.True(t, a.state.MissedPending)
	return a
}

// dispatchedAndRecorded is dispatched, with the levels written down as Handle does.
func (a *flownOn) dispatchedAndRecorded(t *testing.T, input contract.Input) *contract.Transmission {
	t.Helper()
	outcome, err := a.m.dispatch(t.Context(), a.state, contract.Turn{Input: input, State: encodeState(a.state)})
	require.NoError(t, err)
	a.m.recordLevels(t.Context(), input, outcome)
	a.reduce(t, outcome.Events...)
	return outcome.Transmission
}

func (a *flownOn) reported(t *testing.T) *contract.Transmission {
	t.Helper()
	report := a.input
	report.Kind = contract.InputWorldChanged
	return a.dispatchedAndRecorded(t, report)
}

func (a *flownOn) onRecord() int { return a.m.levels.(recordedLevels)["own"].AltitudeFt }

// beside is traffic five miles north of it, flying the way it is about to at a level.
func (a *flownOn) beside(id string, feet int) {
	at := a.input.World.Ownship.Position()
	at = at.Destination(0, 5)
	a.flying(id, at.LatitudeDeg, at.LongitudeDeg, float64(feet), 210, 90, feet)
}

// GJS4528 went around at a simulated O'Hare and was given a heading with no level, because
// somebody was at 4,000 feet. It climbed to 4,000 as its missed approach publishes, and
// flew there for 26 minutes with the 5,000 of before its approach on record: nobody
// climbed it for traffic, and the others took it to be leaving 4,000.
func TestTheFirstVectorAfterAGoAroundSaysTheLevelToKeep(t *testing.T) {
	for name, c := range map[string]struct {
		traffic []int
		level   int
		words   string
	}{
		"nobody near":                 {nil, 4000, "climb and maintain four thousand"},
		"somebody at 4,000":           {[]int{4000}, 5000, "climb and maintain five thousand"},
		"every level near it is used": {[]int{4000, 5000, 6000, 7000}, 4000, "climb and maintain four thousand"},
	} {
		t.Run(name, func(t *testing.T) {
			a := sentRound(t)
			for i, feet := range c.traffic {
				a.beside([]string{"a", "b", "c", "d"}[i], feet)
			}
			said := a.reported(t)
			require.NotNil(t, said)
			assert.Contains(t, said.Text, "heading")
			assert.Contains(t, said.Text, c.words)
			require.NotNil(t, a.state.Assigned)
			assert.Equal(t, c.level, a.state.Assigned.AltitudeFt)
			assert.Equal(t, c.level, a.onRecord())
		})
	}
}

// Until then the record has the level it was told by Tower, and has it again where the
// vector was never heard.
func TestAnAircraftSentRoundIsOnRecordAtTheLevelItWasTold(t *testing.T) {
	a := sentRound(t)
	assert.Equal(t, 4000, a.onRecord(), "no longer the 5,000 of before its approach")

	a.beside("a", 4000)
	said := a.reported(t)
	require.Equal(t, 5000, a.onRecord())
	a.droppedFromTheLine(t, said)
	require.True(t, a.state.MissedPending)
	require.Nil(t, a.state.Assigned)
	a.m.recordMissedLevel(t.Context(), a.state, a.input)
	assert.Equal(t, 4000, a.onRecord())
}

// Where no level is separated it was given the heading alone, and climbed to 4,000 all the
// same. It is told that level.
func TestAnAircraftSentRoundIsToldWhereItIsGoingAnyway(t *testing.T) {
	a := sentRound(t)
	for i, feet := range []int{3000, 4000, 5000, 6000, 7000} {
		at := a.input.World.Ownship.Position()
		at = at.Destination(90, 6)
		a.flying(string(rune('a'+i)), at.LatitudeDeg, at.LongitudeDeg, float64(feet), 210, 270, feet)
	}
	said := a.reported(t)
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "climb and maintain four thousand")
	assert.Equal(t, 4000, a.onRecord())
}
