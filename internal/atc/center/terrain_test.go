package center_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// hills gives the minimum altitude at each place. A path's minimum is the
// highest of its points, as the mesh answers.
type hills struct {
	at    func(geo.Point) int
	basis contract.TerrainBasis
	err   error
	// asked counts minimum lookups, and looked counts ground lookups.
	asked, looked int
}

func (h *hills) Minimum(_ context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	h.asked++
	if h.err != nil {
		return contract.TerrainMinimum{}, h.err
	}
	highest := contract.TerrainMinimum{Basis: h.basis}
	for _, point := range query.Path {
		if feet := h.at(point); feet > highest.AltitudeFt {
			highest.AltitudeFt, highest.At = feet, point
		}
	}
	return highest, nil
}

// Ground is a thousand feet under the minimum, and only the mesh basis has any.
func (h *hills) Ground(_ context.Context, path []geo.Point) (float64, bool, error) {
	h.looked++
	highest := 0
	for _, point := range path {
		highest = max(highest, h.at(point)-1000)
	}
	return float64(highest), h.err == nil && h.basis == contract.TerrainMesh, h.err
}

// flat needs three thousand feet everywhere, which no level in these tests is
// below.
func flat() *hills {
	return &hills{basis: contract.TerrainMesh, at: func(geo.Point) int { return 3000 }}
}

// ridge needs an altitude between two longitudes, and is flat either side.
func ridge(west, east float64, feet int) *hills {
	return &hills{basis: contract.TerrainMesh, at: func(p geo.Point) int {
		if p.LongitudeDeg >= west && p.LongitudeDeg <= east {
			return feet
		}
		return 3000
	}}
}

// southern is high ground everywhere south of the route the aircraft is on.
func southern(feet int) *hills {
	return &hills{basis: contract.TerrainMesh, at: func(p geo.Point) int {
		if p.LatitudeDeg < 45.47 {
			return feet
		}
		return 3000
	}}
}

// sherbrooke is the field at the end of the eastbound route, at 70 west.
var sherbrooke = contract.Airport{ICAO: "CYSC", Name: "Sherbrooke", City: "Sherbrooke", LatitudeDeg: 45.5, LongitudeDeg: -70}

// eastArrival starts at EASTB and is at or below one one thousand at EASTC.
var eastArrival = contract.Procedure{
	Kind: contract.ProcedureSTAR, Ident: "EASTB2", Runways: []string{"06"},
	Segments: []contract.ProcedureSegment{{
		Kind: contract.SegmentRunway, Transition: "RW06", Runways: []string{"06"}, Legs: []contract.ProcedureLeg{
			{Fix: "EASTB", Path: "IF"},
			{Fix: "EASTC", Path: "TF", AltitudeFt: 11000, AltitudeRule: "-"},
		},
	}},
}

const (
	plainRoute   = "DCT WESTO DCT ANTEG DCT EASTB DCT EASTC"
	arrivalRoute = "DCT WESTO DCT ANTEG DCT EASTB EASTB2"
)

// over is an aircraft bound for Sherbrooke, identified at the position world
// gives, with a centre that owns all of the airspace. One going west checks in
// on a heading somebody else gave it.
func over(t *testing.T, terrain contract.Terrain, route string, book contract.Levels, world contract.WorldView, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	var published []contract.Procedure
	if strings.Contains(route, eastArrival.Ident) {
		published = []contract.Procedure{eastArrival}
	}
	return overField(t, terrain, route, published, book, world, turns...)
}

// overField is over with the arrivals the field publishes.
func overField(t *testing.T, terrain contract.Terrain, route string, published []contract.Procedure, book contract.Levels,
	world contract.WorldView, turns ...judgementStub) *scenario.Harness {

	t.Helper()
	checkIn, words := judgementStub{Intent: "check_in", Confidence: 0.95}, "montreal center, test one two three"
	if world.Ownship.HeadingDeg == 270 {
		checkIn.Slots = map[string]string{"heading": "270"}
		words += ", flying heading 270"
	}
	field := sherbrooke
	field.Procedures = published
	h, err := scenario.New(center.New(center.Dependencies{
		Model:   &speaking{turns: append([]judgementStub{checkIn}, turns...)},
		Terrain: terrain, Levels: book,
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "CYOW", Callsign: "TEST123", IFR: true, DestinationICAO: "CYSC", Route: route,
			AltitudeFt: int(world.Ownship.AltitudeFtMSL), CruiseAltitudeFt: int(world.Ownship.AltitudeFtMSL), ClearanceID: "cx-1", IssuedBy: "CYOW_DEL",
		}},
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, icao == "CYSC", nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "06"}, true, nil
		}),
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			fix, found := eastboundFixes[strings.ToUpper(ident)]
			return fix, found, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(world)
	_, err = h.Pilot(context.Background(), words)
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)
	return h
}

