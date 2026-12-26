package runwayinuse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// day is a field, the traffic at it and the clock, moved on by hand.
type day struct {
	t         *testing.T
	fields    *Fields
	decisions *memoryDecisions
	now       time.Time
	tracks    map[string]surveillance.Track
	looks     int
	lateBy    time.Duration
	fail      error
}

func (d *day) Picture(context.Context, string) (surveillance.Picture, bool, error) {
	d.looks++
	picture := surveillance.Picture{ObservedAt: d.now.Add(-d.lateBy)}
	for _, track := range d.tracks {
		picture.Tracks = append(picture.Tracks, track)
	}
	return picture, true, d.fail
}

// west is O'Hare landing west on 27R, 27C and 28C, with the wind for it.
func west(t *testing.T, change func(*navdata.Airport)) *day {
	t.Helper()
	airport := ohare()
	airport.Flows = airport.Flows[:1]
	if change != nil {
		change(airport)
	}
	d := &day{t: t, decisions: &memoryDecisions{}, tracks: map[string]surveillance.Track{},
		now: time.Date(2026, 12, 25, 17, 0, 0, 0, time.UTC)}
	d.fields = fields(t, reporting(0, 270, 12), d.decisions,
		Config{Pictures: d, Now: func() time.Time { return d.now }}, airport)
	return d
}

// put is an aircraft so far along 27C from its threshold and so far right of its
// centreline, in metres. A negative distance is out on the final.
func (d *day) put(id string, along, right, kts, track float64, ground bool) {
	threshold := geo.At(41.9882, -87.8880)
	at := threshold.Destination(270, along/metersPerNM)
	at = at.Destination(0, right/metersPerNM)
	d.tracks[id] = surveillance.Track{LastSeen: d.now, Track: contract.Track{ID: "participant:" + id, FlightID: id,
		Class: contract.TrackParticipant, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
		OnGround: ground, GroundspeedKts: kts, GroundTrackDeg: track, Motion: contract.MotionOf(kts)}}
}

// given is the runway an arrival is given now.
func (d *day) given(id string) string {
	d.t.Helper()
	inUse, found, err := d.fields.InUse(d.t.Context(), "KORD", contract.RunwayQuery{Operation: contract.RunwayArrival, FlightID: id})
	require.NoError(d.t, err)
	require.True(d.t, found)
	// Every console reads the decision from Redis.
	body, err := json.Marshal(d.decisions.decision)
	require.NoError(d.t, err)
	d.decisions.decision = Decision{}
	require.NoError(d.t, json.Unmarshal(body, &d.decisions.decision))
	return inUse.Runway
}

// pass moves the clock on, with somebody asking and everybody reporting.
func (d *day) pass(long time.Duration) {
	d.t.Helper()
	for end := d.now.Add(long); d.now.Before(end); {
		d.now = d.now.Add(5 * time.Second)
		for id, track := range d.tracks {
			track.LastSeen = d.now
			d.tracks[id] = track
		}
		d.given("somebody")
	}
}

// land has an aircraft land on 27C and stop at the edge of it, as UAL2465 did.
func (d *day) land(id string) {
	d.t.Helper()
	d.put(id, 900, 0, 120, 270, true)
	d.pass(10 * time.Second)
	d.put(id, 1430, -30, 0, 254, true)
}

