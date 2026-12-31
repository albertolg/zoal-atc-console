package ground_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohareKandL is the way AAL947 was given at O'Hare from the lane between the K
// and L gates to runway 27L: the places of its route, as the recording has them.
func ohareKandL() contract.Surface {
	at := []contract.SurfaceNode{
		{ID: "n183", LatitudeDeg: 41.976159, LongitudeDeg: -87.89904},
		{ID: "j156", LatitudeDeg: 41.975909877, LongitudeDeg: -87.898106307},
		{ID: "j159", LatitudeDeg: 41.975693518, LongitudeDeg: -87.897295412},
		{ID: "j168", LatitudeDeg: 41.975505946, LongitudeDeg: -87.896592408},
		{ID: "n184", LatitudeDeg: 41.975318, LongitudeDeg: -87.895888},
		{ID: "n266", LatitudeDeg: 41.975134, LongitudeDeg: -87.895249},
		{ID: "n264", LatitudeDeg: 41.975856, LongitudeDeg: -87.895245},
		{ID: "n265", LatitudeDeg: 41.976754, LongitudeDeg: -87.895241},
		{ID: "n263", LatitudeDeg: 41.977635, LongitudeDeg: -87.895234},
		{ID: "n316", LatitudeDeg: 41.977639, LongitudeDeg: -87.894332},
		{ID: "n311", LatitudeDeg: 41.97861, LongitudeDeg: -87.894329},
		{ID: "n307", LatitudeDeg: 41.980908, LongitudeDeg: -87.891243},
		{ID: "n217", LatitudeDeg: 41.981678, LongitudeDeg: -87.890371},
		{ID: "n251", LatitudeDeg: 41.982788, LongitudeDeg: -87.890367},
		{ID: "n252", LatitudeDeg: 41.983077, LongitudeDeg: -87.890365, Runway: "27L"},
	}
	taxiways := []string{"A", "A", "A", "A", "A", "A16", "A16", "A16", "B", "B", "B", "B", "PP", "PP"}
	surface := contract.Surface{
		AirportID: "KORD",
		Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			{Ident: "9R", LatitudeDeg: 41.983889, LongitudeDeg: -87.9315728},
			{Ident: "27L", LatitudeDeg: 41.9838935, LongitudeDeg: -87.8902081},
		}, WidthFt: 150}},
	}
	for i, node := range at {
		node.Kind = contract.SurfaceTaxiway
		if node.Runway != "" {
			node.Kind = contract.SurfaceRunwayHold
		}
		surface.Nodes = append(surface.Nodes, node)
		if i > 0 {
			surface.Edges = append(surface.Edges, contract.SurfaceEdge{From: at[i-1].ID, To: node.ID, Taxiway: taxiways[i-1]})
		}
	}
	return surface
}

// At a simulated O'Hare AAL947 stopped on A16, 43 metres past one place on its
// route and 55 short of the next. Every five minutes it took back the lane by the K
// and L gates, 250 metres behind it, and five aircraft waited 248 minutes there to
// be pushed. The positions are the recorded ones.
func TestAnAircraftStandingBetweenTwoPlacesDoesNotTakeBackWhatIsBehindIt(t *testing.T) {
	zones := newAuthority()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, map[string]string{"destination": "runway 27L"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return ohareKandL(), true, nil
		}),
		Zones: zones,
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: "AAL947", Callsign: "AAL947"})
	h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel}).Tune(groundChannel)
	pushed := standingAt(41.97625, -87.89938)
	pushed.Ownship.HeadingDeg = 109.7
	issuedTaxi(t, h, pushed)

	for _, passing := range [][2]float64{
		{41.976012, -87.89849}, {41.975637, -87.897085}, {41.975258, -87.895681},
		{41.975443, -87.895249}, {41.976553, -87.895242},
	} {
		report(t, h, standingAt(passing[0], passing[1]))
	}
	stopped := standingAt(41.977143, -87.895238)
	report(t, h, stopped)
	require.NotContains(t, zones.placesAt("KORD", "AAL947"), "segment:j156|n183", "given back as it passed")

	for range 4 {
		h.Advance(5*time.Minute + time.Second)
		report(t, h, stopped)
	}
	held := zones.placesAt("KORD", "AAL947")
	assert.Contains(t, held, "segment:n263|n265", "the pavement under it")
	assert.Contains(t, held, "segment:n251|n252", "and all of the way on")
	for _, zone := range zonesHeld(t, zones, "KORD", "AAL947") {
		if zone.Place == "segment:n263|n265" || zone.Place == "segment:n251|n252" {
			assert.True(t, zone.Until.After(scenarioNow.Add(30*time.Minute)), "%s from the last renewal", zone.Place)
		}
	}
	for _, push := range [][]string{{"s167", "n183", "j156"}, {"s160", "j159", "j168"}, {"s176", "j156", "j159"}} {
		at := contract.Intersection("KORD", "waiting", push[1], push[2], "")
		at.Until = scenarioNow.Add(time.Hour)
		wanted := append(contract.ZonesAlong("KORD", "waiting", "pushback", scenarioNow.Add(time.Hour), push), at)
		reservation, err := zones.Reserve(t.Context(), wanted)
		require.NoError(t, err)
		assert.True(t, reservation.Granted, "the push onto %s", push[2])
		require.NoError(t, zones.Release(t.Context(), "KORD", "waiting"))
	}
}

