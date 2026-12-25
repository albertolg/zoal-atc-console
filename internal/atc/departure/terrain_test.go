package departure_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// hills is a terrain source made of one rule: the minimum at a point.
type hills struct {
	at    func(geo.Point) int
	basis contract.TerrainBasis
	err   error
	asked []contract.TerrainQuery
}

func (h *hills) Minimum(_ context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	h.asked = append(h.asked, query)
	highest := contract.TerrainMinimum{Basis: h.basis}
	for _, point := range query.Path {
		if feet := h.at(point); feet > highest.AltitudeFt {
			highest.AltitudeFt, highest.At = feet, point
		}
	}
	return highest, h.err
}

func (h *hills) Ground(context.Context, []geo.Point) (float64, bool, error) {
	return 0, false, nil
}

func level(feet int) *hills {
	return &hills{basis: contract.TerrainMesh, at: func(geo.Point) int { return feet }}
}

// ridge is low ground with a higher minimum everywhere west of a longitude.
func ridge(westOf float64, feet int) *hills {
	return &hills{basis: contract.TerrainMesh, at: func(p geo.Point) int {
		if p.LongitudeDeg < westOf {
			return feet
		}
		return 1500
	}}
}

// The field is at 75.669 west, and the aircraft leaves it to the northeast. A
// vector to TUKIR, southwest of the field, turns it back over westOfField about
// two minutes later.
const westOfField = -75.68

// The route and the levels of the vector-SID departure these tests fly.
func filedOverTheRidge(altitudeFt, cruiseFt int) *posted {
	board := cleared("4776", altitudeFt)
	board.strip.CruiseAltitudeFt = cruiseFt
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	return board
}

func checkInTurn() judgementStub {
	return judgementStub{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}}
}

// over is a departure on that SID checking in, with this ground around it.
func over(t *testing.T, ground contract.Terrain, board contract.Strips, world contract.WorldView,
	next ...judgementStub) (*scenario.Harness, string) {
	t.Helper()
	return overWith(t, departure.Dependencies{Strips: board, Terrain: ground}, world, next...)
}

