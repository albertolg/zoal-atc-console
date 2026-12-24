package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A line of aircraft down one taxiway is what a queue is, and refusing it would
// make a busy field unworkable. Two aircraft sent at each other down the same
// taxiway is the thing this exists to prevent.
func TestOneTaxiwaySegmentQueuesOneWayAndExcludesTheOther(t *testing.T) {
	leader := contract.Segment("CYYZ", "flight-a", "A1", "A2")
	follower := contract.Segment("CYYZ", "flight-b", "A1", "A2")
	oncoming := contract.Segment("CYYZ", "flight-c", "A2", "A1")

	assert.Equal(t, leader.Key(), follower.Key(), "one stretch of pavement")
	assert.Equal(t, leader.Key(), oncoming.Key(), "and the other way down it is the same stretch")

	assert.True(t, leader.Compatible(follower), "same direction is a queue")
	assert.False(t, leader.Compatible(oncoming), "opposite directions is a head-on")
	assert.False(t, oncoming.Compatible(follower))
}

// Two aircraft on taxiways that cross share no segment at all. Without a zone
// on the point itself, both are cleared through it.
func TestCrossingTrafficConflictsAtTheIntersectionItShares(t *testing.T) {
	eastbound := contract.Intersection("CYYZ", "flight-a", "WEST", "X", "EAST")
	northbound := contract.Intersection("CYYZ", "flight-b", "SOUTH", "X", "NORTH")
	following := contract.Intersection("CYYZ", "flight-c", "WEST", "X", "EAST")

	assert.Equal(t, eastbound.Key(), northbound.Key(), "one point, whoever is passing through it")
	assert.False(t, eastbound.Compatible(northbound), "their paths cross inside it")
	assert.True(t, eastbound.Compatible(following), "straight through behind somebody is a queue")

	// Arriving from another taxiway and leaving by the same one is a merge:
	// the segment after the join is a queue, and so is the join (#1081).
	turning := contract.Intersection("CYYZ", "flight-d", "NORTH", "X", "EAST")
	assert.True(t, eastbound.Compatible(turning))
	assert.True(t, eastbound.Merges(turning))
	assert.False(t, eastbound.Merges(following), "straight through behind is a queue, not a merge")

	// Arriving the same way and leaving by different exits is a diverge: the
	// one behind reaches the point after the one ahead has turned off.
	diverging := contract.Intersection("CYYZ", "flight-h", "WEST", "X", "NORTH")
	assert.True(t, eastbound.Compatible(diverging), "a queue that splits is still a queue")
	assert.True(t, eastbound.Diverges(diverging))
	assert.False(t, eastbound.Merges(diverging))
	assert.False(t, eastbound.Diverges(following), "straight through behind is a queue, not a diverge")
	assert.False(t, eastbound.Diverges(turning), "a merge is not a diverge")

	// Crossing, or leaving by the way the other came in, is not.
	assert.False(t, eastbound.Compatible(contract.Intersection("CYYZ", "flight-e", "NORTH", "X", "SOUTH")))
	assert.False(t, eastbound.Compatible(contract.Intersection("CYYZ", "flight-f", "EAST", "X", "WEST")))
	assert.False(t, eastbound.Compatible(contract.Intersection("CYYZ", "flight-g", "EAST", "X", "NORTH")))
}

// A merge is an intersection's alone: two segments have no entry to differ in.
func TestOnlyAnIntersectionMerges(t *testing.T) {
	a := contract.Segment("CYYZ", "flight-a", "A1", "A2")
	b := contract.Segment("CYYZ", "flight-b", "A1", "A2")
	assert.False(t, a.Merges(b))
	assert.False(t, a.Diverges(b))
}

func TestPavementAtOneAirportSaysNothingAboutAnother(t *testing.T) {
	here := contract.Segment("CYYZ", "flight-a", "A1", "A2")
	there := contract.Segment("KSFO", "flight-b", "A1", "A2")

	assert.NotEqual(t, here.Key(), there.Key())
	assert.True(t, here.Compatible(there))
	// The field's own name is not spelling-sensitive; the pavement is one key.
	segment := contract.Segment(" cyyz ", "flight-c", "A1", "A2")
	assert.Equal(t, here.Key(), segment.Key())
}

func TestARouteBecomesItsSegmentsAndTheIntersectionsBetweenThem(t *testing.T) {
	until := time.Now().Add(5 * time.Minute)
	zones := contract.ZonesAlong("CYYZ", "flight-a", "taxi to runway 05", until,
		[]string{"GATE12", "X", "Y", "HOLD05"})

	// Three segments, and the two points between them.
	require.Len(t, zones, 5)
	assert.Equal(t, contract.Segment("CYYZ", "flight-a", "GATE12", "X").Place, zones[0].Place)
	assert.Equal(t, contract.Intersection("CYYZ", "flight-a", "GATE12", "X", "Y").Place, zones[1].Place)
	assert.Equal(t, contract.Segment("CYYZ", "flight-a", "X", "Y").Place, zones[2].Place)
	assert.Equal(t, contract.Intersection("CYYZ", "flight-a", "X", "Y", "HOLD05").Place, zones[3].Place)
	assert.Equal(t, contract.Segment("CYYZ", "flight-a", "Y", "HOLD05").Place, zones[4].Place)

	for _, zone := range zones {
		assert.Equal(t, until, zone.Until, "the whole route lapses together")
		assert.Equal(t, "taxi to runway 05", zone.Purpose)
		require.NoError(t, zone.Validate())
	}

	// An aircraft already where it is going takes nothing from anybody.
	assert.Empty(t, contract.ZonesAlong("CYYZ", "flight-a", "taxi", until, []string{"GATE12"}))
	assert.Empty(t, contract.ZonesAlong("CYYZ", "flight-a", "taxi", until, nil))
}

