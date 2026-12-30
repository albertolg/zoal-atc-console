package motion

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// miami is KMIA's runway 09 as ABX583 flew its final on 27 December.
type miami struct{ field }

var runway09 = Runway{Ident: "09", Threshold: Destination(At(25.775851, -80.557562), 87.3, 13), CourseDeg: 87.3, ElevationFt: 8}

func (*miami) Runway(_, ident string) (Runway, bool) { return runway09, ident == "09" }
func (*miami) Variation(Point) float64               { return -7 }

// clearedOn is a turn and the approach clearance in one transmission, as Approach says it.
func clearedOn(f *Flight, heading int, way contract.TurnDirection) {
	f.Obey([]contract.Element{contract.FlyHeading(heading, way),
		{Kind: contract.ElementClearedApproach, Procedure: "I09", Runway: "09"}}, "KMIA", &miami{})
}

// abx583 is where ABX583 was at 146.10 minutes, when it was cleared.
func abx583() *Flight {
	return Airborne(State{Position: At(25.730112, -80.83686), HeadingDeg: 240.5, GroundspeedKts: 210, AltitudeFt: 4000}, a320)
}

// offFinal is how far right of the final f is.
func offFinal(f *Flight) float64 {
	return CrossTrackNM(Destination(runway09.Threshold, runway09.CourseDeg+180, 30), runway09.Threshold, f.State.Position)
}

// ABX583 was told "turn right heading 065 ... cleared ILS runway 09", dropped the
// heading, and turned left through south to join, toward AAL2955.
func TestTheHeadingInAnApproachClearanceIsFlown(t *testing.T) {
	f := abx583()
	clearedOn(f, 65, contract.TurnRight)
	south, joined := 0.0, -1
	for s := range 600 {
		before := f.State.HeadingDeg
		f.Advance(1)
		south = max(south, offFinal(f))
		if s < 60 {
			assert.GreaterOrEqual(t, AngleDiff(before, f.State.HeadingDeg), -0.1, "never left of its turn, at %d s", s)
		}
		if joined < 0 && math.Abs(offFinal(f)) < onFinalNM && math.Abs(AngleDiff(f.State.HeadingDeg, 87.3)) < 5 {
			joined = s
		}
	}
	assert.Less(t, south, 2.8, "it never goes further south")
	require.Positive(t, joined)
	assert.Less(t, joined, 240)
	assert.InDelta(t, 0, offFinal(f), 0.05, "and stays on it")
}

// On its heading it keeps it, at its level, until the final is met.
func TestAHeadingToFinalIsHeldUntilItIsMet(t *testing.T) {
	for name, c := range map[string]struct {
		off     float64 // NM right of the final
		from    float64
		heading int
	}{
		"from the south, thirty degrees": {3, 57, 64},
		"from the north, thirty degrees": {-3, 117, 124},
		"from a base leg":                {4, 357, 4},
		"past square to it":              {4, 340, 347},
	} {
		t.Run(name, func(t *testing.T) {
			f := abx583()
			abeam := Destination(runway09.Threshold, runway09.CourseDeg+180, 20)
			f.State.Position, f.State.HeadingDeg = Destination(abeam, runway09.CourseDeg+90, c.off), c.from
			clearedOn(f, c.heading, contract.TurnEither)
			most := 0.0
			for f.final.now.OnHeading {
				require.InDelta(t, 0, AngleDiff(float64(c.heading-7), f.State.HeadingDeg), 1)
				require.InDelta(t, 4000, f.State.AltitudeFt, 1)
				f.Advance(1)
			}
			assert.Less(t, math.Abs(offFinal(f)), 2.0)
			for range 90 {
				f.Advance(1)
				most = max(most, -offFinal(f)*math.Copysign(1, c.off))
			}
			assert.Less(t, most, 0.2, "through the final")
			assert.InDelta(t, 0, offFinal(f), 0.05)
		})
	}
}

// A heading that will not meet the final changes nothing: the aircraft joins as
// it would have with none.
func TestAHeadingThatMissesTheFinalStillLands(t *testing.T) {
	for name, c := range map[string]struct {
		out, off float64
		heading  int
		way      contract.TurnDirection
	}{
		"beside it":                {20, 3, 94, contract.TurnEither},
		"away from it":             {20, 3, 130, contract.TurnEither},
		"back the way it came":     {20, 3, 274, contract.TurnLeft},
		"met inside five miles":    {9, 4, 64, contract.TurnEither},
		"met behind the threshold": {3, 3, 64, contract.TurnRight},
		"met beyond forty miles":   {37, 4, 294, contract.TurnEither},
		"past the field":           {-6, 2, 64, contract.TurnEither},
	} {
		t.Run(name, func(t *testing.T) {
			f := abx583()
			abeam := Destination(runway09.Threshold, runway09.CourseDeg+180, c.out)
			f.State.Position = Destination(abeam, runway09.CourseDeg+90, c.off)
			f.State.HeadingDeg = Wrap360(float64(c.heading - 7))
			clearedOn(f, c.heading, c.way)
			f.Advance(1)
			assert.False(t, f.final.now.OnHeading, "seen at once")
			f.now.LandingCleared = true
			advance(f, 3600, func(f *Flight) bool { return f.State.OnGround })
			assert.True(t, f.State.OnGround)
			assert.InDelta(t, 0, offFinal(f), 0.02)
		})
	}
}

