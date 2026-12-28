package ground_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// GJS4472 stopped behind AAL3180 in the line for 27L at a simulated O'Hare, and
// reported it. Told "hold position", and handed to Tower a minute later, it stood
// there for 13 minutes while the line in front of it emptied. SKW5795, farther from
// the runway, is still Ground's to stop.
func TestAStopReportedInTheQueueAtTheRunwayIsNotAHold(t *testing.T) {
	for _, c := range []struct {
		name, callsign, ahead string
		at, inFront           geo.Point
		held                  bool
	}{
		{"in the queue at the runway", "GJS4472", "AAL3180", geo.At(41.982791, -87.892418), geo.At(41.98279, -87.891627), false},
		{"on the way to it", "SKW5795", "UAL764", geo.At(41.982794, -87.894472), geo.At(41.982793, -87.893668), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := ohareDeparture(t, newAuthority(), c.callsign, "27L")
			world := standingAt(41.982799, -87.8965)
			world.Ownship.HeadingDeg = 90.1
			issued, err := h.World(world).Press(t.Context(), "taxi_departure")
			require.NoError(t, err)
			require.NotNil(t, groundState(t, h).Taxi, "%v", issued.Transmission)
			heard(t, h, issued.Transmission.ID)
			readback, offered := h.ReadbackKey(t.Context())
			require.True(t, offered)
			_, err = h.Press(t.Context(), readback)
			require.NoError(t, err)

			world = standingAt(c.at.LatitudeDeg, c.at.LongitudeDeg)
			world.Ownship.HeadingDeg = 90.1
			world.Tracks = []contract.Track{{
				ID: c.ahead, FlightID: c.ahead, Callsign: c.ahead, AircraftType: "B38M",
				Class: contract.TrackParticipant, Actor: contract.ActorAircraft, Identification: contract.IdentificationReported,
				ObservedAt: scenarioNow, LatitudeDeg: c.inFront.LatitudeDeg, LongitudeDeg: c.inFront.LongitudeDeg,
				OnGround: true, Motion: contract.MotionStopped,
			}}
			answer, err := h.World(world).Press(t.Context(), "holding_for_traffic")
			require.NoError(t, err)
			require.NotNil(t, answer.Transmission)
			require.Equal(t, c.held, groundState(t, h).SpacingHeld != "", answer.Transmission.Text)

			// The one in front goes on to the runway, and nothing more is said.
			line := geo.At(41.983077, -87.890365)
			flight := motion.Parked(c.at, 90.1, 14, motion.Performance{})
			flight.Taxi([]geo.Point{c.at, geo.At(41.982788, -87.890367), line}, []geo.Point{line})
			flight.Obey(answer.Transmission.Elements, "KORD", nil)
			for range 120 {
				flight.Advance(1)
			}
			require.Equal(t, c.held, line.SurfaceMeters(flight.State.Position) > 30)
		})
	}
}
