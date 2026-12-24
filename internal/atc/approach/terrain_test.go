package approach_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The ground under the vectors (A91).

// ground is the minimum over each point, and what it was read from.
type ground func(at geo.Point) (int, contract.TerrainBasis)

func (g ground) Minimum(_ context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	highest := contract.TerrainMinimum{}
	for _, at := range query.Path {
		feet, basis := g(at)
		if basis == contract.TerrainUnknown {
			return contract.TerrainMinimum{}, nil
		}
		if !highest.Known() || feet > highest.AltitudeFt {
			highest = contract.TerrainMinimum{AltitudeFt: feet, Basis: basis, At: at}
		}
	}
	return highest, nil
}

func (ground) Ground(context.Context, []geo.Point) (float64, bool, error) { return 0, false, nil }

// level is the same minimum everywhere.
func level(feet int, basis contract.TerrainBasis) ground {
	return func(geo.Point) (int, contract.TerrainBasis) { return feet, basis }
}

// brokenTerrain answers nothing but an error.
type brokenTerrain struct{ ground }

func (*brokenTerrain) Minimum(context.Context, contract.TerrainQuery) (contract.TerrainMinimum, error) {
	return contract.TerrainMinimum{AltitudeFt: 15000, Basis: contract.TerrainMesh}, errors.New("no tile")
}

// onFinal08R is where a point is on 08R's final, as relativeTo places one.
func onFinal08R(at geo.Point) (outboundNM, leftNM float64) {
	north := (at.LatitudeDeg - threshold08R.LatitudeDeg) * 60
	east := (at.LongitudeDeg - threshold08R.LongitudeDeg) * 60 * math.Cos(threshold08R.LatitudeDeg*math.Pi/180)
	unitEast, unitNorth := math.Sin(trueCourse08R*math.Pi/180), math.Cos(trueCourse08R*math.Pi/180)
	return -(east*unitEast + north*unitNorth), unitEast*north - unitNorth*east
}

// hill is high ground wherever the predicate says, over a low plain.
func hill(feet int, over func(outboundNM, leftNM float64) bool) ground {
	return func(at geo.Point) (int, contract.TerrainBasis) {
		if over(onFinal08R(at)) {
			return feet, contract.TerrainMesh
		}
		return 1900, contract.TerrainMesh
	}
}

// arrivalOver is an arrival identified at a field with one approach to 08R, in
// weather for it, its sectors at 2,900 feet, filed on an arrival where it is to
// be vectored rather than cleared direct.
func arrivalOver(t *testing.T, terrain contract.Terrain, world contract.WorldView, procedure contract.Procedure, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	return arrivalAt(t, cyow.TransitionAltitudeFt, terrain, world, procedure, turns...)
}

// arrivalAt is arrivalOver at a field with another transition altitude.
func arrivalAt(t *testing.T, transitionFt float64, terrain contract.Terrain, world contract.WorldView, procedure contract.Procedure, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	field := cyow
	field.TransitionAltitudeFt = transitionFt
	field.Procedures = []contract.Procedure{procedure, {Kind: contract.ProcedureSTAR, Ident: "DEANS4"}}
	field.SafeAltitudes = sectorAltitude(2900)
	return arrivalInto(t, field, "DEANS DEANS4", approachFixes(), terrain, world, turns...)
}

// arrivalInto is arrivalOver at a field of its own, with the route filed there.
func arrivalInto(t *testing.T, field contract.Airport, route string, fixes contract.Fixes, terrain contract.Terrain,
	world contract.WorldView, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	h := working(t, approach.Dependencies{
		Terrain: terrain, Fixes: fixes, Stations: stations(), Weather: marginal(),
		Model: &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, turns...)},
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Destination: "CYOW", Route: route}, true, nil
		}),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
	})
	_, err := h.World(world).Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	return h
}

// flight is an aircraft that reads everything back and flies it, beginning its
// turns a few seconds after it is told to as contract.AircraftState.Vectored has
// it, and what it heard.
type flight struct {
	at      geo.Point
	heading float64
	feet    float64
	heard   []*contract.Transmission
	// lowest is the least it was ever above the minimum where it was.
	lowest float64
}

func (f *flight) world() contract.WorldView {
	view := flyingAt(f.at, f.heading, f.feet)
	view.Ownship.GroundspeedKts = 210
	return view
}