func zonesHeld(t *testing.T, zones *authority, facility, flightID string) []contract.SurfaceZone {
	t.Helper()
	held, err := zones.Held(t.Context(), facility, flightID)
	require.NoError(t, err)
	return held
}

// onAlpha is an aircraft with a taxi from Gate 12 to runway 25 that has gone past
// the second place on Alpha.
func onAlpha(t *testing.T, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	h := crossingAlpha(t, zones)
	report(t, h, at("a2"))
	return h
}

const (
	alphaFromGate  = "segment:FAA_COMPLEX_A1|FAA_COMPLEX_GATE12"
	alphaToTheLine = "segment:FAA_COMPLEX_A2|FAA_COMPLEX_H14"
)

// offAlpha is a place on the field a hundred metres and more from the route: a
// pilot who took a wrong turn.
func offAlpha() contract.WorldView {
	world := between("a2", "hold14", 0.5)
	world.Ownship.LatitudeDeg += 0.002
	world.Ownship.GroundspeedKts = 0
	return world
}

// Where an aircraft off its route has got to is not known. What it still has is
// kept, and nothing it had given back is taken.
func TestAnAircraftOffItsRouteKeepsWhatItHasAndTakesNothingBack(t *testing.T) {
	zones := newAuthority()
	h := onAlpha(t, zones)
	before := zones.places("flight-1")
	require.NotContains(t, before, alphaFromGate)

	h.Advance(6 * time.Minute)
	report(t, h, offAlpha())
	assert.ElementsMatch(t, before, zones.places("flight-1"))
	for _, zone := range zonesHeld(t, zones, "FAA-COMPLEX", "flight-1") {
		assert.True(t, zone.Until.After(scenarioNow.Add(20*time.Minute)), "%s is renewed", zone.Place)
	}
}

// A route just given may begin well away from the aircraft. All of it is ahead.
func TestAnAircraftNotYetOnItsRouteKeepsAllOfIt(t *testing.T) {
	zones := newAuthority()
	h := crossingAlpha(t, zones)
	before := zones.places("flight-1")
	h.Advance(6 * time.Minute)
	away := at("gate12")
	away.Ownship.LongitudeDeg -= 0.001
	report(t, h, away)
	assert.ElementsMatch(t, before, zones.places("flight-1"))
	assert.Contains(t, before, alphaFromGate)
}

// Pavement lost while no console was running is taken again from where the
// aircraft is. Where that is not known all of it is, because the way ahead has to
// be its own.
func TestPavementThatLapsedIsTakenAgain(t *testing.T) {
	for name, test := range map[string]struct {
		world  contract.WorldView
		behind bool
	}{
		"on its route":  {between("a2", "hold14", 0.5), false},
		"off its route": {offAlpha(), true},
	} {
		t.Run(name, func(t *testing.T) {
			zones := newAuthority()
			h := onAlpha(t, zones)
			require.NoError(t, zones.Release(t.Context(), "FAA-COMPLEX", "flight-1"))
			h.Advance(16 * time.Minute)
			report(t, h, test.world)
			held := zones.places("flight-1")
			assert.Contains(t, held, alphaToTheLine)
			assert.Equal(t, test.behind, slices.Contains(held, alphaFromGate))
		})
	}
}

// An aircraft that has gone over a runway without Tower is across it before it
// reaches the next place on its route.
func TestAnAircraftBetweenTwoPlacesAcrossARunwayIsGivenTheWayOn(t *testing.T) {
	zones := newAuthority()
	h := onAlpha(t, zones)
	report(t, h, between("a3", "a4", 0.5))
	held := zones.places("flight-1")
	assert.Contains(t, held, "segment:FAA_COMPLEX_A3|FAA_COMPLEX_A4")
	assert.Empty(t, groundState(t, h).Taxi.ReservedTo)
}
