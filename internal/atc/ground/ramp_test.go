package ground_test

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// rampPlaces are positions on the fictional RAMP field: an apron lane with a
// way out at each end, so one of two aircraft nose to nose can be sent round
// the other.
//
//	          Gate 1          Gate 2
//	            |               |
//	 W ---A--- L1 ---A--- E    W2 (off W)
//	 |                    |
//	 B                    C
//	 |                    |
//	SW ---D--- M  ---D--- SE ---E--- [hold 27]
//	                       ========= runway 09/27 =========
var rampPlaces = map[string][2]float64{
	"gate1": {45.0015, -75.0000},
	"gate2": {45.0015, -75.0045},
	"w2":    {45.0010, -75.0045},
	"l1":    {45.0010, -75.0000},
	"w":     {45.0010, -75.0030},
	"e":     {45.0010, -74.9970},
	"sw":    {45.0000, -75.0030},
	"m":     {45.0000, -75.0000},
	"se":    {45.0000, -74.9970},
	"hold":  {45.0000, -74.9940},
}

func rampNode(id string, kind contract.SurfaceNodeKind, name, runway string) contract.SurfaceNode {
	at := rampPlaces[id]
	return contract.SurfaceNode{ID: "R_" + strings.ToUpper(id), Kind: kind, Name: name, Runway: runway,
		LatitudeDeg: at[0], LongitudeDeg: at[1]}
}

func rampField() contract.Surface {
	return contract.Surface{
		AirportID: "RAMP",
		Name:      "Ramp Test Field",
		Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "09", LatitudeDeg: 44.9985, LongitudeDeg: -75.0080},
			{Ident: "27", LatitudeDeg: 44.9985, LongitudeDeg: -74.9800},
		}, WidthFt: 150}},
		Nodes: []contract.SurfaceNode{
			rampNode("gate1", contract.SurfaceParking, "Gate 1", ""),
			rampNode("gate2", contract.SurfaceParking, "Gate 2", ""),
			rampNode("w2", contract.SurfaceTaxiway, "", ""),
			rampNode("l1", contract.SurfaceTaxiway, "", ""),
			rampNode("w", contract.SurfaceTaxiway, "", ""),
			rampNode("e", contract.SurfaceTaxiway, "", ""),
			rampNode("sw", contract.SurfaceTaxiway, "", ""),
			rampNode("m", contract.SurfaceTaxiway, "", ""),
			rampNode("se", contract.SurfaceTaxiway, "", ""),
			rampNode("hold", contract.SurfaceRunwayHold, "", "27"),
		},
		Edges: []contract.SurfaceEdge{
			{From: "R_GATE1", To: "R_L1"},
			{From: "R_GATE2", To: "R_W2"},
			{From: "R_W2", To: "R_W", Taxiway: "A"},
			{From: "R_W", To: "R_L1", Taxiway: "A"},
			{From: "R_L1", To: "R_E", Taxiway: "A"},
			{From: "R_W", To: "R_SW", Taxiway: "B"},
			{From: "R_E", To: "R_SE", Taxiway: "C"},
			{From: "R_SW", To: "R_M", Taxiway: "D"},
			{From: "R_M", To: "R_SE", Taxiway: "D"},
			{From: "R_SE", To: "R_HOLD", Taxiway: "E"},
		},
	}
}

func rampGround(t *testing.T, model contract.LanguageModel, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: model, Stations: stations(), Zones: zones,
		Surfaces: contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
			if airport != "RAMP" {
				return contract.Surface{}, false, nil
			}
			return rampField(), true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "RAMP_GND", Facility: "RAMP", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// onRamp is the aircraft at a place on the RAMP field, pointing toward
// another, moving or not, with traffic around it.
func onRamp(where, toward string, knots float64, tracks ...contract.Track) contract.WorldView {
	here, there := rampPlaces[where], rampPlaces[toward]
	east := (there[1] - here[1]) * math.Cos(here[0]*math.Pi/180)
	north := there[0] - here[0]
	return contract.WorldView{
		Ownship: contract.AircraftState{
			LatitudeDeg: here[0], LongitudeDeg: here[1], OnGround: true,
			HeadingDeg:     math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360),
			GroundspeedKts: knots,
		},
		Tracks: tracks,
	}
}

// rampAircraft is another flight's aircraft standing somewhere on the RAMP
// field, or part of the way from one place to the next.
func rampAircraft(flightID, aircraftType, from, to string, fraction float64, seen time.Time) contract.Track {
	a, b := rampPlaces[from], rampPlaces[to]
	return contract.Track{
		ID: "participant:" + flightID, FlightID: flightID, Callsign: strings.ToUpper(flightID),
		Class: contract.TrackParticipant, Identification: contract.IdentificationReported,
		AircraftType: aircraftType, OnGround: true,
		LatitudeDeg:  a[0] + (b[0]-a[0])*fraction,
		LongitudeDeg: a[1] + (b[1]-a[1])*fraction,
		ObservedAt:   seen, Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise,
		Actor: contract.ActorAircraft, Motion: contract.MotionStopped,
	}
}

