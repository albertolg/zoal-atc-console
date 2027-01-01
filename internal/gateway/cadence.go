package gateway

import (
	"context"
	"strconv"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// How often a cockpit on the ground is asked to report. Left to itself the client
// reports five times a second there, and every reader of the telemetry stream pays for
// each one. None looks that often: controllers are shown an aircraft every two seconds,
// the pictures and the panel are drawn once a second, and another cockpit is sent at
// most two a second (docs/development/aircraft-leg.md, "How often a cockpit reports").
const (
	// taxiInterval is what an aircraft moving on the ground is asked for.
	taxiInterval = 500 * time.Millisecond
	// parkedInterval is what one standing still is asked for. It is no slower than
	// the client is in cruise, so DefaultReconnectQuiet is still three reports.
	parkedInterval = time.Second
	// parkedAfter is how long it has to stand before it is asked for fewer, so that
	// one that stops in a queue for taxi is not told of it every time.
	parkedAfter = 10 * time.Second
	// movingKts is the least groundspeed that is not standing still.
	movingKts = 1.0
)

// cadence is how often one connection's client has been asked to report. The client
// forgets what it was asked when its socket drops, and so does this: it goes with the
// connection.
type cadence struct {
	// asked is the interval last asked for, zero while the client keeps its own.
	asked time.Duration
	// moved is when the aircraft was last seen moving, or first seen.
	moved time.Time
}

// wanted is the interval to ask for now: zero in the air, where the client's own two
// reports a second low down and one above are right.
func (c *cadence) wanted(state *wire.TelemetrySnapshot, now time.Time) time.Duration {
	if c.moved.IsZero() || !state.OnGround || state.GroundspeedKts >= movingKts {
		c.moved = now
	}
	switch {
	case !state.OnGround:
		return 0
	case now.Sub(c.moved) >= parkedAfter:
		return parkedInterval
	default:
		return taxiInterval
	}
}

// profiles name each interval in the client's log, which is all it does with them.
var profiles = map[time.Duration]string{0: "own", taxiInterval: "taxi", parkedInterval: "parked"}

// pace asks the client for the rate its aircraft is to report at, where that is not
// what it was last asked for. One it could not be asked for is asked again with the
// next report.
func (c *connection) pace(ctx context.Context, state *wire.TelemetrySnapshot, now time.Time) {
	interval := c.cadence.wanted(state, now)
	if interval == c.cadence.asked {
		return
	}
	s := c.server
	envelope, err := NewEgressEnvelope(c.eventID("cadence-"+strconv.FormatInt(now.UnixMilli(), 10)), now,
		c.identity.FlightID, c.lease.Epoch, &wire.TelemetryControl{
			Type: wire.TypeTelemetryControl, Profile: profiles[interval], IntervalSecs: interval.Seconds()})
	if err != nil {
		s.log.Error("report rate not built", "flight_id", c.identity.FlightID, "error", err)
		return
	}
	if _, err := s.stream.Publish(ctx, EgressStream(c.identity.FlightID), envelope); err != nil {
		s.log.Warn("report rate not asked for", "flight_id", c.identity.FlightID, "error", err)
		return
	}
	c.cadence.asked = interval
}