func wanting(fix string) judgementStub {
	return judgementStub{Intent: "direct_request", Confidence: 0.94, Slots: map[string]string{"fix": fix}}
}

func around(side string) judgementStub {
	return judgementStub{Intent: "weather_deviation", Confidence: 0.94, Slots: map[string]string{"direction": side}}
}

// asked is what the position answers a pilot whose words the scenario has
// already judged.
func asked(t *testing.T, h *scenario.Harness, words string) contract.Transmission {
	t.Helper()
	result, err := h.Pilot(context.Background(), words)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return *result.Transmission
}

// said is the words of a report's outcome, or nothing.
func said(t *testing.T, h *scenario.Harness, world contract.WorldView) string {
	t.Helper()
	if transmission := observed(t, h, world); transmission != nil {
		return transmission.Text
	}
	return ""
}

// The ridge is between the aircraft and the fix it was cleared direct to. The
// requested descent stops at what the ridge needs, with the reason, and the
// rest is given once the aircraft is past.
func TestADescentOnADirectStopsAtTheRidgeAndTheRestIsGivenPastIt(t *testing.T) {
	h := over(t, ridge(-73.2, -72.8, 13400), plainRoute, nil, flying(-73.6, 23000, 90), wanting("EASTC"), requesting("11000"))
	require.Equal(t, "TEST123, proceed direct EASTC.", asked(t, h, "request direct EASTC").Text)

	assert.Equal(t, "TEST123, unable one one thousand due terrain, descend and maintain one five thousand, expect lower.",
		asked(t, h, "request one one thousand").Text)
	state := centerState(t, h)
	assert.Equal(t, 15000, state.Assigned.AltitudeFt, "thirteen thousand four hundred, as a level for this direction")
	assert.Equal(t, 11000, state.WantedFt, "still owed")
	assert.True(t, state.WantedOverGround)

	assert.Empty(t, said(t, h, flying(-73.3, 15000, 90)), "the ridge is still ahead")
	assert.Empty(t, said(t, h, flying(-73, 15000, 90)), "and under it")
	assert.Equal(t, "TEST123, descend and maintain one one thousand.", said(t, h, flying(-72.75, 15000, 90)))
	assert.Zero(t, centerState(t, h).WantedFt)
}

// The descent this position plans for an arrival works the same way: as far as
// the ground on the direct allows, and then the rest.
func TestThePlannedDescentOnADirectStopsAtTheRidge(t *testing.T) {
	h := over(t, ridge(-72.2, -71.6, 13400), plainRoute, nil, flying(-73.6, 23000, 90), wanting("EASTC"),
		judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"direction": "lower"}})
	asked(t, h, "request direct EASTC")

	assert.Equal(t, "TEST123, descend and maintain one four thousand.", said(t, h, flying(-72, 18000, 90)))
	assert.Equal(t, "TEST123, unable lower due terrain, maintain one four thousand.", asked(t, h, "request lower").Text)
	assert.Empty(t, said(t, h, flying(-71.8, 15000, 90)))
	assert.Equal(t, "TEST123, descend and maintain one zero thousand.", said(t, h, flying(-71.5, 14000, 90)))
	assert.Empty(t, said(t, h, flying(-71.4, 13000, 90)), "nothing is owed after it")
}

// A descent below the level still owed settles it, so the pilot is not later
// cleared "down" to a level above the one they have.
func TestALowerLevelThanTheOneOwedSettlesIt(t *testing.T) {
	h := over(t, ridge(-72.2, -71.6, 13400), plainRoute, nil, flying(-73.6, 23000, 90), wanting("EASTC"), requesting("11000"))
	asked(t, h, "request direct EASTC")
	asked(t, h, "request one one thousand")

	assert.Equal(t, "TEST123, descend and maintain one zero thousand.", said(t, h, flying(-71.5, 16000, 90)))
	assert.Empty(t, said(t, h, flying(-71.4, 15000, 90)))
}