// flown flies an identified arrival until it is cleared for its approach.
func (f *flight) flown(t *testing.T, h *scenario.Harness, over ground) {
	t.Helper()
	ctx := context.Background()
	f.lowest = math.Inf(1)
	toldID, told := "", time.Duration(0)
	for elapsed := time.Duration(0); elapsed < 45*time.Minute; elapsed += 5 * time.Second {
		require.NoError(t, h.Played(ctx))
		if key, owed := h.ReadbackKey(ctx); owed {
			_, err := h.Press(ctx, key)
			require.NoError(t, err)
		}
		state := approachState(t, h)
		if state.Approach != nil {
			return
		}
		if assigned := state.Assigned; assigned != nil {
			if assigned.ID != toldID {
				toldID, told = assigned.ID, elapsed
			}
			if assigned.HeadingDeg > 0 && !assigned.Orbit && elapsed-told >= 10*time.Second {
				turn := math.Mod(assigned.HeadingTrueDeg-f.heading+540, 360) - 180
				f.heading = math.Mod(f.heading+math.Max(-12, math.Min(12, turn))+360, 360)
			}
			if assigned.AltitudeFt > 0 {
				f.feet += math.Max(-120, math.Min(120, float64(assigned.AltitudeFt)-f.feet))
			}
		}
		f.at = f.at.Ahead(f.heading, 210, 5*time.Second)
		if over != nil {
			feet, _ := over(f.at)
			f.lowest = math.Min(f.lowest, f.feet-float64(feet))
		}
		if _, said := observed(t, h.Advance(5*time.Second), f.world()); said != nil {
			f.heard = append(f.heard, said)
		}
	}
}

func startingAt(world contract.WorldView) *flight {
	return &flight{at: world.Ownship.Position(), heading: world.Ownship.HeadingDeg, feet: world.Ownship.AltitudeFtMSL}
}

func (f *flight) words() []string {
	words := make([]string, 0, len(f.heard))
	for _, said := range f.heard {
		words = append(words, said.Text)
	}
	return words
}

// arrivals are an arrival from behind the field, one from beside it and one
// from beyond the final.
func arrivals() []contract.WorldView {
	return []contract.WorldView{relativeTo(-24, 6, 279, 9000), relativeTo(-10, 22, 190, 8000), relativeTo(21, 12, 130, 8000)}
}

var requestLower = judgementStub{Intent: "descent_request", Confidence: 0.95}

// At a flat field the ground is under every altitude given, and nothing said is
// different: the descent, the downwind, the base and the turn onto final. Nor is
// it where the port answers nothing, or fails.
func TestTheGroundChangesNothingAtAFlatField(t *testing.T) {
	flat := ground(func(at geo.Point) (int, contract.TerrainBasis) {
		out, left := onFinal08R(at)
		return 1400 + 100*(int(math.Abs(out)+math.Abs(left))%6), contract.TerrainMesh
	})
	for _, start := range arrivals() {
		without := startingAt(start)
		h := arrivalOver(t, nil, start, ils08R)
		before := approachState(t, h)
		without.flown(t, h, nil)
		require.NotNil(t, approachState(t, h).Approach)
		require.GreaterOrEqual(t, len(without.heard), 2)
		for name, terrain := range map[string]contract.Terrain{
			"flat": flat, "unknown": level(15000, contract.TerrainUnknown), "failing": &brokenTerrain{},
		} {
			t.Run(name, func(t *testing.T) {
				with := startingAt(start)
				h := arrivalOver(t, terrain, start, ils08R)
				assert.Equal(t, before.Assigned, approachState(t, h).Assigned)
				with.flown(t, h, nil)
				assert.Equal(t, without.heard, with.heard)
			})
		}
	}
}

// ANZ115 outside every circle, on a heading beside ground that needs 12,000:
// 11,400 was the field's highest sector, and says nothing about the ground
// there. It is kept at 12,000 until it is past, and then brought down to the
// sector altitude it would have had.
func TestAnArrivalIsNotVectoredBelowTheGroundBesideIt(t *testing.T) {
	field := geo.At(-45.021236, 168.739247)
	start := field.Ahead(300, 45, time.Hour)
	beside := ground(func(at geo.Point) (int, contract.TerrainBasis) {
		if miles := at.DistanceNM(field); miles > 34 && miles < 60 {
			return 12000, contract.TerrainMesh
		}
		return 8500, contract.TerrainMesh
	})
	h, _ := (&queenstown{terrain: beside}).identified(t, flyingAt(start, 120, 20000))
	f := &flight{at: start, heading: 120, feet: 20000}
	f.flown(t, h, beside)

	require.NotNil(t, approachState(t, h).Approach, f.words())
	assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
	said := strings.Join(f.words(), "\n")
	assert.Contains(t, said, "one two thousand feet, vectors RNAV Zulu runway two three approach")
	assert.Contains(t, said, "one one thousand four hundred feet")
	assert.NotContains(t, said, "xpect lower", "nothing is in the way but the ground")
}

