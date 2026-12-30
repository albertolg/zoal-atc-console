package approach

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ual1666 is UAL1666 at Denver at 83.5 minutes of kden/4: held at 11,000 feet over
// SKW4741 at 9,000 and VOI760 at 10,000, and cleared to "maintain niner thousand until
// established".
func ual1666() *flownOn {
	a := denverArrival("26", 39.914903, -104.016507, 11000, 266.9, 210)
	a.told(Assignment{AltitudeFt: 11000, HeadingDeg: 260, HeadingTrueDeg: 266.9})
	a.state.Vectoring = &Vectoring{Runway: "26", Ident: "I26", AltitudeFt: 9000, Base: true, Extensions: 2}
	return a
}

func (a *flownOn) turnedOn(t *testing.T) (string, contract.Outcome) {
	t.Helper()
	f := a.finalTo(t, "26")
	rec := &recorder{}
	outcome, err := a.m.turnOn(t.Context(), rec, a.state, a.input, f, f.procedure, "26", nil)
	require.NoError(t, err)
	return outcome.Transmission.Text, outcome
}

func TestTheLevelUntilEstablishedIsNotThroughSomebody(t *testing.T) {
	a := ual1666()
	text, _ := a.turnedOn(t)
	assert.Contains(t, text, "maintain niner thousand until established", "nobody there")

	a.flying("SKW4741", 39.879036, -103.992456, 9000, 210, 101.3, 9000)
	a.flying("VOI760", 39.886353, -104.084599, 10000, 210, 67.2, 10000)
	text, outcome := a.turnedOn(t)
	assert.Contains(t, text, "maintain one one thousand until established", "the level it has")
	assert.Equal(t, []int{11000}, levelsIssued(outcome), "and that is what the others keep off")
}

func TestTheLevelUntilEstablishedIsTheLowestThatIsFree(t *testing.T) {
	a := ual1666()
	a.flying("SKW4741", 39.90, -104.05, 9000, 210, 267, 9000)
	text, _ := a.turnedOn(t)
	assert.Contains(t, text, "maintain one zero thousand until established")
}

// Going down through the level of one that has been given another and not left it is
// going down through somebody too.
func TestTheLevelUntilEstablishedIsNotThroughOneStillToLeave(t *testing.T) {
	a := ual1666()
	a.flying("SKW4741", 39.90, -104.05, 9000, 210, 267, 13000)
	text, _ := a.turnedOn(t)
	assert.NotContains(t, text, "maintain niner thousand until established")
}

// Once it is on its own final, an arrival on the parallel's is lawfully beside it.
func TestOneOnTheParallelFinalIsNotInTheWayOnceEstablished(t *testing.T) {
	a := ohareArrival(16, 0, 270, 10000)
	field, issue := a.m.field(t.Context(), a.input)
	require.Empty(t, issue)
	f, drawn := a.m.finalFor(t.Context(), a.input, "28C", field.Approaches("28C")[0])
	require.True(t, drawn)
	beside := 0.0
	for _, left := range a.m.finalsBeside(t.Context(), a.input, f) {
		if math.Abs(left) > 0.3 && math.Abs(left) < 2.5 {
			beside = left
		}
	}
	require.NotZero(t, beside, "a parallel inside three miles")
	here := a.input.World.Ownship.Position()
	parallel := here.Destination(f.trueCourse-90, beside)
	a.flying("N1", parallel.LatitudeDeg, parallel.LongitudeDeg, 9000, 170, f.trueCourse, 9000)
	assert.False(t, a.m.meetsBeforeJoining(t.Context(), a.input, f, 9000))

	across := here.Destination(f.trueCourse-90, 2*beside)
	own := &a.input.World.Ownship
	own.LatitudeDeg, own.LongitudeDeg = across.LatitudeDeg, across.LongitudeDeg
	own.HeadingDeg = f.trueCourse + math.Copysign(30, beside)
	own.GroundTrackDeg = own.HeadingDeg
	assert.True(t, a.m.meetsBeforeJoining(t.Context(), a.input, f, 9000), "crossing the parallel's to its own")
}

func TestTheLevelUntilTheFixIsNotThroughSomebody(t *testing.T) {
	given := func(heldFt int, traffic ...int) string {
		a := denver35R(39.4514, -104.6135, float64(heldFt), 312.7, 250)
		a.told(Assignment{AltitudeFt: heldFt})
		for i, feet := range traffic {
			a.flying(string(rune('A'+i)), 39.462, -104.629, float64(feet), 250, 312.7, feet)
		}
		field, _ := a.m.field(t.Context(), a.input)
		procedure := field.Approaches("35R")[0]
		f, drawn := a.m.finalFor(t.Context(), a.input, "35R", procedure)
		require.True(t, drawn)
		outcome, _, err := a.m.vectorToFinal(t.Context(), &recorder{}, a.state, a.input, f, procedure, "35R", nil, false)
		require.NoError(t, err)
		return outcome.Transmission.Text
	}
	assert.Contains(t, given(11000), "maintain niner thousand until PURRL, cleared ILS")
	assert.NotContains(t, given(11000, 9000), "cleared ILS", "from 10,000 at the fix it could not come down in time, and it is vectored")
}

func TestTheLevelUntilTheFixIsTheLowestThatIsFree(t *testing.T) {
	a := denver35R(39.4514, -104.6135, 12000, 312.7, 250)
	a.told(Assignment{AltitudeFt: 12000})
	a.flying("N1", 39.462, -104.629, 9000, 250, 312.7, 9000)
	assert.Equal(t, 10000, a.m.levelUntilFix(t.Context(), a.state, a.input, 9000))
	a.flying("N2", 39.462, -104.629, 10600, 250, 312.7, 10600)
	assert.Equal(t, 12000, a.m.levelUntilFix(t.Context(), a.state, a.input, 9000), "none is free")
}