// On the filed route or the published arrival, the chart's own altitudes are
// the minimum, so the same ridge changes nothing.
func TestTheSameDescentOnThePublishedRouteIsUnchanged(t *testing.T) {
	terrain := ridge(-72.2, -71.6, 13400)
	h := over(t, terrain, plainRoute, nil, flying(-73.6, 23000, 90), requesting("11000"))
	assert.Equal(t, "TEST123, descend and maintain one one thousand.", asked(t, h, "request one one thousand").Text)

	h = over(t, terrain, plainRoute, nil, flying(-73.6, 23000, 90))
	assert.Equal(t, "TEST123, descend and maintain one zero thousand.", said(t, h, flying(-72, 18000, 90)))

	h = over(t, terrain, arrivalRoute, nil, flying(-73.6, 35000, 90))
	assert.Equal(t, "TEST123, descend via the EASTB two arrival.", said(t, h, flying(-73.05, 35000, 90)))
	assert.Zero(t, terrain.asked, "nothing asked about a published route")
}

// An arrival's altitudes hold only from its first fix. On a direct to that fix
// over higher ground, the aircraft is stepped down, and is given the arrival's
// altitudes once past.
func TestDescendViaWaitsForTheGroundOnTheWayToTheArrival(t *testing.T) {
	h := over(t, ridge(-72.8, -72.3, 19400), arrivalRoute, nil, flying(-73.6, 35000, 90), wanting("EASTB"))
	asked(t, h, "request direct EASTB")

	assert.Equal(t, "TEST123, descend and maintain flight level two one zero.", said(t, h, flying(-73.05, 35000, 90)))
	assert.False(t, centerState(t, h).DescendVia)
	assert.Equal(t, "TEST123, descend via the EASTB two arrival.", said(t, h, flying(-72.25, 24000, 90)))
	assert.True(t, centerState(t, h).DescendVia)
}

// Two aircraft are head on, and descending under the traffic would go into the
// ground.
func TestAnAlertThatWouldGoIntoTheGroundGoesUpInstead(t *testing.T) {
	alert := func(terrain contract.Terrain, direct bool) contract.Transmission {
		h := over(t, terrain, plainRoute, newLevelBook(), flying(-73.6, 15000, 90), wanting("EASTC"))
		if direct {
			asked(t, h, "request direct EASTC")
		}
		transmission := observed(t, h, participant(flying(-73.5, 15000, 90), "oncoming", 90, 12, 15000, 270, 450))
		require.NotNil(t, transmission)
		assert.Equal(t, contract.CategorySafetyAlert, transmission.Category)
		return *transmission
	}
	high := ridge(-74, -71, 14400)
	assert.Contains(t, alert(flat(), true).Text, "advise you descend and maintain one three thousand immediately")
	up := alert(high, true)
	assert.Contains(t, up.Text, "advise you climb and maintain one seven thousand immediately")
	require.Len(t, up.Elements, 1)
	assert.Equal(t, 17000, up.Elements[0].Altitude.Feet)
	assert.Contains(t, alert(high, false).Text, "advise you descend and maintain one three thousand immediately",
		"on its route the aircraft has the airway's minimum")
}

// A requested direct over higher ground comes with a climb where the aircraft
// can be above it in time, and is otherwise refused with the reason.
func TestARequestedDirectOverHighGroundIsClimbedOrRefused(t *testing.T) {
	h := over(t, ridge(-72.2, -71.6, 13400), plainRoute, nil, flying(-73.6, 12000, 90), wanting("EASTC"))
	climbing := asked(t, h, "request direct EASTC")
	assert.Equal(t, "TEST123, climb and maintain one five thousand, proceed direct EASTC.", climbing.Text)
	assert.True(t, climbing.RequiresReadback)
	require.Len(t, climbing.Elements, 2)
	state := centerState(t, h)
	assert.Equal(t, 15000, state.Assigned.AltitudeFt)
	assert.Equal(t, "EASTC", state.Direct)

	h = over(t, ridge(-73.5, -71.6, 19400), plainRoute, nil, flying(-73.6, 12000, 90), wanting("EASTC"))
	refused := asked(t, h, "request direct EASTC")
	assert.Equal(t, "TEST123, unable direct EASTC due terrain.", refused.Text)
	assert.False(t, refused.RequiresReadback)
	assert.Empty(t, centerState(t, h).Direct, "it stays on its route")
}