// The grid's one number for a degree square counts outside every published
// circle, and never against the sector published for the place.
func TestTheGridIsIgnoredInsideAPublishedCircle(t *testing.T) {
	grid := level(9000, contract.TerrainGrid)
	inside := startingAt(relativeTo(10, 22, 190, 12000))
	h := arrivalOver(t, grid, inside.world(), ils08R, requestLower)
	assert.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)

	outside := startingAt(relativeTo(-60, 6, 279, 12000))
	h = arrivalOver(t, grid, outside.world(), ils08R)
	assert.Equal(t, 9000, approachState(t, h).Assigned.AltitudeFt)

	// The mesh counts anywhere.
	h = arrivalOver(t, level(9000, contract.TerrainMesh), inside.world(), ils08R, requestLower)
	assert.Equal(t, 9000, approachState(t, h).Assigned.AltitudeFt)
}

// Rising ground where the base would be flown: the downwind is carried on past
// it, and the base is given where it is clear.
func TestTheBaseWaitsForTheGroundBesideFinal(t *testing.T) {
	ridge := hill(6000, func(out, left float64) bool { return left > 0.5 && left < 3 && out > 3 && out < 17.5 })
	f := startingAt(relativeTo(0, 4, 279, 3000))
	h := arrivalOver(t, ridge, f.world(), ils08R)
	f.flown(t, h, ridge)
	require.NotNil(t, approachState(t, h).Approach, f.words())
	assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
	out, _ := onFinal08R(f.at)
	assert.Greater(t, out, 17.0)
	for _, said := range f.words() {
		assert.NotContains(t, said, "climb")
	}
}

// Ground beyond the downwind is crossed above it, and where final is joined is
// not moved by it.
func TestGroundOnTheWayDoesNotMoveTheJoin(t *testing.T) {
	ridge := hill(5000, func(out, left float64) bool { return out < -5 && out > -12 })
	f := startingAt(relativeTo(-20, 6, 279, 8000))
	h := arrivalOver(t, ridge, f.world(), ils08R)
	assert.Equal(t, 5000, approachState(t, h).Assigned.AltitudeFt)
	f.flown(t, h, ridge)
	require.NotNil(t, approachState(t, h).Approach, f.words())
	assert.GreaterOrEqual(t, f.lowest, -100.0)
	assert.Contains(t, f.words(), "TEST123, descend and maintain three thousand.", "the rest once it is past")
	assert.Contains(t, f.words()[len(f.heard)-1], "maintain three thousand until established on the localizer")
	out, _ := onFinal08R(f.at)
	assert.Less(t, out, 17.0)
}

// Ground where final is joined does move it: out to where the glidepath is over
// it, and it is held there until established.
func TestGroundAtTheJoinIsHeldOver(t *testing.T) {
	high := hill(4200, func(out, _ float64) bool { return out > 6 && out < 20 })
	f := startingAt(relativeTo(-10, 4, 279, 8000))
	h := arrivalOver(t, high, f.world(), ils08R)
	_, first := observed(t, h.Advance(flown), f.world())
	require.NotNil(t, first)
	assert.Equal(t, 4200, approachState(t, h).Vectoring.AltitudeFt)
	assert.Zero(t, approachState(t, h).WantedFt, "nothing lower is owed short of the approach")
	f.flown(t, h, high)
	require.NotNil(t, approachState(t, h).Approach, f.words())
	assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
	assert.Contains(t, f.words()[len(f.heard)-1], "maintain four thousand two hundred until established on the localizer")
}