func rampZone(flightID, from, to string) contract.SurfaceZone {
	zone := contract.Segment("RAMP", flightID, "R_"+strings.ToUpper(from), "R_"+strings.ToUpper(to))
	zone.Purpose = "taxi"
	return zone
}

func passes(path []string, place string) bool {
	for _, id := range path {
		if id == "R_"+strings.ToUpper(place) {
			return true
		}
	}
	return false
}

// An arrival gives way to traffic coming out of where it is going. It is
// stopped short, the pavement ahead of it is released so the departure can be
// routed out, and it is sent on when the departure has gone.
func TestAnArrivalGivesWayToADepartureComingOutOfTheLane(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}), zones)
	h.World(onRamp("sw", "w", 0))
	issued, err := h.Pilot(t.Context(), "ground, taxi to gate one")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.NotNil(t, groundState(t, h).Taxi)
	require.True(t, groundState(t, h).Taxi.Inbound)
	require.True(t, passes(groundState(t, h).Taxi.Path, "l1"), "in by the west end of the lane")

	pushed := rampAircraft("jza780", "CRJ7", "l1", "l1", 0, scenarioNow)
	held, err := h.World(onRamp("w", "l1", 12, pushed)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Equal(t, "TEST123, hold position, CRJ7 ahead.", held.Transmission.Text)
	state := groundState(t, h)
	assert.Equal(t, pushed.ID, state.RampHeld)
	assert.NotContains(t, zones.placesAt("RAMP", "flight-1"), "segment:R_L1|R_W",
		"the lane goes back, so the departure can be sent out of it")

	require.NotEmpty(t, zones.placesAt("RAMP", "flight-1"), "what it stands on stays held")

	still, err := h.World(onRamp("w", "l1", 0, pushed)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission, "told once")

	gone, err := h.World(onRamp("w", "l1", 0)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, gone.Transmission)
	assert.Equal(t, "TEST123, continue taxi.", gone.Transmission.Text)
	assert.Empty(t, groundState(t, h).RampHeld)
	assert.Contains(t, zones.placesAt("RAMP", "flight-1"), "segment:R_L1|R_W", "and the lane is taken back")
}