// overWith is the same with the other ports a test needs.
func overWith(t *testing.T, deps departure.Dependencies, world contract.WorldView, next ...judgementStub) (*scenario.Harness, string) {
	t.Helper()
	deps.Model = &speaking{turns: append([]judgementStub{checkInTurn()}, next...)}
	deps.Airports, deps.Airspace = vectorSID(), terminal()
	if deps.Fixes == nil {
		deps.Fixes = fixes()
	}
	h := working(t, deps)
	h.World(world)
	result, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

func report(t *testing.T, h *scenario.Harness, world contract.WorldView) string {
	t.Helper()
	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission == nil {
		return ""
	}
	return result.Transmission.Text
}

func says(t *testing.T, h *scenario.Harness, words string) string {
	t.Helper()
	result, err := h.Pilot(context.Background(), words)
	require.NoError(t, err)
	if result.Transmission == nil {
		return ""
	}
	return result.Transmission.Text
}

const (
	climbAndVector = "TEST123, radar contact, four miles northeast of Ottawa, " +
		"climb and maintain five thousand, fly heading two four zero, vectors to TUKIR."
	climbAlone = "TEST123, radar contact, four miles northeast of Ottawa, climb and maintain five thousand."
)

// The turn a vector SID owes goes back over a ridge the aircraft will not be
// above. It keeps its climb and its procedure, nothing is said about the turn,
// and the turn is given once the aircraft is high enough (FAA JO 7110.65 5-6-3).
func TestAVectorIntoRisingGroundWaitsUntilTheAircraftIsAboveIt(t *testing.T) {
	h, said := over(t, ridge(westOfField, 4900), filedOverTheRidge(5000, 0), out(4, 45, 2500),
		judgementStub{Intent: "readback", Confidence: 0.95})
	assert.Equal(t, climbAlone, said)
	state := departureState(t, h)
	assert.Nil(t, state.Vector)
	assert.True(t, state.VectorHeld)

	assert.Empty(t, says(t, h, "climb and maintain five thousand, test one two three"))
	assert.Empty(t, report(t, h, out(6, 45, 2600)), "still too low, and nothing is said about it")

	assert.Contains(t, report(t, h, out(6, 45, 4950)), "fly heading two four")
	state = departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Equal(t, "TUKIR", state.Vector.Toward)
	assert.False(t, state.VectorHeld)
	assert.Empty(t, report(t, h, out(6, 45, 4950)), "given once")
}

// The same turn over ground the climb clears is given at once, though the
// aircraft is under that ground's minimum when it is told.
func TestAVectorTheClimbClearsIsGivenAtOnce(t *testing.T) {
	_, said := over(t, ridge(westOfField, 3000), filedOverTheRidge(5000, 0), out(4, 45, 2500))
	assert.Equal(t, climbAndVector, said)
}

// A heading that levels off under the ground ahead is given with the level that
// clears it, where the flight is going that high.
func TestALevelOffUnderRisingGroundIsGivenAHigherLevel(t *testing.T) {
	h, said := over(t, ridge(westOfField, 5800), filedOverTheRidge(5000, 33000), out(6, 45, 4500))
	assert.Contains(t, said, "climb and maintain six thousand, fly heading two four")
	assert.Equal(t, 6000, departureState(t, h).Climb.AltitudeFt)
}

// And not at all where this position has no such level to give.
func TestALevelOffUnderRisingGroundWithNoHigherLevelIsNoVector(t *testing.T) {
	t.Run("the flight goes no higher", func(t *testing.T) {
		h, said := over(t, ridge(westOfField, 5800), filedOverTheRidge(5000, 0), out(6, 45, 4500))
		assert.Contains(t, said, "climb and maintain five thousand.")
		assert.NotContains(t, said, "heading")
		assert.Nil(t, departureState(t, h).Vector)
	})
	t.Run("traffic has the level", func(t *testing.T) {
		asked := func(levels contract.Levels) string {
			world := ahead(out(6, 45, 4500), "above", 1, 6500)
			world.Tracks[0].GroundTrackDeg = 226
			if levels == nil {
				world.Tracks = nil
			}
			h, said := overWith(t, departure.Dependencies{Strips: filedOverTheRidge(5000, 7000), Levels: levels,
				Terrain: ridge(westOfField, 5800)}, world, judgementStub{Intent: "vector_request", Confidence: 0.95})
			if levels == nil {
				return said
			}
			assert.Contains(t, said, "climb and maintain five thousand.", "the level it can have is still given")
			return says(t, h, "request vectors on course")
		}
		assert.Contains(t, asked(nil), "climb and maintain six thousand, fly heading")
		assert.Equal(t, "TEST123, unable due terrain.", asked(bookWith("above", 6500)))
	})
}

// A pilot who asks for the turn is told why not, in the language they hear.
func TestARequestedTurnIntoRisingGroundIsUnableWithTheReason(t *testing.T) {
	h, _ := over(t, ridge(westOfField, 4900), filedOverTheRidge(5000, 0), out(4, 45, 2500),
		judgementStub{Intent: "vector_request", Confidence: 0.95})
	assert.Equal(t, "TEST123, unable due terrain.", says(t, h, "request vectors on course"))
	assert.Nil(t, departureState(t, h).Vector)
}

// A pilot who takes their own navigation is not turned later.
func TestAHeldVectorEndsWithOwnNavigation(t *testing.T) {
	h, _ := over(t, ridge(westOfField, 4900), filedOverTheRidge(5000, 0), out(4, 45, 2500),
		judgementStub{Intent: "readback", Confidence: 0.95}, judgementStub{Intent: "resume_own_navigation", Confidence: 0.95})
	says(t, h, "climb and maintain five thousand, test one two three")
	says(t, h, "own navigation")
	assert.False(t, departureState(t, h).VectorHeld)
	assert.Empty(t, report(t, h, out(6, 45, 4950)))
}

// The heading kept back is not one the aircraft was assigned, and the answer to
// "what is my heading" does not give it away.
func TestAHeadingKeptBackIsNotAnsweredEither(t *testing.T) {
	h, _ := over(t, ridge(westOfField, 4900), filedOverTheRidge(5000, 0), out(4, 45, 2500))
	require.True(t, departureState(t, h).VectorHeld)
	assert.NotContains(t, strings.Join(h.Questions(context.Background()), " "), "heading")
}

// Unknown ground and an error both leave every decision unchanged.
func TestGroundNobodyKnowsChangesNothing(t *testing.T) {
	unknown, failing := ridge(westOfField, 4900), ridge(westOfField, 4900)
	unknown.basis = contract.TerrainUnknown
	failing.err = errors.New("no tile")
	for name, ground := range map[string]contract.Terrain{"unknown": unknown, "failing": failing, "none": nil} {
		t.Run(name, func(t *testing.T) {
			_, said := over(t, ground, filedOverTheRidge(5000, 0), out(4, 45, 2500))
			assert.Equal(t, climbAndVector, said)
		})
	}
}

// onTheWayToTUKIR is a departure whose vector has been read back, with this
// ground around it, about to be sent direct.
func onTheWayToTUKIR(t *testing.T, ground contract.Terrain, cruiseFt int, next ...judgementStub) *scenario.Harness {
	t.Helper()
	h, said := over(t, ground, filedOverTheRidge(5000, cruiseFt), out(2, 45, 1500),
		append([]judgementStub{{Intent: "readback", Confidence: 0.95}}, next...)...)
	require.Contains(t, said, "vectors to TUKIR")
	says(t, h, "climb and maintain five thousand, heading two four zero, test one two three")
	require.True(t, departureState(t, h).Vector.ReadBack)
	return h
}

// west of which the ground on the way to TUKIR rises, well past the vector.
const shortOfTUKIR = -76.0

// A direct off the procedure is the same question along the line to the fix
// (Doc 4444 8.6.5.2): the vector stands, and the direct is given above the
// ground.
func TestADirectOverRisingGroundWaits(t *testing.T) {
	ground := ridge(shortOfTUKIR, 7000)
	h := onTheWayToTUKIR(t, ground, 0)
	assert.NotContains(t, report(t, h, out(8, 230, 4800)), "direct")
	assert.False(t, departureState(t, h).Vector.Direct)

	ground.at = func(geo.Point) int { return 1500 }
	assert.Equal(t, "TEST123, proceed direct TUKIR, resume own navigation.", report(t, h, out(8, 230, 4800)))
}

// And with the level that clears it where the flight is going higher.
func TestADirectOverRisingGroundGoesWithAHigherLevel(t *testing.T) {
	// Its own climb to the top of this sky is owed first, so the traffic-free
	// route to the direct is an aircraft still short of its level.
	h := onTheWayToTUKIR(t, ridge(shortOfTUKIR, 6000), 33000)
	said := report(t, h, out(8, 230, 3900))
	assert.Equal(t, "TEST123, climb and maintain six thousand, proceed direct TUKIR, resume own navigation.", said)
	state := departureState(t, h)
	assert.Equal(t, state.Climb.ID, state.Vector.ID, "one transmission, one readback")
}

// A level under the ground ahead of a heading this position gave is refused
// with the reason.
func TestALevelUnderTheGroundAheadOfAVectorIsRefused(t *testing.T) {
	ask := judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "3500"}}
	h := onTheWayToTUKIR(t, level(4000), 0, ask, judgementStub{Intent: "altitude_request", Confidence: 0.94,
		Slots: map[string]string{"altitude_ft": "6000"}})
	h.World(out(4, 230, 4800))
	assert.Equal(t, "TEST123, unable three thousand five hundred due terrain.", says(t, h, "request three thousand five hundred"))
	assert.Equal(t, 5000, departureState(t, h).Climb.AltitudeFt)
	assert.Equal(t, "TEST123, climb and maintain six thousand.", says(t, h, "request six thousand"))
}