// A pilot cleared for the approach and asking for lower is told a level to hold until
// established as well.
func TestALowerLevelAskedForAfterTheClearanceIsNotThroughSomebody(t *testing.T) {
	a := ual1666()
	a.cleared()
	asked := func() string {
		outcome, err := a.m.descent(t.Context(), &recorder{}, a.state, a.input, judgement{Slots: map[string]string{"altitude_ft": "9000"}})
		require.NoError(t, err)
		return outcome.Transmission.Text
	}
	assert.Contains(t, asked(), "descend and maintain niner thousand until established")
	a.flying("SKW4741", 39.914, -104.05, 9000, 210, 267, 9000)
	assert.NotContains(t, asked(), "niner thousand until established")
}

// aal1414 is AAL1414 at Denver at 150 minutes of kden/8: level at 9,800 feet, with no level
// given here and its cruise still on the shared board. It was told "maintain flight level
// two niner zero until established, cleared ILS runway three five left", and climbed.
func aal1414(boardFt int) *flownOn {
	a := denverArrival("26", 39.914903, -104.016507, 9800, 266.9, 210)
	a.state.Vectoring = &Vectoring{Runway: "26", Ident: "I26", AltitudeFt: 9000, Base: true, Extensions: 2}
	a.onTheBoard(boardFt)
	return a
}

// onTheBoard is a level somebody else gave it, on the shared board; zero for none.
func (a *flownOn) onTheBoard(feet int) {
	board := recordedLevels{}
	if feet > 0 {
		board["own"] = contract.LevelAssignment{FlightID: "own", AltitudeFt: feet, Role: contract.RoleCenter, Station: "KZDV_CTR"}
	}
	a.m.levels = board
}

func TestTheLevelUntilEstablishedIsNeverAClimbToTheCruise(t *testing.T) {
	for name, boardFt := range map[string]int{"its cruise on the board": 29000, "nothing on the board": 0} {
		t.Run(name, func(t *testing.T) {
			a := aal1414(boardFt)
			assert.Equal(t, 9000, a.m.levelUntilJoined(t.Context(), a.state, a.input, a.finalTo(t, "26"), 9000), "nobody there")
			a.flying("N1", 39.90, -104.05, 9000, 210, 267, 9000)
			text, _ := a.turnedOn(t)
			assert.Contains(t, text, "maintain niner thousand eight hundred until established", "the altitude it flies")
			assert.Equal(t, 9800, a.m.levelUntilFix(t.Context(), a.state, a.input, 9000))
		})
	}
	a := aal1414(9300)
	a.flying("N1", 39.90, -104.05, 9000, 210, 267, 9000)
	text, _ := a.turnedOn(t)
	assert.Contains(t, text, "maintain niner thousand three hundred until established", "still going down to a level")

	a = aal1414(0)
	a.input.World.Ownship.AltitudeFtMSL = 8000
	a.told(Assignment{AltitudeFt: 11000})
	assert.Equal(t, 9000, a.m.levelUntilJoined(t.Context(), a.state, a.input, a.finalTo(t, "26"), 9000), "up to where the final is joined, and no higher")
}

// A vector off an arrival says the level again. One below the altitude its final is joined
// at, with traffic in the way up, was told the level on the board.
func TestAVectorDoesNotSayTheCruiseOnTheBoard(t *testing.T) {
	a := denver35R(39.4514, -104.6135, 7000, 312.7, 250)
	a.onTheBoard(29000)
	for i, feet := range []int{7600, 8000, 9000, 10000} {
		a.flying(string(rune('A'+i)), 39.44, -104.60, float64(feet), 250, 312.7, feet)
	}
	a.flying("ahead", 39.52, -104.665, 7000, 170, 353, 7000)
	field, issue := a.m.field(t.Context(), a.input)
	require.Empty(t, issue)
	procedure := field.Approaches("35R")[0]
	f, drawn := a.m.finalFor(t.Context(), a.input, "35R", procedure)
	require.True(t, drawn)
	outcome, _, err := a.m.vectorToFinal(t.Context(), &recorder{}, a.state, a.input, f, procedure, "35R", nil, false)
	require.NoError(t, err)
	assert.Contains(t, outcome.Transmission.Text, "maintain seven thousand", "the altitude it flies")
}

// The level traffic had kept an aircraft from was given after its clearance to a lower
// one: cleared to maintain 9,000, and then "climb and maintain one zero thousand".
func TestALevelOwedIsNotGivenAgainstTheClearance(t *testing.T) {
	for name, c := range map[string]struct {
		owedFt int
		said   bool
	}{"higher than the clearance's": {10000, false}, "the clearance's own": {9000, false}, "lower": {8000, true}} {
		t.Run(name, func(t *testing.T) {
			a := ual1666()
			a.input.World.Ownship.AltitudeFtMSL = 9500
			a.reduce(t, event(t, eventLevelOwed, levelOwed{AltitudeFt: c.owedFt}))
			until := contract.FeetOf(9000)
			a.reduce(t, event(t, eventApproachCleared, approachCleared{Clearance: Clearance{ID: "cleared", Kind: "ils", Runway: "26",
				Until: &until, At: a.input.OccurredAt, Heard: true, ReadBack: true}}))
			assert.Equal(t, 9000, a.m.goingTo(t.Context(), a.state, a.input), "it goes down to the clearance's")
			_, said, err := a.m.owedLevel(t.Context(), &recorder{}, a.state, a.input)
			require.NoError(t, err)
			assert.Equal(t, c.said, said)
		})
	}
}
