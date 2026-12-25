package contract

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// SurfaceZone is one flight's authority to make one movement over one piece of
// an airport's movement area.
//
// A runway is given away whole, as a RunwayHold. A taxi route is many pieces of
// pavement given away at once, most of which several aircraft may share. Two
// going the same way down one taxiway are a queue; two going opposite ways, or
// crossing at one intersection, conflict.
//
// This is the lock, not the route. The route is the ordered list of taxiways
// that was spoken, which later controllers read and an amendment replaces.
// Keeping them separate lets the lock be directional.
//
// Build one with Segment or Intersection, because Place and Movement have to
// agree: Place is the pavement contended for and Movement is which way this
// flight is going over it.
type SurfaceZone struct {
	Facility string `json:"facility"`
	FlightID string `json:"flight_id"`
	// Place is the pavement contended for: a segment's two endpoints in a fixed
	// order, or an intersection's own node. Both directions over one stretch
	// give one Place, so that aircraft going opposite ways contend.
	Place string `json:"place"`
	// Movement is which way the holder is going over Place. Two holders of one
	// Place stand together when their Movements match, or when they merge or
	// diverge at an intersection (Compatible), and exclude each other
	// otherwise.
	Movement string `json:"movement"`
	// Purpose is why the controller took it, in that controller's own words. It
	// is for operators and refusal messages; nothing here reads it.
	Purpose string `json:"purpose,omitempty"`
	// Until is when this authority lapses if nobody gives it back.
	//
	// It is crash recovery only. A zone is released when surveillance shows the
	// aircraft past it, because the console cannot know how long a taxi takes,
	// and an expiry could hand the pavement to somebody else under a moving
	// aircraft. Nothing may depend on it firing.
	Until time.Time `json:"until"`
}

// Segment is the authority to taxi one stretch of pavement from one end of it
// to the other.
//
// Movement is the end being taxied toward, so both aircraft in a queue produce
// the same Movement and an aircraft coming the other way produces a different
// one.
func Segment(facility, flightID, from, to string) SurfaceZone {
	first, second := strings.TrimSpace(from), strings.TrimSpace(to)
	if first > second {
		first, second = second, first
	}
	return SurfaceZone{
		Facility: facility, FlightID: flightID,
		Place: "segment:" + first + "|" + second, Movement: strings.TrimSpace(to),
	}
}

// Intersection is the authority to pass through one point, arriving from one
// neighbour and leaving by another.
//
// Movement is the whole traversal, entry and exit, because both decide who may
// share the point. Aircraft making the same traversal queue. Two that enter
// differently and leave by the same exit merge: the one reserved first goes
// first and the other is told to give way. Two that enter alike and leave
// differently diverge, and are already in order. Anything else, head-on or
// crossing, is exclusive.
func Intersection(facility, flightID, from, node, to string) SurfaceZone {
	return SurfaceZone{
		Facility: facility, FlightID: flightID,
		Place:    "intersection:" + strings.TrimSpace(node),
		Movement: strings.TrimSpace(from) + ">" + strings.TrimSpace(to),
	}
}

// ZonesAlong is the conflict zones a planned route crosses: one for each
// segment in the direction it is taxied, and one for each intersection it
// passes through.
//
// It takes the route as the sequence of places the aircraft goes through, and
// leaves the route itself unchanged.
func ZonesAlong(facility, flightID, purpose string, until time.Time, path []string) []SurfaceZone {
	if len(path) < 2 {
		// One place is not a movement: the aircraft is already where it is
		// going.
		return nil
	}
	zones := make([]SurfaceZone, 0, len(path)*2)
	for i := 0; i+1 < len(path); i++ {
		zones = append(zones, Segment(facility, flightID, path[i], path[i+1]))
		if i+2 < len(path) {
			zones = append(zones, Intersection(facility, flightID, path[i], path[i+1], path[i+2]))
		}
	}
	for i := range zones {
		zones[i].Purpose = purpose
		zones[i].Until = until
	}
	return zones
}

// Between is the two places a segment zone runs between, in the fixed order its
// Place is written in rather than the order anybody is taxiing them. The third
// return is false for an intersection.
//
// It lets a controller name the pavement that refused it, as in "hold position,
// traffic on Bravo", without knowing how a Place is written.
func (z *SurfaceZone) Between() (string, string, bool) {
	rest, found := strings.CutPrefix(z.Place, "segment:")
	if !found {
		return "", "", false
	}
	first, second, paired := strings.Cut(rest, "|")
	if !paired {
		return "", "", false
	}
	return first, second, true
}

// At is the point an intersection zone covers, and false for a segment.
func (z *SurfaceZone) At() (string, bool) {
	return strings.CutPrefix(z.Place, "intersection:")
}