// Wherever it is cleared from and whatever the heading, it lands.
func TestAnApproachOnAnyHeadingLands(t *testing.T) {
	for _, way := range []contract.TurnDirection{contract.TurnLeft, contract.TurnRight} {
		for heading := 30; heading <= 360; heading += 30 {
			for from := 0.0; from < 360; from += 60 {
				for _, off := range []float64{-6, -1.5, 1.5, 6} {
					f := abx583()
					f.State.Position = Destination(Destination(runway09.Threshold, runway09.CourseDeg+180, 15), runway09.CourseDeg+90, off)
					f.State.HeadingDeg = from
					clearedOn(f, heading, way)
					f.now.LandingCleared = true
					advance(f, 3600, func(f *Flight) bool { return f.State.OnGround || f.Phase != PhaseFinal })
					if !f.State.OnGround || math.Abs(offFinal(f)) > 0.02 {
						t.Errorf("heading %d %s from %.0f, %.1f NM off: ends %s, %.2f NM off", heading, way, from, off, f.Phase, offFinal(f))
					}
				}
			}
		}
	}
}

// The clearance said again to an aircraft on the final does not take it off it.
func TestAClearanceSaidAgainOnTheFinalKeepsIt(t *testing.T) {
	f := abx583()
	clearedOn(f, 65, contract.TurnRight)
	advance(f, 300, nil)
	require.False(t, f.final.now.OnHeading)
	clearedOn(f, 65, contract.TurnRight)
	for range 60 {
		f.Advance(1)
		require.InDelta(t, 0, offFinal(f), 0.05)
	}
}

// Another console flies the rest of the turn as this one would have.
func TestAHeadingToFinalSurvivesAHandover(t *testing.T) {
	f := abx583()
	clearedOn(f, 65, contract.TurnRight)
	advance(f, 20, nil)
	data, err := json.Marshal(f.Snapshot())
	require.NoError(t, err)
	var kept Snapshot
	require.NoError(t, json.Unmarshal(data, &kept))
	g, err := Restore(kept, &miami{})
	require.NoError(t, err)
	for range 300 {
		f.Advance(1)
		g.Advance(1)
	}
	assert.Equal(t, f.State, g.State)
}

// Breaking the approach off or going around ends what is left of the turn.
func TestABrokenOffApproachEndsItsTurn(t *testing.T) {
	for name, end := range map[string]func(*Flight){"broken off": (*Flight).BreakOff, "around": (*Flight).GoAround} {
		t.Run(name, func(t *testing.T) {
			f := abx583()
			clearedOn(f, 65, contract.TurnRight)
			advance(f, 10, nil)
			require.NotZero(t, f.now.CircleDeg)
			end(f)
			assert.Zero(t, f.now.CircleDeg)
		})
	}
}

// UAL2853 at Denver was at 11,000 feet when it was turned onto the final and told to
// maintain 10,000 until established. It joined at 11,000 and stayed there, below the
// path, though it had been told to descend as well.
func TestTheLevelInAnApproachClearanceIsFlown(t *testing.T) {
	five, four := contract.FeetOf(5000), contract.FeetOf(4000)
	approach := contract.Element{Kind: contract.ElementClearedApproach, Procedure: "I09", Runway: "09"}
	held := approach
	held.Altitude = &four
	on := func() *Flight {
		at := Destination(runway09.Threshold, runway09.CourseDeg+180, 22)
		return Airborne(State{Position: at, HeadingDeg: runway09.CourseDeg, GroundspeedKts: 210, AltitudeFt: 5000}, a320)
	}
	tests := map[string]struct {
		said [][]contract.Element
	}{
		"with the turn onto final":          {said: [][]contract.Element{{contract.FlyHeading(94, contract.TurnEither), held}}},
		"with no turn":                      {said: [][]contract.Element{{held}}},
		"told to descend on the localizer":  {said: [][]contract.Element{{approach}, {contract.Descend(four)}}},
		"cleared before it was down there":  {said: [][]contract.Element{{contract.Descend(four)}, {approach}}},
		"the later level is the one it has": {said: [][]contract.Element{{contract.Descend(five)}, {held}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := on()
			for _, elements := range tt.said {
				f.Obey(elements, "KMIA", &miami{})
			}
			f.Advance(90)
			assert.InDelta(t, 4000, f.State.AltitudeFt, 1, "down at the level it was told")
			f.Obey([]contract.Element{contract.OnRunway(contract.ElementClearedLand, "09")}, "KMIA", &miami{})
			for range 900 {
				f.Advance(1)
				if f.State.OnGround {
					break
				}
				path := f.final.PathAltitudeFt(f.State.Position)
				assert.LessOrEqual(t, f.State.AltitudeFt, max(4000, path+100))
				assert.GreaterOrEqual(t, f.State.AltitudeFt, min(4000, path-150)-1, "it stays there until the path comes down to it")
			}
			assert.True(t, f.State.OnGround, "and follows the path to the runway")
		})
	}
}

func TestADescentOnThePathDoesNotTakeItBelowThePath(t *testing.T) {
	at := Destination(runway09.Threshold, runway09.CourseDeg+180, 12)
	f := Airborne(State{Position: at, HeadingDeg: runway09.CourseDeg, GroundspeedKts: 180, AltitudeFt: 3900}, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementClearedApproach, Procedure: "I09", Runway: "09"}}, "KMIA", &miami{})
	f.Obey([]contract.Element{contract.Descend(contract.FeetOf(2000))}, "KMIA", &miami{})
	for range 60 {
		f.Advance(1)
		assert.InDelta(t, f.final.PathAltitudeFt(f.State.Position), f.State.AltitudeFt, 100)
	}
}
