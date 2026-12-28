package ground_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// At a simulated O'Hare AAL793 asked to push off H16 onto Alpha and was still there
// when the run ended 27 minutes later. RPA3503 and those behind it were on their way
// to 22L, as AAL793 was, over the junction its nose would be left pointing at. The
// places are where they were recorded, 95 seconds after AAL793 asked and again 96
// seconds later.
var (
	aal793     = parked{"AAL793", 41.97273, -87.900809, 57.7}
	rpa3503    = parked{"RPA3503", 41.97229, -87.90912, 270.4}
	rpa3503Now = parked{"RPA3503", 41.9721, -87.904999, 94.4}
)

// taxiingAt is an aircraft taxiing at fifteen knots, as itself or as others see it.
func (p *parked) taxiingAt(kts float64) (contract.WorldView, contract.Track) {
	world := p.world()
	world.Ownship.GroundspeedKts = kts
	motion := contract.MotionMoving
	if kts < 1 {
		motion = contract.MotionStopped
	}
	return world, contract.Track{
		ID: p.callsign, FlightID: p.callsign, Callsign: p.callsign, AircraftType: "E170",
		Class: contract.TrackParticipant, Actor: contract.ActorAircraft, Identification: contract.IdentificationReported,
		Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise, ObservedAt: scenarioNow,
		LatitudeDeg: p.lat, LongitudeDeg: p.lon, GroundTrackDeg: p.faces, GroundspeedKts: kts,
		OnGround: true, Motion: motion,
	}
}

// streamTo22L is RPA3503 with its taxi to 22L, past H16.
func streamTo22L(t *testing.T, zones contract.SurfaceZones) *scenario.Harness {
	t.Helper()
	h := ohareDeparture(t, zones, "RPA3503", "22L")
	surface := ohare(t)
	at := surface.Nodes[slices.IndexFunc(surface.Nodes, func(n contract.SurfaceNode) bool { return n.ID == "n279" })]
	from := parked{"RPA3503", at.LatitudeDeg, at.LongitudeDeg, 90}
	_, err := h.World(from.world()).Press(t.Context(), "taxi_departure")
	require.NoError(t, err)
	taxi := groundState(t, h).Taxi
	require.NotNil(t, taxi)
	require.Contains(t, taxi.Path, "j141")
	require.Contains(t, taxi.Path, "j140")
	return h
}

// asksToPush is AAL793 asking at its gate with these around it.
func asksToPush(t *testing.T, zones contract.SurfaceZones, tracks ...contract.Track) (*scenario.Harness, bool) {
	t.Helper()
	h := ohareDeparture(t, zones, "AAL793", "22L")
	world := aal793.world()
	world.Tracks = tracks
	_, err := h.World(world).Press(t.Context(), "pushback")
	require.NoError(t, err)
	push := groundState(t, h).Pushback
	require.NotNil(t, push)
	return h, push.Approved
}

func TestAPushGoesOutInFrontOfATaxiFarBehindGoingItsWay(t *testing.T) {
	zones := newAuthority()
	streamTo22L(t, zones)
	_, far := rpa3503.taxiingAt(15)
	h, approved := asksToPush(t, zones, far)
	require.True(t, approved)
	assert.Equal(t, []string{"RPA3503"}, groundState(t, h).Pushback.AheadOf)

	// The way on was only asked about, and is not kept from anybody.
	held, err := zones.Held(t.Context(), "KORD", "AAL793")
	require.NoError(t, err)
	for _, zone := range held {
		assert.NotContains(t, zone.Place, "n274")
		assert.NotContains(t, zone.Place, "past a crossing")
	}

	// Pushed, it taxis out ahead of the one behind.
	world := standingAt(41.972054, -87.900813)
	world.Ownship.HeadingDeg = 90
	_, near := rpa3503Now.taxiingAt(0)
	world.Tracks = []contract.Track{near}
	_, err = h.World(world).Press(t.Context(), "taxi_departure")
	require.NoError(t, err)
	assert.NotNil(t, groundState(t, h).Taxi)
}

// The push would come out under the wing of a taxi this near, standing or not.
func TestAPushWaitsForATaxiTooNearToStopBehindIt(t *testing.T) {
	stale := func(track contract.Track) contract.Track {
		track.ObservedAt = scenarioNow.Add(-time.Minute)
		return track
	}
	_, near := rpa3503Now.taxiingAt(15)
	_, standing := rpa3503Now.taxiingAt(0)
	_, far := rpa3503.taxiingAt(15)
	_, fast := rpa3503.taxiingAt(28)
	for name, tracks := range map[string][]contract.Track{
		"near": {near}, "standing near": {standing}, "far and fast": {fast},
		"not reported for a minute": {stale(far)}, "not seen": nil,
	} {
		t.Run(name, func(t *testing.T) {
			zones := newAuthority()
			streamTo22L(t, zones)
			_, approved := asksToPush(t, zones, tracks...)
			assert.False(t, approved)
			assert.Empty(t, zones.placesAt("KORD", "AAL793"))
		})
	}
}