// On its own route a climb is the procedure's business, and only a descent is
// looked at.
func TestOnItsOwnRouteOnlyADescentIsChecked(t *testing.T) {
	asking := func(feet string) *scenario.Harness {
		h := working(t, departure.Dependencies{
			Model: &speaking{turns: []judgementStub{checkInTurn(),
				{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": feet}}}},
			Airports: airports(), Airspace: terminal(), Terrain: level(9000),
		})
		h.World(out(8, 45, 4500))
		says(t, h, "departure, passing four thousand")
		return h
	}
	assert.Equal(t, "TEST123, climb and maintain six thousand.", says(t, asking("6000"), "request six thousand"))
	assert.Equal(t, "TEST123, unable four thousand due terrain.", says(t, asking("4000"), "request four thousand"))
}

// Overtaking in trail is fixed below the leader, and above it where the ground
// is below.
func TestTrafficIsResolvedUpwardWhereTheGroundIsBelow(t *testing.T) {
	spaced := func(ground contract.Terrain) string {
		h := working(t, departure.Dependencies{
			Model: &speaking{turns: []judgementStub{checkInTurn(),
				{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}},
				{Intent: "readback", Confidence: 0.95}}},
			Airports: airports(), Airspace: terminal(), Sizes: engineClasses(), Terrain: ground,
		})
		h.World(out(4, 45, 2500))
		says(t, h, "departure, passing two thousand")
		says(t, h, "request eight thousand")
		says(t, h, "climb eight thousand, test one two three")
		world := closingOn(180, 6)
		world.Ownship.AltitudeFtMSL = 4700
		return report(t, h, world)
	}
	assert.Equal(t, "TEST123, descend and maintain four thousand.", spaced(nil))
	assert.Equal(t, "TEST123, climb and maintain six thousand.", spaced(level(4600)))
}

// The same for a loss predicted from behind, which no turn moves away from.
func TestALossIsPreventedUpwardRatherThanIntoTheGround(t *testing.T) {
	prevented := func(ground contract.Terrain) string {
		h := working(t, departure.Dependencies{
			Model: &speaking{turns: []judgementStub{checkInTurn()}}, Airports: airports(), Airspace: terminal(),
			Levels: bookWith("behind", 5000), Terrain: ground,
		})
		h.World(out(4, 45, 2500))
		says(t, h, "departure, passing two thousand")
		world := ahead(out(8, 45, 5000), "behind", -7, 5000)
		world.Tracks[0].GroundspeedKts = 400
		return report(t, h, world)
	}
	assert.Contains(t, prevented(nil), "descend and maintain four thousand")
	assert.Contains(t, prevented(level(4600)), "climb and maintain six thousand")
}

// A turn away from traffic into the ground is not given: here the only turn is
// to the right, over it.
func TestATurnAwayFromTrafficIsNotIntoTheGround(t *testing.T) {
	turned := func(ground contract.Terrain) string {
		h := working(t, departure.Dependencies{
			Model: &speaking{turns: []judgementStub{checkInTurn()}}, Airports: airports(), Airspace: terminal(), Terrain: ground,
		})
		h.World(out(4, 45, 2500))
		says(t, h, "departure, passing two thousand")
		view := out(6, 45, 5000)
		ownshipPosition := view.Ownship.Position()
		at := ownshipPosition.Ahead(45, 10, time.Hour)
		view.Tracks = []contract.Track{{
			ID: "oncoming", Class: contract.TrackParticipant, AircraftType: "DH8D",
			LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
			AltitudeFtMSL: 5000, GroundTrackDeg: 225, GroundspeedKts: 220, Motion: contract.MotionMoving,
		}}
		return report(t, h, view)
	}
	assert.Contains(t, turned(nil), "turn right heading")
	assert.Contains(t, turned(level(5400)), "turn right heading", "no higher ahead than here")
	east := &hills{basis: contract.TerrainMesh, at: func(p geo.Point) int {
		if p.LongitudeDeg > -75.55 {
			return 9000
		}
		return 1500
	}}
	said := turned(east)
	assert.Contains(t, said, "traffic, twelve o'clock", "the traffic is still called")
	assert.NotContains(t, said, "turn")
}

// A spacing vector into the ground is not given either.
func TestAVectorForSpacingIsNotIntoTheGround(t *testing.T) {
	spaced := func(ground contract.Terrain) string {
		h := working(t, departure.Dependencies{
			Model: &speaking{turns: []judgementStub{checkInTurn(),
				{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}},
				{Intent: "readback", Confidence: 0.95}}},
			Airports: airports(), Airspace: terminal(), Sizes: engineClasses(), Terrain: ground,
		})
		world := out(4, 45, 2500)
		world.Ownship.AircraftType = "A321"
		h.World(world)
		says(t, h, "departure, passing two thousand")
		says(t, h, "request eight thousand")
		says(t, h, "climb eight thousand, test one two three")
		return report(t, h, blocked(closingOn(180, 6)))
	}
	assert.Contains(t, spaced(level(1500)), "vector for spacing")
	north := &hills{basis: contract.TerrainMesh, at: func(p geo.Point) int {
		if p.LatitudeDeg > 45.45 {
			return 9000
		}
		return 1500
	}}
	assert.NotContains(t, spaced(north), "spacing")
}

// An aircraft in an emergency is told where its field is and who to call, and
// is not cleared straight over the ground between.
func TestAnEmergencyIsNotClearedStraightIntoTheGround(t *testing.T) {
	landing := func(ground contract.Terrain) string {
		h := working(t, departure.Dependencies{
			Model: &speaking{turns: []judgementStub{checkInTurn(),
				{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}},
				{Intent: "landing_request", Confidence: 0.93, Slots: map[string]string{"runway": "25"}}}},
			Airports: airports(), Airspace: terminal(), Terrain: ground,
		})
		h.World(out(6, 45, 2500))
		says(t, h, "departure, passing two thousand")
		says(t, h, "mayday mayday, engine failure")
		return says(t, h, "request return to land runway two five")
	}
	const cleared = "TEST123, roger, cleared direct Ottawa airport, six o'clock, six miles."
	assert.Equal(t, cleared, landing(nil))
	assert.Equal(t, cleared, landing(level(2900)))
	assert.Equal(t, "TEST123, roger, Ottawa airport, six o'clock, six miles.", landing(ridge(-75.64, 6000)))
}