// for27C is flights the field gives 27C while it is clear.
func (d *day) for27C(many int) []string {
	d.t.Helper()
	var ids []string
	for i := 0; len(ids) < many; i++ {
		if id := fmt.Sprintf("arrival-%d", i); d.given(id) == "27C" {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestARunwayAnAircraftHasStoppedOnIsGivenToNoNewArrival(t *testing.T) {
	d := west(t, nil)
	arrivals := d.for27C(20)
	others := map[string]string{}
	for i := range 40 {
		id := fmt.Sprintf("other-%d", i)
		if runway := d.given(id); runway != "27C" {
			others[id] = runway
		}
	}
	d.land("stuck")
	d.pass(blockedAfter - 15*time.Second)
	assert.Equal(t, "27C", d.given(arrivals[0]), "it may be about to leave")

	d.pass(30 * time.Second)
	spread := map[string]int{}
	for _, id := range arrivals {
		spread[d.given(id)]++
	}
	assert.Zero(t, spread["27C"])
	assert.Len(t, spread, 2, "the other two runways: %v", spread)
	for id, runway := range others {
		assert.Equal(t, runway, d.given(id), "an arrival to another runway keeps it")
	}

	field, _, err := d.fields.InUse(t.Context(), "KORD", contract.RunwayQuery{Operation: contract.RunwayArrival, FlightID: arrivals[0]})
	require.NoError(t, err)
	assert.Contains(t, field.Reason, "an aircraft had stopped on 27C")
	assert.Contains(t, field.Arrivals, "27C", "Approach holds the parallels' levels apart by these, and some still fly to 27C")
}

// None of these is a blocked runway, however long it goes on.
func TestARunwayInOrdinaryUseIsNotBlocked(t *testing.T) {
	for name, use := range map[string]func(*day){
		"lined up and waiting": func(d *day) {
			d.put("x", 60, 0, 12, 270, true)
			d.pass(20 * time.Second)
			d.put("x", 60, 0, 0, 270, true)
			d.pass(8 * time.Minute)
		},
		"lined up at an intersection": func(d *day) {
			d.put("x", 1200, 0, 0, 270, true)
			d.pass(8 * time.Minute)
		},
		"stopped while crossing": func(d *day) {
			d.put("x", 1200, 0, 15, 0, true)
			d.pass(10 * time.Second)
			d.put("x", 1200, 10, 0, 0, true)
			d.pass(4 * time.Minute)
		},
		"rolling out and slow to leave": func(d *day) {
			d.put("x", 900, 0, 120, 270, true)
			d.pass(10 * time.Second)
			d.put("x", 1700, 0, 0, 270, true)
			d.pass(blockedAfter - 20*time.Second)
			d.put("x", 1700, 80, 5, 0, true)
			d.pass(time.Minute)
		},
		"landed and holding clear of it": func(d *day) {
			d.put("x", 900, 0, 120, 270, true)
			d.pass(10 * time.Second)
			d.put("x", 1430, -56, 0, 242, true)
			d.pass(8 * time.Minute)
		},
		"one landing after another": func(d *day) {
			for i := range 6 {
				id := fmt.Sprintf("x%d", i)
				d.put(id, 900, 0, 120, 270, true)
				d.pass(10 * time.Second)
				d.put(id, 1700, 0, 0, 270, true)
				d.pass(40 * time.Second)
				delete(d.tracks, id)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := west(t, nil)
			arrival := d.for27C(1)[0]
			use(d)
			assert.Equal(t, "27C", d.given(arrival))
			assert.Empty(t, d.decisions.decision.Pavement.Blocked)
		})
	}
}

// An arrival turned in keeps the runway until it has gone around; one on its
// downwind, or not yet here, is given another.
func TestOnlyAnArrivalTurnedInKeepsTheBlockedRunway(t *testing.T) {
	d := west(t, nil)
	ids := d.for27C(4)
	final, base, downwind, enroute := ids[0], ids[1], ids[2], ids[3]
	d.land("stuck")
	d.put(final, -8*metersPerNM, 0, 140, 270, false)
	d.put(base, -16*metersPerNM, 4*metersPerNM, 180, 180, false)
	d.put(downwind, -4*metersPerNM, 4*metersPerNM, 210, 90, false)
	d.pass(blockedAfter + 15*time.Second)

	assert.Equal(t, "27C", d.given(final))
	assert.Equal(t, "27C", d.given(base))
	assert.NotEqual(t, "27C", d.given(downwind))
	assert.NotEqual(t, "27C", d.given(enroute))

	d.put(final, 1500, 0, 160, 270, false)
	d.pass(15 * time.Second)
	assert.NotEqual(t, "27C", d.given(final), "it went around, and would only go around again")
	d.put(final, -10*metersPerNM, 0, 160, 270, false)
	d.pass(15 * time.Second)
	assert.NotEqual(t, "27C", d.given(final), "back on a final beside it")
	assert.Equal(t, "27C", d.given(base))
}

// When the runway is clear, new arrivals get it at once, and one already given
// another is not moved back.
func TestAClearRunwayIsGivenAgainAndNobodyIsMovedBack(t *testing.T) {
	d := west(t, nil)
	ids := d.for27C(2)
	here, later := ids[0], ids[1]
	d.land("stuck")
	d.put(here, -30*metersPerNM, 4*metersPerNM, 210, 270, false)
	d.pass(blockedAfter + 15*time.Second)
	other := d.given(here)
	require.NotEqual(t, "27C", other)

	d.put("stuck", 1440, -35, 6, 254, true)
	d.pass(30 * time.Second)
	assert.NotEqual(t, "27C", d.given(later), "moving, and still on it")

	d.put("stuck", 1500, -90, 12, 254, true)
	d.pass(15 * time.Second)
	assert.Equal(t, "27C", d.given(later))
	assert.Equal(t, other, d.given(here))

	// Blocked again while it is on the final beside, it is not taken for one of
	// 27C's own.
	d.put(here, -12*metersPerNM, 1000, 160, 270, false)
	d.land("another")
	d.pass(blockedAfter + 15*time.Second)
	assert.Equal(t, other, d.given(here))
	delete(d.tracks, "another")
	d.pass(15 * time.Second)

	d.put(here, 1000, 1000, 40, 270, true)
	d.pass(15 * time.Second)
	assert.Empty(t, d.decisions.decision.Pavement.Blocked, "nothing left to remember")
}

// A field with nowhere else to land its arrivals goes on as it was.
func TestABlockedRunwayStandsWhereThereIsNoOther(t *testing.T) {
	lands := []string{"arrivals"}
	for name, uses := range map[string][]navdata.FlowRule{
		"the only one": {{Runway: "27C", Operations: lands}},
		"the other is not for its class": {{Runway: "27C", Operations: lands},
			{Runway: "28C", Operations: lands, Classes: []string{"props"}}},
		"the other is departed from": {{Runway: "27C", Operations: lands},
			{Runway: "28C", Operations: []string{"departures"}}},
	} {
		t.Run(name, func(t *testing.T) {
			d := west(t, func(airport *navdata.Airport) { airport.Flows[0].Runways = uses })
			d.fields.config.Classes = func(context.Context, string) string { return "jets" }
			d.land("stuck")
			d.pass(blockedAfter + 15*time.Second)
			require.Len(t, d.decisions.decision.Pavement.Blocked, 1)
			inUse, found, err := d.fields.InUse(t.Context(), "KORD", contract.RunwayQuery{
				Operation: contract.RunwayArrival, FlightID: "jet", AircraftType: "B738"})
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, "27C", inUse.Runway)
			assert.NotContains(t, inUse.Reason, "stopped")
		})
	}
}

// A runway the flight planned is not given while it is blocked.
func TestAPlannedRunwayThatIsBlockedIsNotGiven(t *testing.T) {
	d := west(t, nil)
	d.land("stuck")
	d.pass(blockedAfter + 15*time.Second)
	inUse, _, err := d.fields.InUse(t.Context(), "KORD", contract.RunwayQuery{
		Operation: contract.RunwayArrival, FlightID: "planned", Runway: "27C"})
	require.NoError(t, err)
	assert.NotEqual(t, "27C", inUse.Runway)
}

// The aircraft is still there when the field turns round.
func TestABlockedRunwayStaysBlockedWhenTheFieldTurns(t *testing.T) {
	before := Decision{Choice: Choice{Ident: "25"}, BasedOn: windAt(0, 250, 10).ObservedAt,
		Pavement: Pavement{Blocked: []Blocked{{Runway: "07/25"}}}}
	turned, _, change := settle(t, before, true, windAt(30, 70, 12))
	require.NotNil(t, change)
	assert.Equal(t, before.Pavement, turned.Pavement)
}

// However many ask, the picture is read once in lookEvery, and one that is late or
// unreadable changes nothing.
func TestTheRunwaysAreLookedAtNowAndThen(t *testing.T) {
	d := west(t, nil)
	for range 50 {
		d.given("somebody")
	}
	assert.Equal(t, 1, d.looks)

	arrival := d.for27C(1)[0]
	d.land("stuck")
	d.pass(time.Minute)
	d.lateBy = 2 * pictureFor
	d.pass(blockedAfter)
	assert.Equal(t, "27C", d.given(arrival), "a picture of some time ago")
	d.lateBy, d.fail = 0, errors.New("no picture")
	d.pass(15 * time.Second)
	assert.Equal(t, "27C", d.given(arrival))
	d.fail = nil
	d.pass(15 * time.Second)
	assert.NotEqual(t, "27C", d.given(arrival))
}

// An aircraft that has stopped reporting is where it was, and nobody can say it is
// still standing there.
func TestAnAircraftGoneQuietDoesNotBlockARunway(t *testing.T) {
	d := west(t, nil)
	arrival := d.for27C(1)[0]
	d.put("quiet", 900, 0, 120, 270, true)
	d.pass(10 * time.Second)
	quiet := d.tracks["quiet"]
	quiet.GroundspeedKts, quiet.Motion = 0, contract.MotionStopped
	for range 60 {
		d.now = d.now.Add(5 * time.Second)
		d.tracks["quiet"] = quiet
		d.given("somebody")
	}
	assert.Equal(t, "27C", d.given(arrival))
}