// A spacing hold ends when the aircraft ahead moves, so two aircraft nose to
// nose would wait for each other for ever. A departure stopped behind one
// coming the other way is sent out by the other end of the lane once it has
// waited long enough.
func TestADepartureNoseToNoseIsSentRoundTheOtherWay(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 27"}), zones)
	h.World(onRamp("l1", "e", 0))
	_, err := h.Pilot(t.Context(), "ground, taxi to runway two seven")
	require.NoError(t, err)
	require.NotNil(t, groundState(t, h).Taxi)
	require.True(t, passes(groundState(t, h).Taxi.Path, "e"), "out by the east end of the lane")

	// An arrival was given the east end of the lane in the opposite direction,
	// and is stopped eighty metres ahead.
	zones.give(rampZone("aca763", "e", "l1"))
	arrival := rampAircraft("aca763", "A320", "l1", "e", 0.35, scenarioNow)
	held, err := h.World(onRamp("l1", "e", 12, arrival)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Equal(t, "TEST123, hold position, A320 ahead.", held.Transmission.Text)

	h.Advance(30 * time.Second)
	waiting, err := h.World(onRamp("l1", "e", 0, rampAircraft("aca763", "A320", "l1", "e", 0.35, scenarioNow.Add(30*time.Second)))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, waiting.Transmission, "half a minute is a push finishing, not a stand-off")

	h.Advance(2 * time.Minute)
	later := scenarioNow.Add(150 * time.Second)
	rerouted, err := h.World(onRamp("l1", "e", 0, rampAircraft("aca763", "A320", "l1", "e", 0.35, later))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, rerouted.Transmission)
	assert.Contains(t, rerouted.Transmission.Text, "TEST123, traffic ahead, new route, taxi to runway two seven via")
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.False(t, passes(state.Taxi.Path, "e"), "not past the arrival")
	assert.True(t, passes(state.Taxi.Path, "w"), "out by the west end")
	assert.Empty(t, state.SpacingHeld, "the new route is the instruction to taxi")
}

// An aircraft ahead that holds this route the same way is a queue, not a
// stand-off, so the one behind waits however long it takes.
func TestAQueueIsNeverRoutedRound(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 27"}), zones)
	h.World(onRamp("l1", "e", 0))
	_, err := h.Pilot(t.Context(), "ground, taxi to runway two seven")
	require.NoError(t, err)

	zones.give(rampZone("wja629", "l1", "e"))
	zones.give(rampZone("wja629", "e", "se"))
	leader := rampAircraft("wja629", "B38M", "l1", "e", 0.35, scenarioNow)
	held, err := h.World(onRamp("l1", "e", 12, leader)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")

	h.Advance(10 * time.Minute)
	still, err := h.World(onRamp("l1", "e", 0, rampAircraft("wja629", "B38M", "l1", "e", 0.35, scenarioNow.Add(10*time.Minute)))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if still.Transmission != nil {
		assert.NotContains(t, still.Transmission.Text, "new route")
	}
	assert.True(t, passes(groundState(t, h).Taxi.Path, "e"))
}

// A departure held at its stand by an aircraft that is in its way and not going
// anywhere is routed round it.
func TestAHeldDepartureIsRoutedRoundAnAircraftThatIsNotMoving(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 27"}), zones)
	stuck := rampAircraft("aca1039", "A320", "l1", "e", 0.35, scenarioNow)
	h.World(onRamp("l1", "e", 0, stuck))
	held, err := h.Pilot(t.Context(), "ground, taxi to runway two seven")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
	require.True(t, groundState(t, h).Held)

	h.Advance(3 * time.Minute)
	rerouted, err := h.World(onRamp("l1", "e", 0, rampAircraft("aca1039", "A320", "l1", "e", 0.35, scenarioNow.Add(3*time.Minute)))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, rerouted.Transmission)
	assert.Contains(t, rerouted.Transmission.Text, "traffic ahead, new route, taxi to runway two seven via")
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.False(t, passes(state.Taxi.Path, "e"))
	assert.False(t, state.Held)
}

// At a simulated O'Hare AAL2896 was held 110 minutes. The way round the aircraft in
// front of it was refused for another standing further along that way than Ground
// looked, and the next way round, which was clear, was never tried.
func TestAHeldDepartureIsRoutedRoundAnAircraftFurtherAlongTheWayOut(t *testing.T) {
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model:    judging("taxi_request", 0.95, map[string]string{"destination": "runway 27"}),
		Stations: stations(), Zones: newAuthority(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			field := rampField()
			// The second way out goes by W2, 354 m off, and a third, longer, by
			// the north.
			field.Edges = slices.DeleteFunc(field.Edges, func(edge contract.SurfaceEdge) bool {
				return edge.From == "R_W" && edge.To == "R_SW"
			})
			field.Nodes = append(field.Nodes,
				contract.SurfaceNode{ID: "R_N1", Kind: contract.SurfaceTaxiway, LatitudeDeg: 45.0090, LongitudeDeg: -75.0000},
				contract.SurfaceNode{ID: "R_N2", Kind: contract.SurfaceTaxiway, LatitudeDeg: 45.0090, LongitudeDeg: -74.9960})
			field.Edges = append(field.Edges,
				contract.SurfaceEdge{From: "R_W2", To: "R_SW", Taxiway: "B"},
				contract.SurfaceEdge{From: "R_L1", To: "R_N1", Taxiway: "N"},
				contract.SurfaceEdge{From: "R_N1", To: "R_N2", Taxiway: "N"},
				contract.SurfaceEdge{From: "R_N2", To: "R_SE", Taxiway: "N"})
			return field, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "RAMP_GND", Facility: "RAMP", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	world := func(seen time.Time) contract.WorldView {
		return onRamp("l1", "gate1", 0,
			rampAircraft("ual2610", "B738", "l1", "e", 0.35, seen),
			rampAircraft("ual1511", "B738", "w2", "sw", 0.05, seen))
	}
	h.World(world(scenarioNow))
	held, err := h.Pilot(t.Context(), "ground, taxi to runway two seven")
	require.NoError(t, err)
	require.Contains(t, held.Transmission.Text, "hold position")

	h.Advance(3 * time.Minute)
	rerouted, err := h.World(world(scenarioNow.Add(3*time.Minute))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, rerouted.Transmission)
	assert.Contains(t, rerouted.Transmission.Text, "traffic ahead, new route, taxi to runway two seven via")
	assert.True(t, passes(groundState(t, h).Taxi.Path, "n1"))
}

// The aircraft Ground gave way to may be parked on the stand itself. An arrival
// that has waited long enough for its stand is given another.
func TestAnArrivalWhoseStandStaysOccupiedIsGivenAnother(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}), zones)
	h.World(onRamp("sw", "w", 0))
	_, err := h.Pilot(t.Context(), "ground, taxi to gate one")
	require.NoError(t, err)
	require.NotNil(t, groundState(t, h).Taxi)

	boarding := rampAircraft("jza780", "CRJ7", "gate1", "gate1", 0, scenarioNow)
	held, err := h.World(onRamp("w", "l1", 12, boarding)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")

	h.Advance(5 * time.Minute)
	regated, err := h.World(onRamp("w", "l1", 0, rampAircraft("jza780", "CRJ7", "gate1", "gate1", 0, scenarioNow.Add(5*time.Minute)))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, regated.Transmission)
	assert.Contains(t, regated.Transmission.Text, "Gate 2")
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "Gate 2", state.Taxi.Destination)
	assert.Empty(t, state.RampHeld)
}