// The question is asked under the position's own state, from its own radar.
func TestTheGroundIsAskedAboutUnderThisStateFromThisRadar(t *testing.T) {
	ground := level(1500)
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{checkInTurn()}}, Airports: vectorSID(), Airspace: terminal(),
		Strips: filedOverTheRidge(5000, 0), Fixes: fixes(), Terrain: ground,
	})
	h.Station(contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", Name: "OTTAWA DEPARTURE",
		FrequencyHz: departureChannel, Country: "Canada"})
	h.World(out(4, 45, 2500))
	says(t, h, "Ottawa departure, AC21 with you")
	require.NotEmpty(t, ground.asked)
	for _, query := range ground.asked {
		assert.Equal(t, "Canada", query.Country)
		assert.Equal(t, cyow.Position(), query.Radar)
	}
}

// Over flat ground, with the minimum four hundred feet above the aircraft when
// it checks in, every word is the same as without a terrain source.
func TestOverFlatGroundNothingIsSaidDifferently(t *testing.T) {
	fly := func(ground contract.Terrain) []string {
		h := working(t, departure.Dependencies{
			Model: &speaking{turns: []judgementStub{checkInTurn(),
				{Intent: "readback", Confidence: 0.95},
				{Intent: "vector_request", Confidence: 0.95},
				{Intent: "readback", Confidence: 0.95},
				{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}},
				{Intent: "readback", Confidence: 0.95},
				{Intent: "vector_request", Confidence: 0.95},
				{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "4000"}}}},
			Airports: vectorSID(), Airspace: terminal(), Strips: filedOverTheRidge(5000, 33000), Fixes: fixes(),
			Sizes: engineClasses(), Levels: bookWith("leader", 6000), Terrain: ground,
		})
		h.World(out(4, 45, 2500))
		said := []string{says(t, h, "Ottawa departure, AC21 with you"), says(t, h, "climb and maintain five thousand, test one two three"),
			says(t, h, "request direct TUKIR"), says(t, h, "fly heading two four zero, test one two three")}
		said = append(said, report(t, h, out(3, 45, 2500)), report(t, h, out(3, 230, 2600)))
		said = append(said, says(t, h, "request eight thousand"), says(t, h, "eight thousand, test one two three"),
			report(t, h, out(8, 230, 4100)))
		said = append(said, says(t, h, "request vectors"), says(t, h, "request four thousand"))
		return append(said, report(t, h, blocked(closingOn(180, 6))), report(t, h, out(20, 230, 11800)))
	}
	without := fly(nil)
	all := strings.Join(without, "\n")
	for _, heard := range []string{"vectors to TUKIR", "climb and maintain", "proceed direct TUKIR", "four thousand", "traffic"} {
		require.Contains(t, all, heard)
	}
	assert.Equal(t, without, fly(level(2900)))
}