// Key is the identity of this zone's pavement at this field. A taxiway at one
// airport says nothing about the taxiway of the same name at another.
func (z *SurfaceZone) Key() string {
	return strings.ToUpper(strings.TrimSpace(z.Facility)) + ":" + z.Place
}

// Compatible reports whether two zones may stand at once.
//
// Zones on different pavement never contend. On one piece of pavement the same
// movement is a queue, and so is a merge (Merges) or a diverge (Diverges) at an
// intersection; everything else is exclusive.
func (z *SurfaceZone) Compatible(other SurfaceZone) bool {
	if z.Key() != other.Key() {
		return true
	}
	return z.Movement == other.Movement || z.Merges(other) || z.Diverges(other)
}

// Merges reports whether two zones join at one intersection from different
// taxiways and leave it by the same one. The segment after the join is a zone
// of its own and still has to agree on direction, so a merge onto a taxiway
// somebody is coming the other way down is refused there.
func (z *SurfaceZone) Merges(other SurfaceZone) bool {
	if z.Key() != other.Key() {
		return false
	}
	if _, intersection := z.At(); !intersection {
		return false
	}
	in, out, ok := z.traversal()
	otherIn, otherOut, otherOK := other.traversal()
	return ok && otherOK && out == otherOut && in != otherIn
}

// Diverges reports whether two zones arrive at one intersection along the same
// taxiway and leave it by different ones. They were a queue on the way in, and
// the one behind reaches the point only after the one ahead has turned off, so
// neither has to be given an order or refused.
func (z *SurfaceZone) Diverges(other SurfaceZone) bool {
	if z.Key() != other.Key() {
		return false
	}
	if _, intersection := z.At(); !intersection {
		return false
	}
	in, out, ok := z.traversal()
	otherIn, otherOut, otherOK := other.traversal()
	return ok && otherOK && in == otherIn && out != otherOut
}

// traversal is an intersection movement's entry and exit.
func (z *SurfaceZone) traversal() (string, string, bool) {
	in, out, found := strings.Cut(z.Movement, ">")
	return in, out, found && in != "" && out != ""
}

func (z *SurfaceZone) Validate() error {
	if strings.TrimSpace(z.Facility) == "" {
		return fmt.Errorf("atc contract: surface zone needs a facility")
	}
	if strings.TrimSpace(z.FlightID) == "" {
		return fmt.Errorf("atc contract: surface zone needs a flight")
	}
	if strings.TrimSpace(z.Place) == "" {
		return fmt.Errorf("atc contract: surface zone needs a place")
	}
	if strings.TrimSpace(z.Movement) == "" {
		// A zone with no movement would be compatible with every other such
		// zone on its pavement.
		return fmt.Errorf("atc contract: surface zone %s needs a movement", z.Place)
	}
	if z.Until.IsZero() {
		// A zone with no expiry could never be given back if the console that
		// took it died.
		return fmt.Errorf("atc contract: surface zone %s needs an expiry", z.Place)
	}
	return nil
}

// SurfaceReservation is the answer to one attempt at a route.
type SurfaceReservation struct {
	// Granted is all-or-nothing, because part of a route would block other
	// aircraft for a taxi that was never cleared.
	Granted bool
	// Conflicts are the standing zones that refused it, so a controller can say
	// what the taxiway is busy with rather than only that it is busy. It is
	// empty when Granted.
	Conflicts []SurfaceZone
	// Merging are other flights' standing zones this route joins at an
	// intersection from a different taxiway. They were reserved first, so
	// they go first, and the controller tells its aircraft to give way to
	// them. It is set only when Granted.
	Merging []SurfaceZone
}

// SurfaceZones is the shared movement-authority port.
//
// Like Runways and BeaconCodes it is not part of a controller's private state,
// which is per flight: whether a taxiway has already been given away is a
// question about every other aircraft on the field.
type SurfaceZones interface {
	// Reserve takes every zone or none of them, and reports what refused it.
	//
	// It is idempotent for the holder: a flight re-taking pavement it already
	// holds extends its own authority, so a reissued instruction or a reclaimed
	// controller turn is safe.
	Reserve(ctx context.Context, zones []SurfaceZone) (SurfaceReservation, error)
	// Release gives back the named places. Passing none gives back everything
	// this flight holds at the facility, which is what a cancelled taxi, a
	// failed delivery and an ended flight session all need.
	//
	// Only the flight holding a place may release it, so a late release from a
	// withdrawn instruction cannot free pavement somebody else now has.
	Release(ctx context.Context, facility, flightID string, places ...string) error
	// Held is what this flight currently holds at the facility.
	Held(ctx context.Context, facility, flightID string) ([]SurfaceZone, error)
}