// An aircraft on another controller's heading is turned back to its route when
// the ground on the way allows. Until then it stays on the heading, and a pilot
// who asks is told why.
func TestTheTurnBackToTheRouteWaitsForTheGround(t *testing.T) {
	vectored := flying(-74, 12000, 270)
	h := over(t, ridge(-73.98, -71, 22400), plainRoute, nil, vectored, wanting(""))
	require.NotNil(t, centerState(t, h).OnVector)
	assert.Empty(t, said(t, h, vectored))
	assert.Equal(t, "TEST123, unable, terrain, continue heading two seven zero, expect direct ANTEG.",
		asked(t, h, "request resume own navigation").Text)
	assert.NotNil(t, centerState(t, h).OnVector)

	h = over(t, ridge(-73.2, -73, 14400), plainRoute, nil, vectored)
	assert.Equal(t, "TEST123, climb and maintain one five thousand, proceed direct ANTEG.", said(t, h, vectored))

	h = over(t, flat(), plainRoute, nil, vectored)
	assert.Equal(t, "TEST123, proceed direct ANTEG.", said(t, h, vectored))
}

// A descent on a heading is checked along the heading, not along the route.
func TestADescentOnAVectorStopsAtTheGroundUnderIt(t *testing.T) {
	vectored := flying(-74, 23000, 270)
	blocked := participant(vectored, "oncoming", 90, 14, 23000, 270, 440) // keeps it on the heading
	h := over(t, ridge(-75, -74.1, 13400), plainRoute, nil, vectored, requesting("11000"))
	h.World(blocked)
	assert.Equal(t, "TEST123, unable one one thousand due terrain, descend and maintain one five thousand, expect lower.",
		asked(t, h, "request one one thousand").Text)

	h = over(t, ridge(-73.9, -71, 13400), plainRoute, nil, vectored, requesting("11000"))
	h.World(blocked)
	assert.Equal(t, "TEST123, descend and maintain one one thousand.", asked(t, h, "request one one thousand").Text)
}

// With high ground to the south, a deviation that way is not approved, and the
// other side is offered or given.
func TestADeviationTowardHighGroundGoesTheOtherWay(t *testing.T) {
	low := flying(-73.6, 12000, 90)
	h := over(t, southern(19400), plainRoute, nil, low, around("right"))
	assert.Equal(t, "TEST123, unable deviation right due terrain, advise if able deviation left.", asked(t, h, "request right deviation").Text)
	assert.False(t, centerState(t, h).Deviating)

	h = over(t, southern(19400), plainRoute, nil, low, around(""))
	assert.Equal(t, "TEST123, deviation left of course approved, when able proceed direct ANTEG.", asked(t, h, "request deviation").Text)

	everywhere := &hills{basis: contract.TerrainGrid, at: func(geo.Point) int { return 19400 }}
	h = over(t, everywhere, plainRoute, nil, low, around("left"))
	assert.Equal(t, "TEST123, unable deviation left due terrain, advise intentions.", asked(t, h, "request left deviation").Text)
}

// A deviation over ground the aircraft can climb above in time comes with the
// climb.
func TestADeviationOverHigherGroundComesWithTheClimb(t *testing.T) {
	foothills := &hills{basis: contract.TerrainMesh, at: func(p geo.Point) int {
		if p.LatitudeDeg < 45.4 {
			return 13400
		}
		return 3000
	}}
	h := over(t, foothills, plainRoute, nil, flying(-73.9, 12000, 90), around("right"))
	approved := asked(t, h, "request right deviation")
	assert.Equal(t, "TEST123, climb and maintain one five thousand, deviation right of course approved, when able proceed direct ANTEG.",
		approved.Text)
	assert.True(t, approved.RequiresReadback)
	assert.Equal(t, 15000, centerState(t, h).Assigned.AltitudeFt)
}

// A deviation off an arrival comes with its own level, which is also no lower
// than the ground to the sides allows.
func TestADeviationOffTheArrivalIsHeldAboveTheGround(t *testing.T) {
	h := over(t, ridge(-73.5, -71.6, 17400), arrivalRoute, nil, flying(-73.6, 35000, 90), around(""))
	require.Equal(t, "TEST123, descend via the EASTB two arrival.", said(t, h, flying(-73.05, 35000, 90)))
	assert.Equal(t, "TEST123, deviations left and right of course approved, descend and maintain flight level one eight zero.",
		asked(t, h, "request deviation for weather").Text)
	assert.Equal(t, 10000, centerState(t, h).WantedFt, "the rest is owed")
}