// A check-in with no level to give is answered the same way: no turn, or the
// turn with the level it needs.
func TestAVectorAloneAtTheCheckInIsCheckedToo(t *testing.T) {
	h, said := over(t, ridge(westOfField, 4900), filedOverTheRidge(0, 0), out(4, 45, 2500))
	assert.Equal(t, "TEST123, radar contact, four miles northeast of Ottawa.", said)
	assert.True(t, departureState(t, h).VectorHeld)

	_, said = over(t, ridge(westOfField, 5800), filedOverTheRidge(0, 33000), out(6, 45, 4500))
	assert.Equal(t, "TEST123, radar contact, six miles northeast of Ottawa, climb and maintain six thousand, "+
		"fly heading two four zero, vectors to TUKIR.", said)
}

// The level on the strip is not said where it would take an aircraft already
// above it down under the ground ahead.
func TestACheckInAboveItsLevelIsNotSentDownIntoTheGround(t *testing.T) {
	ground := func(terrain contract.Terrain) string {
		_, said := overWith(t, departure.Dependencies{Strips: cleared("4776", 4000), Terrain: terrain}, out(8, 45, 5500))
		return said
	}
	assert.Contains(t, ground(nil), "four thousand")
	assert.Equal(t, "TEST123, radar contact, eight miles northeast of Ottawa.", ground(level(5000)))
}