// No heading to final clears the ground: direct to the fix the approach is
// published to begin at, over the ground on the way there. With no fix in reach
// it keeps what it has, and one that asked is told what to expect.
func TestWithNoWayThroughTheApproachIsFlownAsPublished(t *testing.T) {
	wall := hill(9000, func(out, left float64) bool { return out > 5 && math.Abs(left) < 7 })
	start := relativeTo(33, 10, 99, 9000)
	asking := judgementStub{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}}

	without := arrivalOver(t, nil, start, ilsWithTransition(false), asking)
	result, err := without.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.Contains(t, result.Transmission.Text, "vectors ILS", "on an arrival it is vectored")

	h := arrivalOver(t, wall, start, ilsWithTransition(false), asking)
	result, err = h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	assert.Contains(t, result.Transmission.Text, "cleared direct WESTI, cross WESTI at or above four thousand, cleared ILS runway zero eight right approach")
	assert.Nil(t, approachState(t, h).Vectoring)

	h = arrivalOver(t, wall, start, ils08R, asking)
	text, _ := observed(t, h.Advance(time.Minute), start)
	assert.NotContains(t, text, "heading")
	result, err = h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, expect ILS runway zero eight right approach.", result.Transmission.Text)
	assert.Nil(t, approachState(t, h).Vectoring)
}

// The way to a fix is off every published route, so the altitude to cross it at
// clears the ground on the way, and a fix that cannot be come down from over it
// is not one to send anybody to.
func TestDirectToAFixIsOverTheGroundOnTheWay(t *testing.T) {
	asking := judgementStub{Intent: "approach_request", Confidence: 0.95,
		Slots: map[string]string{"approach": "ils", "runway": "08R", "direct": "WESTI"}}
	for feet, want := range map[int]string{
		5000: "cross WESTI at or above five thousand",
		8800: "unable direct WESTI",
	} {
		ridge := hill(feet, func(out, _ float64) bool { return out > 22 && out < 28 })
		h := arrivalOver(t, ridge, relativeTo(33, 10, 99, 9000), ilsWithTransition(false), asking)
		result, err := h.Pilot(context.Background(), "request direct WESTI")
		require.NoError(t, err)
		assert.Contains(t, result.Transmission.Text, want)
	}
}

// A pilot asking for lower over ground that allows none is told so, not told of
// traffic, and is given it once past.
func TestLowerIsGivenPastTheGround(t *testing.T) {
	ridge := hill(6000, func(out, _ float64) bool { return out < 0 })
	start := relativeTo(-14, 6, 279, 6000)
	h := arrivalOver(t, ridge, start, ils08R, requestLower)
	result, err := h.Pilot(context.Background(), "request lower")
	require.NoError(t, err)
	assert.Equal(t, "TEST123, unable lower.", result.Transmission.Text)
	assert.Equal(t, 3000, approachState(t, h).WantedFt)

	f := startingAt(start)
	f.flown(t, h, ridge)
	assert.GreaterOrEqual(t, f.lowest, -100.0, f.words())
	assert.Contains(t, strings.Join(f.words(), "\n"), "descend and maintain three thousand")
	assert.Zero(t, approachState(t, h).WantedFt)
}

// A missed approach is turned only where the climb clears the ground on the
// turn, and otherwise flies the one that is published.
func TestAMissedApproachIsNotTurnedIntoRisingGround(t *testing.T) {
	for name, tc := range map[string]struct {
		terrain ground
		want    string
	}{
		"clear":    {hill(1900, func(float64, float64) bool { return false }), "vectors ILS runway zero eight right approach"},
		"mountain": {hill(8000, func(_, left float64) bool { return math.Abs(left) > 2.5 }), "fly the published missed approach, climb and maintain"},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrivalOver(t, tc.terrain, relativeTo(17, -2, 99, 4000), ils08R,
				judgementStub{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
				judgementStub{Intent: "missed_approach", Confidence: 0.95})
			assert.Contains(t, missesTheILS(t, h), tc.want)
		})
	}
}

// The aircraft flies on past what was looked at: the level is raised before the
// ground is there, and the heading it is on stays on record.
func TestALevelIsRaisedForGroundFurtherOn(t *testing.T) {
	up := false
	rising := ground(func(at geo.Point) (int, contract.TerrainBasis) {
		out, _ := onFinal08R(at)
		if up && out > 2 {
			return 4600, contract.TerrainMesh
		}
		return 1900, contract.TerrainMesh
	})
	h := arrivalOver(t, rising, relativeTo(-10, 4, 279, 4000), ils08R)
	text, _ := observed(t, h.Advance(flown), relativeTo(-10, 4, 279, 4000))
	require.Contains(t, text, "heading")
	require.NoError(t, h.Played(context.Background()))
	acknowledged(t, h)
	before := approachState(t, h).Assigned
	up = true
	text, _ = observed(t, h.Advance(flown), relativeTo(-4, 4, before.HeadingTrueDeg, 3000))
	assert.Equal(t, "TEST123, climb and maintain four thousand six hundred.", text)
	after := approachState(t, h)
	assert.Equal(t, before.HeadingDeg, after.Assigned.HeadingDeg)
	assert.Equal(t, 3000, after.WantedFt)
}

