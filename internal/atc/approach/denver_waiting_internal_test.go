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
	assert.Equal(t, 12000, down(10200), "the next whole thousand is SKW4741's")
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

// At a simulated Denver (kden/12) the ground kept arrivals from the south at 10,900, and the
// next ones at 11,900 and 12,900, with others at 10,000 and 11,000.
func TestALevelRaisedOverTheGroundIsAWholeThousandWhereOthersWait(t *testing.T) {
	swa668 := func(altitudeFt float64, near ...int) (*flownOn, func(groundFt int) int) {
		a := denver35R(39.310333, -105.042088, altitudeFt, 308, 330)
		a.m.levels = recordedLevels{}
		for i, feet := range near {
			a.near([]string{"SKW4710", "SWA2722"}[i], 39.40, -104.95, feet)
		}
		return a, func(groundFt int) int {
			return a.m.separatedDescent(t.Context(), &recorder{}, a.state, a.input, a.finalTo(t, "35R"), 308, 9000, groundFt)
		}
	}
	_, down := swa668(15859, 10000)
	assert.Equal(t, 11000, down(10900))
	_, down = swa668(15859, 10000, 11000)
	assert.Equal(t, 12000, down(10900), "and in whole thousands from there")
	_, down = swa668(15859)
	assert.Equal(t, 10900, down(10900), "alone it comes down as far as the ground allows")
	a, _ := swa668(15859, 10000)
	a.state.Vectoring = &Vectoring{Runway: "35R", Ident: "I35R", AltitudeFt: 9000, Base: true}
	a.input.World.Ownship.LongitudeDeg = -104.75
	assert.Equal(t, 10900, a.m.overGroundInThousands(t.Context(), a.state, a.input, 10900), "and on its base, near the final")
	low, _ := swa668(10950, 10000)
	assert.Equal(t, 10900, low.m.overGroundInThousands(t.Context(), low.state, low.input, 10900), "nobody is climbed for this")
	assert.Equal(t, 9000, low.m.overGroundInThousands(t.Context(), low.state, low.input, 9000), "where the ground raised nothing")
}
