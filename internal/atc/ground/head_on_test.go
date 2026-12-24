package ground_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// aircraftOn is another flight's aircraft standing on the field, named the
// way the picture names a participant.
func aircraftOn(flightID, where, aircraftType string) contract.Track {
	track := target("participant:"+flightID, where, scenarioNow)
	track.FlightID = flightID
	track.Class = contract.TrackParticipant
	track.Identification = contract.IdentificationReported
	track.AircraftType = aircraftType
	return track
}

// heldNotFollowing is an aircraft that asked to taxi to runway 25 with this
// traffic on the way, and was held for it rather than told to follow it.
func heldNotFollowing(t *testing.T, traffic contract.Track) *scenario.Harness {
	t.Helper()
	h := complexGroundHolding(t, taxiRequest(), newAuthority())
	h.World(seeing("gate12", traffic))
	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold position")
	assert.NotContains(t, result.Transmission.Text, "follow")
	return h
}

// Into Toronto on 2 December ACA1039 was told "follow the B38M" for UAL2603,
// which Ground had told to hold position for traffic half an hour before and
// never sent. ACA1039 stopped behind it, and so did everything behind
// ACA1039. A stopped aircraft holding no taxi route is going nowhere, and the
// aircraft that would follow it is held instead.
func TestAnAircraftHoldingIsNotOneToFollow(t *testing.T) {
	h := heldNotFollowing(t, aircraftOn("ual2603", "a2", "B38M"))
	assert.True(t, groundState(t, h).Held)
}

// The same aircraft cleared to taxi the same way is a queue, and the aircraft
// is sent behind it as before.
func TestAStoppedAircraftWithARouteIsStillOneToFollow(t *testing.T) {
	zones := newAuthority()
	zones.give(taxiZone("aca1039", "FAA_COMPLEX_A2", "FAA_COMPLEX_H14"))
	leader := aircraftOn("aca1039", "a2", "A320")

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", leader))
	result, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "follow the A320")
	assert.NotContains(t, result.Transmission.Text, "hold position")
}

// taxiZone is a taxi route's segment held by another flight.
func taxiZone(flightID, from, to string) contract.SurfaceZone {
	zone := contract.Segment("FAA-COMPLEX", flightID, from, to)
	zone.Purpose = "taxi"
	return zone
}

// between is the aircraft some fraction of the way from one place to the
// next, pointing at the second.
func between(from, to string, fraction float64) contract.WorldView {
	a, b := places[from], places[to]
	world := at(from)
	world.Ownship.LatitudeDeg = a[0] + (b[0]-a[0])*fraction
	world.Ownship.LongitudeDeg = a[1] + (b[1]-a[1])*fraction
	world.Ownship.GroundspeedKts = 15
	world.Ownship.HeadingDeg = bearing(a, b)
	return world
}

func bearing(a, b [2]float64) float64 {
	east := (b[1] - a[1]) * math.Cos(a[0]*math.Pi/180)
	north := b[0] - a[0]
	return math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)
}

// Pavement goes back as the aircraft passes it, and an aircraft more than
// halfway down a segment is nearest the place at its far end without being
// past anything. Released there, the segment under it went to whoever asked
// for the other direction: into Toronto ACA763, taxiing in to Gate A3, met
// JZA780 taxiing out of the same lane nose to nose.
func TestTheSegmentUnderTheAircraftIsNotGivenBack(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))
	_, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, groundState(t, h).Taxi)

	_, err = h.World(between("a1", "a2", 0.98)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	held := zones.places("flight-1")
	assert.Contains(t, held, "segment:FAA_COMPLEX_A1|FAA_COMPLEX_A2", "the aircraft is on it")
	assert.NotContains(t, held, "segment:FAA_COMPLEX_A1|FAA_COMPLEX_GATE12", "the gate is behind it")
}

// A route is held while its aircraft is on it. Its zones carry an expiry so a
// dead console does not keep a field's pavement for ever, and into Toronto on
// 2 December aircraft held on the ramp outlived it: the lanes they stood in
// lapsed under them and went to aircraft taxiing the other way.
func TestARouteIsRenewedWhileItsAircraftIsOnIt(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))
	_, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	issued := groundState(t, h).Taxi
	require.NotNil(t, issued)
	require.False(t, issued.Reserved.IsZero())

	h.Advance(6 * time.Minute)
	_, err = h.World(between("a1", "a2", 0.98)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	renewed := groundState(t, h).Taxi
	require.NotNil(t, renewed)
	assert.True(t, renewed.Reserved.After(issued.Reserved), "renewed")

	held, err := zones.Held(context.Background(), "FAA-COMPLEX", "flight-1")
	require.NoError(t, err)
	require.NotEmpty(t, held)
	for _, zone := range held {
		if zone.Place == "segment:FAA_COMPLEX_A4|FAA_COMPLEX_H25" {
			assert.True(t, zone.Until.After(issued.Reserved.Add(16*time.Minute)),
				"the pavement ahead runs fifteen minutes from the renewal, not from the issue")
		}
	}

	h.Advance(time.Minute)
	again, err := h.World(between("a1", "a2", 0.98)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	for _, event := range again.Outcome.Events {
		assert.NotEqual(t, "ground.taxi_route_renewed", event.Kind, "a minute later is too soon to renew again")
	}
}