// Into Queenstown from the south: the nearest fix the approach begins at is
// behind a mountain the aircraft cannot climb over, and the next is not.
func TestTheStartingFixBehindTheGroundIsNotTheOneHeadedFor(t *testing.T) {
	south := geo.At(-45.25, 168.80)
	toward := func(terrain contract.Terrain) string {
		h, _ := (&queenstown{terrain: terrain}).identified(t, flyingAt(south, 0, 11400))
		observed(t, h.Advance(time.Minute), flyingAt(south, 0, 11400))
		require.NotNil(t, approachState(t, h).Vectoring)
		return approachState(t, h).Vectoring.Toward
	}
	nearest := toward(nil)
	next := map[string]string{"UGPED": "ATKIL", "ATKIL": "UGPED"}[nearest]
	blocked := queenstownFixes[nearest]
	open := queenstownFixes[next]
	assert.Equal(t, next, toward(ground(func(at geo.Point) (int, contract.TerrainBasis) {
		if at.DistanceNM(south) > 6 && math.Abs(math.Mod(south.BearingTo(at)-south.BearingTo(blocked)+540, 360)-180) <
			math.Abs(math.Mod(south.BearingTo(at)-south.BearingTo(open)+540, 360)-180) {
			return 20000, contract.TerrainMesh
		}
		return 8500, contract.TerrainMesh
	})))
}

// A circle to lose height in is not flown over ground it would come down to.
func TestNoThreeSixtyOverTheGround(t *testing.T) {
	for name, tc := range map[string]struct {
		feet    int
		circles bool
	}{"low": {1900, true}, "high": {7000, false}} {
		t.Run(name, func(t *testing.T) {
			// Only beyond the aircraft, where the circle is and the turn onto
			// final is not.
			up := false
			beside := hill(tc.feet, func(_, left float64) bool { return up && left > 3.2 })
			h := arrivalOver(t, beside, relativeTo(-10, 4, 250, 8000), ils08R)
			observed(t, h.Advance(flown), relativeTo(-10, 4, 250, 8000))
			high := relativeTo(15, 3, trueCourse08R+90, 7500)
			for extension := 1; extension <= 2; extension++ {
				observed(t, h.Advance(flown), high)
			}
			require.Equal(t, uint8(2), approachState(t, h).Vectoring.Extensions)
			up = true
			text, _ := observed(t, h.Advance(flown), high)
			require.NotEmpty(t, text)
			assert.Equal(t, tc.circles, strings.Contains(text, "three-sixty"), text)
		})
	}
}

// On base with ground come up on the intercept: out to where there is more room
// over it, not turned on into it. With ground all round, no heading at all.
func TestTheTurnOntoFinalIsNotIntoTheGround(t *testing.T) {
	onBase := relativeTo(13, 1.8, trueCourse08R+90, 3000)
	for name, tc := range map[string]struct {
		over func(out, left float64) bool
		want string
	}{
		"low":         {func(_, _ float64) bool { return false }, "cleared ILS"},
		"on the turn": {func(out, left float64) bool { return out < 13 && left < 1.2 && left > 0.1 }, "heading"},
		"all round": {func(out, left float64) bool {
			return math.Hypot(out-13, left-1.8) > 0.9 && math.Abs(left) > 0.1
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			up := false
			h := arrivalOver(t, hill(9000, func(out, left float64) bool { return up && tc.over(out, left) }),
				relativeTo(-10, 4, 279, 4000), ils08R)
			observed(t, h.Advance(flown), relativeTo(-10, 4, 279, 4000))
			for outbound := 8.0; !approachState(t, h).Vectoring.Base; outbound++ {
				require.Less(t, outbound, 20.0, "never given a base")
				observed(t, h.Advance(flown), relativeTo(outbound, 4, 259, 3000))
			}
			up = true
			text, _ := observed(t, h.Advance(flown), onBase)
			if tc.want == "" {
				assert.NotContains(t, text, "heading")
			} else {
				assert.Contains(t, text, tc.want)
			}
			assert.Equal(t, name == "low", approachState(t, h).Approach != nil)
		})
	}
}