// The part of a climb traffic leaves is not given where it is under the ground
// ahead of the turn that goes with it.
func TestAPartWayLevelUnderTheGroundIsNotGiven(t *testing.T) {
	said := func(ground contract.Terrain) string {
		world := ahead(out(6, 45, 5900), "leader", 2, 8000)
		world.Tracks[0].GroundTrackDeg = 226
		_, said := overWith(t, departure.Dependencies{Strips: filedOverTheRidge(8000, 0), Terrain: ground,
			Levels: bookWith("leader", 8000)}, world)
		return said
	}
	require.Contains(t, said(nil), "climb and maintain seven thousand")
	assert.NotContains(t, said(ridge(westOfField, 7200)), "seven thousand")
}

// A climb traffic held goes out without the turn the ground still keeps back.
func TestAnOwedLevelAndTheGround(t *testing.T) {
	held := func(ground contract.Terrain) *scenario.Harness {
		h, _ := overWith(t, departure.Dependencies{Strips: filedOverTheRidge(5000, 0), Terrain: ground,
			Levels: bookWith("b738", 5000)}, ahead(out(4, 45, 2500), "b738", 1, 2700))
		require.Equal(t, 5000, departureState(t, h).WantedFt)
		return h
	}
	h := held(ridge(westOfField, 4900))
	assert.Equal(t, "TEST123, climb and maintain five thousand.", report(t, h, out(4, 45, 2600)))
	assert.True(t, departureState(t, h).VectorHeld)

	// Nothing to wait for on a heading it already flies: it is a climb.
	ground := level(1500)
	h = held(ground)
	require.NotNil(t, departureState(t, h).Vector)
	ground.at = func(geo.Point) int { return 6000 }
	assert.Equal(t, "TEST123, climb and maintain five thousand.", report(t, h, out(4, 45, 2600)))
}

