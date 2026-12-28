package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// near puts another arrival into the picture, with a level Approach gave it.
func (a *flownOn) near(id string, latitude, longitude float64, givenFt int) {
	a.input.World.Tracks = append(a.input.World.Tracks, contract.Track{ID: id, FlightID: id, LatitudeDeg: latitude, LongitudeDeg: longitude,
		AltitudeFtMSL: float64(givenFt), GroundspeedKts: 210, Class: contract.TrackParticipant, Motion: contract.MotionMoving})
	if a.m.levels == nil {
		a.m.levels = recordedLevels{}
	}
	a.m.levels.(recordedLevels)[id] = contract.LevelAssignment{FlightID: id, AltitudeFt: givenFt, Role: contract.RoleApproach}
}

func (a *flownOn) finalTo(t *testing.T, runway string) final {
	t.Helper()
	airport, _, err := a.m.airports.Airport(t.Context(), "KDEN")
	require.NoError(t, err)
	f, drawn := a.m.finalFor(t.Context(), a.input, runway, airport.Approaches(runway)[0])
	require.True(t, drawn)
	return f
}

// SWA2124 was on its base at 11,000 feet and was sent out of it again, with the rest of
// its descent in the same call: 9,000, where UAL1424 was. 11,000 was nobody else's.
func TestAnArrivalSentOutOfItsBaseIsNotBroughtDownToALevelTaken(t *testing.T) {
	given := func(amended vectorsAmended) int {
		a := denverArrival("34L", 39.514219, -104.830105, 11000, 109.2, 250)
		a.told(Assignment{AltitudeFt: 11000, HeadingDeg: 85, HeadingTrueDeg: 93})
		a.state.Vectoring = &Vectoring{Runway: "34L", Ident: "I34L", AltitudeFt: 9000, Visual: true, Base: true}
		a.near("UAL1424", 39.604664, -104.663253, 9000)
		a.near("SKW4782", 39.481484, -104.610144, 10000)
		rec := &recorder{}
		_, said, err := a.m.assignHeading(t.Context(), rec, a.state, a.input, a.finalTo(t, "34L"), 203, amended)
		require.NoError(t, err)
		require.True(t, said)
		for _, happened := range rec.Events {
			if happened.Kind == eventAltitudeIssued {
				issued, err := contract.DecodeEvent[altitudeIssued](contract.RoleApproach, happened)
				require.NoError(t, err)
				return issued.Assignment.AltitudeFt
			}
		}
		return 0
	}
	assert.Equal(t, 11000, given(vectorsAmended{Extended: true}))
	assert.Equal(t, 11000, given(vectorsAmended{Again: true}))
	assert.Equal(t, 10000, given(vectorsAmended{Base: true}), "on a base it comes down")
	assert.Equal(t, 10000, given(vectorsAmended{}), "and with a correction of the base")
}

// UAL1378 was due 9,000 feet, which was free, and was given the 10,200 the ground on the
// way allowed: 800 feet under the level of SKW4741, 9 miles away.
func TestALevelRaisedOverTheGroundIsKeptOffTheOthersToo(t *testing.T) {
	a := denverArrival("26", 39.414883, -105.06788, 13400, 87.5, 352)
	a.near("SKW4741", 39.553722, -105.008699, 11000)
	down := func(groundFt int) int {
		return a.m.separatedDescent(t.Context(), &recorder{}, a.state, a.input, a.finalTo(t, "26"), 60, 9000, groundFt)
	}
	assert.Equal(t, 12200, down(10200))
	assert.Equal(t, 10000, down(10000), "a thousand feet under it")
	assert.Equal(t, 9000, down(0))
}

// UAL1311 was turned toward 26 after the runway changed, and heard neither that turn nor
// the next. Both were taken back, and it was left on its old heading: 108 miles out.
func TestTheFirstVectorsAfterARunwayChangeAreGivenAgain(t *testing.T) {
	for name, order := range map[string][]string{"in turn": {"vector", "turn"}, "the later one first": {"turn", "vector"}} {
		t.Run(name, func(t *testing.T) {
			a := denverArrival("26", 39.290265, -104.438462, 12000, 162.3, 250)
			// Its arrival is taken to be still flown, as UAL1311's was (pastArrival).
			a.m.fixes = nil
			a.told(Assignment{AltitudeFt: 12000, HeadingDeg: 155, HeadingTrueDeg: 162.3})
			a.state.Runway, a.state.FieldRunway = "34L", "34L"
			a.state.Vectoring = &Vectoring{Runway: "34L", Ident: "I34L", AltitudeFt: 9000, Visual: true}
			require.NoError(t, a.state.apply(event(t, eventRunwayChanged, runwayChanged{From: "34L", Runway: "26"})))

			a.decides(t, "vector", 0, Assignment{AltitudeFt: 12000, HeadingDeg: 15, HeadingTrueDeg: 21, Turn: contract.TurnLeft},
				event(t, eventVectorsStarted, vectorsStarted{Vectoring: Vectoring{Runway: "26", Ident: "I26", AltitudeFt: 9000, Visual: true}}))
			a.decides(t, "turn", 92*time.Second, Assignment{AltitudeFt: 12000, LevelKept: true, HeadingDeg: 5, HeadingTrueDeg: 11.5, Turn: contract.TurnLeft},
				event(t, eventVectorsAmended, vectorsAmended{Again: true}))
			a.decides(t, "level", 184*time.Second, Assignment{AltitudeFt: 11000})
			for _, id := range order {
				a.state = dropped(t, a.state, id)
			}
			a.hears(t, "level", 190*time.Second)
			require.Nil(t, a.state.Vectoring)
			a.input.OccurredAt = a.input.OccurredAt.Add(200 * time.Second)
			assert.True(t, a.broughtBackToDenver(t))
		})
	}
}