// The turn onto final given while still turning onto the base asks the ground
// the same question (#1208).
func TestTheInterceptInTheBaseTurnIsNotIntoTheGround(t *testing.T) {
	for name, tc := range map[string]struct {
		over    func(out, left float64) bool
		cleared bool
	}{
		"low":              {func(float64, float64) bool { return false }, true},
		"on the intercept": {func(out, left float64) bool { return out < 16 && left > -1.6 && left < -0.1 }, false},
	} {
		t.Run(name, func(t *testing.T) {
			up := false
			h := (&warned{terrain: hill(9000, func(out, left float64) bool { return up && tc.over(out, left) })}).
				asking(t, relativeTo(-10, -4, trueCourse08R+180, 8000))
			wide := relativeTo(15, -4, trueCourse08R+180, 3000)
			wide.Ownship.GroundspeedKts = 210
			observed(t, h, wide)
			require.True(t, approachState(t, h).Vectoring.Base)
			require.NoError(t, h.Played(context.Background()))
			acknowledged(t, h)
			up = true
			observed(t, h.Advance(10*time.Second), midTurn(-2.2))
			assert.Equal(t, tc.cleared, approachState(t, h).Approach != nil)
		})
	}
}

// Ground above any climb on every heading there is: nothing is said, and the
// arrival is looked at again.
func TestNoVectorIntoGroundThatCannotBeClimbedOver(t *testing.T) {
	start := relativeTo(-10, 6, 279, 5000)
	up := true
	ring := hill(12000, func(out, left float64) bool {
		return up && math.Hypot(out+10, left-6) > 2 && math.Abs(left) > 1
	})
	h := arrivalOver(t, ring, start, ils08R)
	text, _ := observed(t, h.Advance(flown), start)
	assert.NotContains(t, text, "heading")
	assert.Nil(t, approachState(t, h).Vectoring)

	up = false
	observed(t, h.Advance(flown), start)
	observed(t, h.Advance(flown), start)
	assert.NotNil(t, approachState(t, h).Vectoring)
}

// A heading read back and not flown is said again (A83), and not where it has
// come to be into ground above the level that went with it.
func TestAHeadingIsNotSaidAgainIntoTheGround(t *testing.T) {
	for name, high := range map[string]bool{"low": false, "high": true} {
		t.Run(name, func(t *testing.T) {
			up := false
			start := relativeTo(-10, 4, 250, 4000)
			h := arrivalOver(t, hill(9000, func(out, _ float64) bool { return up && out > -9 }), start, ils08R)
			observed(t, h.Advance(flown), start)
			require.NoError(t, h.Played(context.Background()))
			acknowledged(t, h)
			assigned := approachState(t, h).Assigned
			require.Positive(t, assigned.HeadingDeg)
			up = high
			off := relativeTo(-10, 4, math.Mod(assigned.HeadingTrueDeg+90, 360), 3000)
			text, _ := observed(t, h.Advance(flown), off)
			assert.Equal(t, !high, strings.Contains(text, "check heading"), text)
		})
	}
}

// On a day of low pressure a flight level is nearer the ground than it reads:
// the level given is the one that clears it. An altitude is on the local
// setting and is what it says, and a level already there is not climbed from.
func TestAFlightLevelIsHigherOverTheGroundOnALowPressureDay(t *testing.T) {
	for name, tc := range map[string]struct {
		transition, takenOff float64
		want                 int
	}{
		"standard":       {10000, 0, 12000},
		"low pressure":   {10000, 640, 12700},
		"high pressure":  {10000, -640, 12000},
		"below a level":  {18000, 640, 12000},
		"none published": {0, 640, 12000},
	} {
		t.Run(name, func(t *testing.T) {
			world := relativeTo(-60, 6, 279, 20000)
			world.Ownship.PressureAltitudeKnown = true
			world.Ownship.PressureAltitudeFt = 20000 + tc.takenOff
			h := arrivalAt(t, tc.transition, level(12000, contract.TerrainMesh), world, ils08R)
			assert.Equal(t, tc.want, approachState(t, h).Assigned.AltitudeFt)

			// Down there, it is not told to climb.
			world.Ownship.AltitudeFtMSL = 12000
			world.Ownship.PressureAltitudeFt = world.Ownship.AltitudeFtMSL + tc.takenOff
			for range 3 {
				text, _ := observed(t, h.Advance(flown), world)
				assert.NotContains(t, text, "climb")
			}
		})
	}
}