// A level owed below the aircraft, after traffic sent it up, waits until the
// ground ahead allows the descent.
func TestAnOwedDescentWaitsForTheGround(t *testing.T) {
	ground := level(4600)
	h, _ := overWith(t, departure.Dependencies{Strips: cleared("4776", 5000), Levels: bookWith("behind", 5000), Terrain: ground},
		out(4, 45, 2500), judgementStub{Intent: "readback", Confidence: 0.95})
	says(t, h, "five thousand")
	world := ahead(out(8, 45, 5000), "behind", -7, 5000)
	world.Tracks[0].GroundspeedKts = 400
	require.Contains(t, report(t, h, world), "climb and maintain six thousand")
	require.Equal(t, 5000, departureState(t, h).WantedFt)

	ground.at = func(geo.Point) int { return 5500 }
	report(t, h, out(10, 45, 6000))
	require.Empty(t, departureState(t, h).AlertedTracks, "the traffic is done with")
	assert.Empty(t, report(t, h, out(10, 45, 6000)))
	ground.at = func(geo.Point) int { return 4600 }
	assert.Equal(t, "TEST123, descend and maintain five thousand.", report(t, h, out(10, 45, 6000)))
}

// A climb is given though it stops short of the minimum ahead of a heading the
// aircraft is flying: the top of this sky is twelve thousand, thirteen is
// needed, and refusing it would leave the aircraft at five.
func TestAClimbShortOfTheGroundAheadIsStillGiven(t *testing.T) {
	ask := func(feet string) judgementStub {
		return judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": feet}}
	}
	onVector := func(next judgementStub) *scenario.Harness {
		ground := level(1500)
		h := onTheWayToTUKIR(t, ground, 33000, next)
		ground.at = func(geo.Point) int { return 13000 }
		require.Equal(t, 5000, departureState(t, h).Climb.AltitudeFt)
		return h
	}
	const top = "TEST123, climb and maintain one two thousand, expect higher from Montreal Center."
	assert.Equal(t, top, report(t, onVector(ask("30000")), out(3, 230, 4900)), "reaching its level")
	assert.Equal(t, top, says(t, onVector(ask("30000")).World(out(3, 230, 4000)), "request flight level three zero zero"))
	assert.Equal(t, "TEST123, climb and maintain eight thousand.",
		says(t, onVector(ask("8000")).World(out(3, 230, 4000)), "request eight thousand"))
	// Above where it is, and under the level it has.
	assert.Equal(t, "TEST123, unable four thousand due terrain.",
		says(t, onVector(ask("4000")).World(out(3, 230, 3200)), "request four thousand"))
}

// nearTUKIR has TUKIR ten miles southwest of the field, so an aircraft can fly
// past it without leaving this position's sky.
func nearTUKIR() contract.Fixes {
	at := out(10, 230, 0).Ownship
	return contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		return contract.Fix{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, ident == "TUKIR", nil
	})
}