// Whoever is not going the push's way all along it still keeps it at the gate.
func TestAPushDoesNotGoInFrontOfAnybodyElse(t *testing.T) {
	_, far := rpa3503.taxiingAt(15)
	for name, path := range map[string][]string{
		"coming the other way":         {"n274", "n276", "j140", "j141", "n277"},
		"out of the junction it faces": {"s146", "j140", "j141"},
		"across the junction":          {"s146", "j140", "s140"},
		"joining from another stand":   {"s146", "j140", "n276"},
		"the other way further on":     {"n273", "n275", "n274", "n276"},
	} {
		t.Run(name, func(t *testing.T) {
			zones := newAuthority()
			streamTo22L(t, zones)
			for _, zone := range contract.ZonesAlong("KORD", "OTHER", "taxi", scenarioNow.Add(time.Hour), path) {
				zones.give(zone)
			}
			_, other := rpa3503.taxiingAt(15)
			other.ID, other.FlightID, other.Callsign = "OTHER", "OTHER", "OTHER"
			_, approved := asksToPush(t, zones, far, other)
			assert.False(t, approved)
			assert.Empty(t, zones.placesAt("KORD", "AAL793"))
		})
	}
}

// Nobody asking later is sent past the push, and no other push ends on the junction
// it faces or faces the same one.
func TestTheJunctionAPushFacesIsKeptFromEverybodyWhoAsksLater(t *testing.T) {
	zones := newAuthority()
	streamTo22L(t, zones)
	_, far := rpa3503.taxiingAt(15)
	_, approved := asksToPush(t, zones, far)
	require.True(t, approved)

	surface := ohare(t)
	at := surface.Nodes[slices.IndexFunc(surface.Nodes, func(n contract.SurfaceNode) bool { return n.ID == "n279" })]
	later := ohareDeparture(t, zones, "SKW504E", "22L")
	from := parked{"SKW504E", at.LatitudeDeg, at.LongitudeDeg, 90}
	own := contract.Intersection("KORD", "SKW504E", "j127", "n279", "s1")
	own.Purpose = "taxi"
	zones.give(own)
	_, err := later.World(from.world()).Press(t.Context(), "taxi_departure")
	require.NoError(t, err)
	assert.Nil(t, groundState(t, later).Taxi)
	kept, err := zones.Held(t.Context(), "KORD", "SKW504E")
	require.NoError(t, err)
	require.Len(t, kept, 1, "a taxi refused holds what it held")
	assert.Equal(t, own.Movement, kept[0].Movement)

	for _, id := range []string{"s140", "s146"} {
		stand := surface.Nodes[slices.IndexFunc(surface.Nodes, func(n contract.SurfaceNode) bool { return n.ID == id })]
		junction := surface.Nodes[slices.IndexFunc(surface.Nodes, func(n contract.SurfaceNode) bool { return n.ID == "j140" })]
		facing := junction.Position()
		next := ohareDeparture(t, zones, id, "22L")
		gate := parked{id, stand.LatitudeDeg, stand.LongitudeDeg, facing.BearingTo(stand.Position())}
		world := gate.world()
		world.Tracks = []contract.Track{far}
		_, err := next.World(world).Press(t.Context(), "pushback")
		require.NoError(t, err)
		push := groundState(t, next).Pushback
		require.NotNil(t, push, id)
		assert.False(t, push.Approved, id)
	}
}

// The taxi behind is stopped short of the push, begun or not, and sent on when the
// pushed aircraft has its taxi and has gone.
func TestATaxiWaitsBehindThePushLetOutInFrontOfIt(t *testing.T) {
	zones := newAuthority()
	behind := streamTo22L(t, zones)
	_, far := rpa3503.taxiingAt(15)
	pushing, approved := asksToPush(t, zones, far)
	require.True(t, approved)

	seen := func(at parked, lat, lon float64) contract.WorldView {
		world, _ := at.taxiingAt(15)
		gate := parked{"AAL793", lat, lon, 90}
		_, push := gate.taxiingAt(0)
		world.Tracks = []contract.Track{push}
		return world
	}
	early := parked{"RPA3503", 41.9721, -87.9060, 90}
	assert.Nil(t, reportAfter(t, behind, 0, seen(early, aal793.lat, aal793.lon)).Transmission, "430 metres off")

	near := parked{"RPA3503", 41.9721, -87.9040, 90}
	stopped := reportAfter(t, behind, 0, seen(near, aal793.lat, aal793.lon))
	require.NotNil(t, stopped.Transmission, "264 metres off, with the push not begun")
	assert.Equal(t, contract.ElementHoldPosition, stopped.Transmission.Elements[0].Kind)
	assert.False(t, stopped.Transmission.StaleAt.IsZero(), "not said once it would stop on the push")

	heard(t, behind, stopped.Transmission.ID)
	for range 4 {
		assert.Nil(t, reportAfter(t, behind, 5*time.Second, seen(near, aal793.lat, aal793.lon)).Transmission, "held while it is at the gate")
	}

	out := standingAt(41.972054, -87.900813)
	out.Ownship.HeadingDeg = 90
	_, err := pushing.World(out).Press(t.Context(), "taxi_departure")
	require.NoError(t, err)
	require.NotNil(t, groundState(t, pushing).Taxi)
	going := clearForLongEnough(t, behind, seen(near, 41.9731, -87.8950))
	require.NotNil(t, going.Transmission)
	assert.Contains(t, going.Transmission.Text, "continue taxi")
}

// One already at the push goes on past it: stopped, it would stand where the
// aircraft is being pushed to.
func TestATaxiAtTheEndOfAPushIsNotStoppedThere(t *testing.T) {
	zones := newAuthority()
	behind := streamTo22L(t, zones)
	_, far := rpa3503.taxiingAt(15)
	_, approved := asksToPush(t, zones, far)
	require.True(t, approved)
	at := parked{"RPA3503", 41.97205, -87.9016, 90}
	world, _ := at.taxiingAt(15)
	_, gate := aal793.taxiingAt(0)
	world.Tracks = []contract.Track{gate}
	assert.Nil(t, reportAfter(t, behind, 0, world).Transmission)
}