// At cruise no altitude the aircraft is at or going to is below any minimum, so
// terrain is not queried.
func TestNothingIsAskedHighAboveEveryMinimum(t *testing.T) {
	terrain := ridge(-74, -71, 29000)
	h := over(t, terrain, plainRoute, nil, flying(-73.6, 37000, 90), wanting("EASTC"), around("left"))
	assert.Equal(t, "TEST123, proceed direct EASTC.", asked(t, h, "request direct EASTC").Text)
	assert.Contains(t, asked(t, h, "request left deviation").Text, "deviation left of course approved")
	said(t, h, flying(-73.5, 37000, 90))
	assert.Zero(t, terrain.asked)
}

// With no terrain, terrain that fails or knows nothing, and flat ground, every
// transmission is the same.
func TestNoTerrainUnknownTerrainAndFlatGroundChangeNothing(t *testing.T) {
	book := func() contract.Levels { return newLevelBook() }
	oncoming := func(longitude, feet float64) contract.WorldView {
		return participant(flying(longitude, feet, 90), "oncoming", 90, 12, feet, 270, 450)
	}
	flights := map[string]func(contract.Terrain) []*contract.Transmission{
		"direct and down": func(terrain contract.Terrain) []*contract.Transmission {
			h := over(t, terrain, plainRoute, book(), flying(-73.6, 23000, 90), wanting("EASTC"), requesting("11000"))
			direct, down := asked(t, h, "request direct EASTC"), asked(t, h, "request one one thousand")
			return []*contract.Transmission{&direct, &down,
				observed(t, h, flying(-73, 15000, 90)), observed(t, h, flying(-72, 12000, 90)), observed(t, h, flying(-71.5, 11000, 90))}
		},
		"planned descent": func(terrain contract.Terrain) []*contract.Transmission {
			h := over(t, terrain, plainRoute, book(), flying(-73.6, 23000, 90), wanting("EASTC"))
			direct := asked(t, h, "request direct EASTC")
			return []*contract.Transmission{&direct, observed(t, h, flying(-72, 18000, 90)), observed(t, h, flying(-71.5, 14000, 90))}
		},
		"low direct": func(terrain contract.Terrain) []*contract.Transmission {
			h := over(t, terrain, plainRoute, book(), flying(-73.6, 12000, 90), wanting("EASTC"))
			direct := asked(t, h, "request direct EASTC")
			return []*contract.Transmission{&direct, observed(t, h, flying(-73.4, 12000, 90))}
		},
		"alert": func(terrain contract.Terrain) []*contract.Transmission {
			h := over(t, terrain, plainRoute, book(), flying(-73.6, 15000, 90), wanting("EASTC"))
			direct := asked(t, h, "request direct EASTC")
			return []*contract.Transmission{&direct, observed(t, h, oncoming(-73.5, 15000)), observed(t, h, flying(-73.4, 13000, 90))}
		},
		"vector": func(terrain contract.Terrain) []*contract.Transmission {
			h := over(t, terrain, plainRoute, book(), flying(-74, 12000, 270), requesting("10000"))
			down := asked(t, h, "request one zero thousand")
			return []*contract.Transmission{&down, observed(t, h, flying(-74.1, 11000, 270)), observed(t, h, flying(-74, 10000, 90))}
		},
		"deviation": func(terrain contract.Terrain) []*contract.Transmission {
			h := over(t, terrain, plainRoute, book(), flying(-73.6, 12000, 90), around(""), requesting("10000"))
			around, down := asked(t, h, "request deviation"), asked(t, h, "request one zero thousand")
			return []*contract.Transmission{&around, &down, observed(t, h, flying(-73.4, 11000, 90))}
		},
		"arrival": func(terrain contract.Terrain) []*contract.Transmission {
			h := over(t, terrain, arrivalRoute, book(), flying(-73.6, 35000, 90), wanting("EASTB"), around("left"), wanting("EASTC"))
			direct := asked(t, h, "request direct EASTB")
			via := observed(t, h, flying(-73.05, 35000, 90))
			deviation := asked(t, h, "request left deviation")
			h.World(flying(-72.6, 24000, 90))
			back := asked(t, h, "request direct EASTC")
			return []*contract.Transmission{&direct, via, &deviation, &back, observed(t, h, flying(-72.2, 20000, 90))}
		},
	}
	high := func(geo.Point) int { return 25000 }
	for name, fly := range flights {
		before := fly(nil)
		for port, terrain := range map[string]contract.Terrain{
			"flat": flat(), "unknown": &hills{at: high}, "failing": &hills{at: high, basis: contract.TerrainMesh, err: errors.New("no mesh")},
		} {
			assert.Equal(t, before, fly(terrain), "%s over %s", name, port)
		}
		assert.NotEqual(t, before, fly(&hills{at: high, basis: contract.TerrainMesh}), "%s is a flight the ground matters to", name)
	}
}