// nearFiled is a plan through that TUKIR and on.
func nearFiled() contract.FlightPlans {
	at, next := out(10, 230, 0).Ownship, out(60, 230, 0).Ownship
	return contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Origin: "CYOW", Fixes: []contract.Fix{
			{Ident: "TUKIR", LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg},
			{Ident: "ILUSI", LatitudeDeg: next.LatitudeDeg, LongitudeDeg: next.LongitudeDeg},
		}}, true, nil
	})
}

// Past the fix it was sent direct to, the aircraft is on its route, and where
// its climb stops there is the published altitudes' business.
func TestADirectIsOverOnceItsFixIsBehind(t *testing.T) {
	ask := judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "4500"}}
	back := judgementStub{Intent: "readback", Confidence: 0.95}
	for name, plans := range map[string]contract.FlightPlans{"read back": nil, "with a plan, not read back": nearFiled()} {
		t.Run(name, func(t *testing.T) {
			ground := level(1500)
			turns := []judgementStub{back, back, ask}
			if plans != nil {
				turns = []judgementStub{back, ask}
			}
			h, _ := overWith(t, departure.Dependencies{Strips: filedOverTheRidge(5000, 0), Terrain: ground,
				Fixes: nearTUKIR(), Plans: plans}, out(2, 45, 1500), turns...)
			says(t, h, "five thousand, heading two four zero")
			require.Contains(t, report(t, h, out(6, 230, 4800)), "proceed direct TUKIR")
			if plans == nil {
				says(t, h, "direct TUKIR")
			}
			ground.at = func(geo.Point) int { return 9000 }
			h.World(out(14, 230, 3200))
			assert.Equal(t, "TEST123, climb and maintain four thousand five hundred.", says(t, h, "request four thousand five hundred"))
		})
	}
}

// A turn kept back until the aircraft is past the fix it was for is not given.
func TestAHeldVectorIsNotBackToAFixPassed(t *testing.T) {
	ground := ridge(westOfField, 4900)
	h, _ := overWith(t, departure.Dependencies{Strips: filedOverTheRidge(5000, 0), Terrain: ground,
		Fixes: nearTUKIR(), Plans: nearFiled()}, out(4, 45, 2500), judgementStub{Intent: "readback", Confidence: 0.95})
	require.True(t, departureState(t, h).VectorHeld)
	says(t, h, "climb and maintain five thousand")
	assert.Empty(t, report(t, h, out(14, 230, 4950)))
}

// The direct that ends a turn for traffic is checked as the one that ends any
// other vector is.
func TestTheDirectAfterTrafficWaitsForTheGroundToo(t *testing.T) {
	direct := func(ground contract.Terrain) bool {
		board := filedOverTheRidge(5000, 0)
		board.strip.DepartureProcedure = "NOSUCH1"
		back := judgementStub{Intent: "readback", Confidence: 0.95}
		h, _ := overWith(t, departure.Dependencies{Strips: board, Terrain: ground}, out(4, 45, 2500), back, back)
		says(t, h, "five thousand")
		view := out(6, 45, 5000)
		ownshipPosition := view.Ownship.Position()
		at := ownshipPosition.Ahead(45, 10, time.Hour)
		view.Tracks = []contract.Track{{ID: "oncoming", Class: contract.TrackParticipant, AircraftType: "DH8D",
			LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
			AltitudeFtMSL: 5000, GroundTrackDeg: 225, GroundspeedKts: 220, Motion: contract.MotionMoving}}
		require.Contains(t, report(t, h, view), "turn right heading")
		says(t, h, "right heading zero niner zero")
		report(t, h, out(8, 60, 5000))
		report(t, h, out(8, 60, 5000))
		return departureState(t, h).Vector.Direct
	}
	assert.True(t, direct(nil))
	assert.False(t, direct(ridge(shortOfTUKIR, 7000)))
}