func TestAZoneWithNoExpiryOrNoMovementIsRefused(t *testing.T) {
	valid := contract.Segment("CYYZ", "flight-a", "A1", "A2")
	valid.Until = time.Now().Add(time.Minute)
	require.NoError(t, valid.Validate())

	noExpiry := valid
	noExpiry.Until = time.Time{}
	assert.ErrorContains(t, noExpiry.Validate(), "expiry",
		"a zone nothing can give back is a taxiway that stops working")

	// A zone with no movement would stand beside every other zone on its
	// pavement, which is the opposite of what a conflict zone is for.
	noMovement := valid
	noMovement.Movement = ""
	assert.ErrorContains(t, noMovement.Validate(), "movement")

	noFlight := valid
	noFlight.FlightID = ""
	assert.ErrorContains(t, noFlight.Validate(), "flight")
}

// A refusal says what the pavement is busy with, and a controller holds a
// spelling of a Place it never learned: "hold position, traffic on Bravo". So
// the two ends come back out of the Place, rather than every role learning how
// it is spelled.
func TestASegmentSaysWhichTwoPlacesItRunsBetween(t *testing.T) {
	// Taxiway A, both ways down it.
	forward := contract.Segment("CYYZ", "flight-a", "A", "B")
	back := contract.Segment("CYYZ", "flight-b", "B", "A")

	first, second, paired := forward.Between()
	require.True(t, paired)
	assert.Equal(t, "A", first)
	assert.Equal(t, "B", second)

	// One stretch of pavement, however it is taxied: the ends come back in the
	// order the Place is written in, not the order the aircraft went.
	otherFirst, otherSecond, otherPaired := back.Between()
	assert.True(t, otherPaired)
	assert.Equal(t, []string{first, second}, []string{otherFirst, otherSecond})

	// An intersection is a point, not a way between two, and has no ends to
	// give back. A role reporting one has to say so rather than name a taxiway
	// that is not there.
	node := contract.Intersection("CYYZ", "flight-c", "A", "X", "B")
	first, second, paired = node.Between()
	assert.False(t, paired)
	assert.Empty(t, first)
	assert.Empty(t, second)

	// Neither does a Place that never got paired up.
	broken := contract.SurfaceZone{Facility: "CYYZ", Place: "segment:A"}
	_, _, paired = broken.Between()
	assert.False(t, paired, "a half-written Place is not two places")
}

// Refusing a diverge held DAL1237 at Atlanta on 4 December, taxiing in to F9
// behind an arrival that would turn off into T1 a mile ahead, with "hold
// position, traffic" and nothing in its way. They were a queue on the way in:
// the one behind reaches the intersection only after the one ahead has turned
// off, so neither is given an order, and the order is the one they are already
// in.
//
// A merge is the same pavement read the other way: two taxiways arriving at one
// intersection and leaving by the same one. They join, and the segment after
// the join is a zone of its own that still has to agree on direction.
func TestTrafficThatWasAlreadyAQueueIsNotAnOrderToGive(t *testing.T) {
	north := contract.Intersection("CYYZ", "flight-a", "NORTH", "X", "EAST")
	south := contract.Intersection("CYYZ", "flight-b", "SOUTH", "X", "EAST")
	west := contract.Intersection("CYYZ", "flight-c", "NORTH", "X", "WEST")

	// Different taxiways in, same one out: they merge.
	assert.True(t, north.Merges(south))
	assert.True(t, south.Merges(north), "it is one fact about two zones, not about which is which")
	assert.True(t, north.Compatible(south))

	// Same taxiway in, different ones out: the one ahead turns off and the one
	// behind carries on. Nobody holds.
	assert.True(t, north.Diverges(west))
	assert.True(t, west.Diverges(north))
	assert.True(t, north.Compatible(west), "the DAL1237 case")

	// Same taxiway both ways is a queue, and Compatible says so through the
	// movement rather than through either of them.
	assert.False(t, north.Merges(north))
	assert.False(t, north.Diverges(north))
	assert.True(t, north.Compatible(north))

	// Crossing, or in by one taxiway and out by another the other came from, is
	// neither: two aircraft that have to take it in turns.
	crossing := contract.Intersection("CYYZ", "flight-d", "EAST", "X", "NORTH")
	assert.False(t, north.Merges(crossing))
	assert.False(t, north.Diverges(crossing))
	assert.False(t, north.Compatible(crossing))
}

// A zone with no field named would conflict at every field there is, and a zone
// with no pavement named would conflict on all of one field's. Both are zones
// the console could never give back.
func TestAZoneThatNamesNeitherTheFieldNorThePavementIsRefused(t *testing.T) {
	valid := contract.Segment("CYYZ", "flight-a", "A1", "A2")
	valid.Until = time.Now().Add(time.Minute)
	require.NoError(t, valid.Validate())

	noFacility := valid
	noFacility.Facility = "  "
	assert.ErrorContains(t, noFacility.Validate(), "facility")

	noPlace := valid
	noPlace.Place = ""
	assert.ErrorContains(t, noPlace.Validate(), "place")
}