// An arrival nobody filed starts with a direct to its first fix, so it waits
// where the ground on the way does not allow one.
func TestAnAssignedArrivalWaitsForTheGroundOnTheWayToIt(t *testing.T) {
	low := flying(-72.6, 12000, 90)
	withArrival := func(terrain contract.Terrain) *scenario.Harness {
		return overField(t, terrain, plainRoute, []contract.Procedure{eastArrival}, nil, low)
	}
	assert.Equal(t, "TEST123, recleared direct EASTB, EASTB two arrival, landing east.", said(t, withArrival(flat()), low))

	// The grid basis raises no terrain alert, which would otherwise be said
	// first.
	high := ridge(-72.55, -72, 19400)
	high.basis = contract.TerrainGrid
	h := withArrival(high)
	assert.NotContains(t, said(t, h, low), "EASTB")
	assert.Empty(t, centerState(t, h).ArrivalVia)
}

// The open tier's terrain tool reads the ground under the aircraft, and what
// may be assigned over it and ahead.
func TestTheTerrainToolReadsTheGroundAhead(t *testing.T) {
	var record string
	model := &unplacedModel{intent: "off_procedure", unable: "height of the mountains here", explain: "look_it_up",
		lookup: []contract.ModelResponse{toolCall("terrain", map[string]any{})}}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(), Settings: switched(true), Terrain: ridge(-73.9, -73, 6400),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(flying(-74, 37000, 90))
	heard, err := h.Pilot(context.Background(), "montreal center, how high are the mountains ahead of us?")
	require.NoError(t, err)

	model.lookup = append(model.lookup, contract.ModelResponse{})
	model.onLookup = func(request contract.ModelRequest) contract.ModelResponse {
		messages := request.Conversation.Messages
		record = messages[len(messages)-1].Content
		return contract.ModelResponse{Text: `{"say":"The highest ground ahead is 5400 feet.","confidence":0.9}`}
	}
	scenario.AnswerNow(t, h, heard)
	assert.Contains(t, record, "highest ground under the aircraft: 2000 ft")
	assert.Contains(t, record, "highest ground over the next three minutes: 5400 ft")
	assert.Contains(t, record, "lowest altitude a controller may assign over the next three minutes: 6400 ft")
}

// Rejoining the arrival after a deviation, over ground higher than the
// arrival's altitudes, the direct comes with a level, and the altitudes follow
// once the aircraft is past.
func TestARejoinedArrivalsAltitudesWaitForTheGround(t *testing.T) {
	h := over(t, ridge(-72.8, -72.3, 19400), arrivalRoute, nil, flying(-73.6, 35000, 90), around("left"), wanting("EASTC"))
	require.Equal(t, "TEST123, descend via the EASTB two arrival.", said(t, h, flying(-73.05, 35000, 90)))
	asked(t, h, "request left deviation")
	require.True(t, centerState(t, h).ViaCancelled)

	h.World(flying(-72.95, 30000, 90))
	back := asked(t, h, "clear of weather, request direct EASTC")
	assert.Equal(t, "TEST123, descend and maintain flight level two zero zero, proceed direct EASTC rejoin STAR.", back.Text)
	assert.False(t, centerState(t, h).DescendVia)
	assert.Empty(t, said(t, h, flying(-72.6, 25000, 90)), "over it")
	assert.Equal(t, "TEST123, descend via the EASTB two arrival.", said(t, h, flying(-72.25, 21000, 90)))
}

// An aircraft deviating around weather is off its route until it is cleared
// back or says it is back, so its descent is checked along the way it is going.
func TestADescentWhileDeviatingStopsAtTheGround(t *testing.T) {
	// No fix is far enough ahead to be cleared back to.
	terrain := ridge(-71.1, -70.5, 13400)
	h := over(t, terrain, plainRoute, nil, flying(-71.3, 23000, 60), around("left"), requesting("11000"))
	asked(t, h, "request left deviation")
	require.True(t, centerState(t, h).Deviating)
	require.Empty(t, centerState(t, h).Direct)
	assert.Contains(t, asked(t, h, "request one one thousand").Text, "unable one one thousand due terrain")
}
