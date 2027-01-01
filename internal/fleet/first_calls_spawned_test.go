package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// spawnedHeavy is a departure of West too wide for any gate but the fourth, which
// takes nothing smaller.
func spawnedHeavy(id int64, takeoff time.Duration) worldFlight {
	f := spawnedDeparture(id, takeoff)
	f.ICAOType = "B77W"
	return f
}

// callsAt is when the pilot of a timetable flight makes its first call.
func (r *spawnedRig) callsAt(t *testing.T, id int64) time.Time {
	t.Helper()
	flightID := r.flying(id)
	require.NotEmpty(t, flightID, "flight %d is flown", id)
	mind, found := r.pilots.Snapshot(flightID)
	require.True(t, found)
	return mind.ReadyAt
}

// spacedFrom asserts calls at overdueGap from each other, the first at a moment.
func spacedFrom(t *testing.T, first time.Time, calls ...time.Time) {
	t.Helper()
	for i, at := range calls {
		assert.WithinDuration(t, first.Add(time.Duration(i)*overdueGap), at, 5*time.Second, "call %d", i+1)
	}
}

// A pilot who loads in finds the departures of the next 50 minutes at their
// gates. The ones already past their time to call do it one at a time, the
// earliest take-off first, and the one that is not overdue at its own time.
func TestTheOverdueDeparturesOfAFieldCallOneAtATime(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+20*time.Minute), spawnedDeparture(2, spawnedNoon+8*time.Minute),
		spawnedDeparture(3, spawnedNoon+14*time.Minute), spawnedHeavy(4, spawnedNoon+28*time.Minute))
	r.pilotAt(worldWest, true, 0)
	now := time.Now()
	require.NoError(t, r.tick(t.Context()))
	spacedFrom(t, now, r.callsAt(t, 2), r.callsAt(t, 3), r.callsAt(t, 1))
	assert.WithinDuration(t, now.Add(3*time.Minute), r.callsAt(t, 4), 5*time.Second, "its own time, whoever else calls then")

	held, isHeld := r.heldBy(t, r.standOf[r.flying(1)][1])
	require.True(t, isHeld)
	assert.WithinDuration(t, r.callsAt(t, 1).Add(callBefore+standHeldAfterOffBlock), held.Until, 5*time.Second,
		"its gate is held for as long as it waits to call")
}

// One that turns up overdue on a later tick calls after the ones before it, and
// another field's calls are on another frequency.
func TestALaterOverdueDepartureWaitsItsTurn(t *testing.T) {
	s := &spawner{}
	s.reset()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	s.shift = 12*time.Hour - timeOfNoon(now)
	takeoff := 12*time.Hour + 10*time.Minute
	for i := range 3 {
		at, overdue := s.firstCall("WEST", takeoff, now)
		require.True(t, overdue)
		assert.Equal(t, now.Add(time.Duration(i)*overdueGap), at)
		s.overdue[fmt.Sprint(i)] = overdueCall{field: "WEST", at: at}
	}
	at, _ := s.firstCall("EAST", takeoff, now)
	assert.Equal(t, now, at)
	at, overdue := s.firstCall("WEST", 12*time.Hour+30*time.Minute, now)
	assert.Equal(t, now.Add(5*time.Minute), at)
	assert.False(t, overdue)

	// Three of the four calls are made, and one of them too long ago to matter.
	later := now.Add(overdueGap + time.Minute)
	s.forgetOldCalls(later)
	assert.Len(t, s.overdue, 2)
	at, _ = s.firstCall("WEST", takeoff, later)
	assert.Equal(t, now.Add(3*overdueGap), at)
}

func timeOfNoon(now time.Time) time.Duration {
	return time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute
}

// wantsClearance is a Delivery menu that expects the call for a clearance.
func wantsClearance() panel.PilotMenu {
	return panel.PilotMenu{FrequencyHz: 121_300_000, Role: contract.RoleDelivery, Station: "WEST_DEL", Revision: 1,
		Items: []panel.PilotMenuItem{{Key: "clearance_ifr", Label: "Clearance", Sentence: "request IFR clearance", Expected: true}}}
}

// showMenu offers every aircraft aboard its clearance, a minute ago, so a pilot
// whose time has come calls at once.
func (r *spawnedRig) showMenu(t *testing.T) {
	t.Helper()
	for _, id := range r.cockpit.Aboard() {
		mind, _ := r.pilots.Snapshot(id)
		shown := time.Now().Add(-time.Minute)
		mind.Seats = map[contract.FrequencyHz]map[string]aipilot.SeatMenu{121_300_000: {"WEST_DEL": {
			Menu: wantsClearance(), ShownAt: shown, Seen: time.Now()}}}
		r.pilots.Resume(id, mind)
	}
}

// firstCalls is the calls made on a console's stream so far, by flight ID.
func firstCalls(t *testing.T, streams *redisstore.Streams) []string {
	t.Helper()
	require.NoError(t, streams.EnsureGroup(t.Context(), gateway.PanelStream, "test"))
	deliveries, err := streams.ReadNew(t.Context(), gateway.PanelStream, "test", "t", 32, 50*time.Millisecond)
	require.NoError(t, err)
	var out []string
	for _, d := range deliveries {
		out = append(out, d.Event.FlightID)
	}
	return out
}

func press(c aConsole, d time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	_ = c.pilots.Run(ctx)
}

// spawnedOnNext is the rig's timetable on another console of the same Redis.
func (r *spawnedRig) spawnedOnNext(t *testing.T, name string) aConsole {
	t.Helper()
	next, _ := newFlownConsole(t, r.prefix, name)
	spawning := *r.spawner
	spawning.cockpit, spawning.pilots, spawning.fleet = next.cockpit, next.pilots, next.fleet
	spawning.console, spawning.roster = name, next.holder.roster
	spawning.reset()
	next.holder.spawner = &spawning
	next.holder.spawned = time.Now().Add(time.Hour) // adopting only
	return next
}

// The console that takes the fleet over keeps every call where it was: the pilot
// that had called does not call again, and the others wait for their turns.
func TestAHandoverRepeatsNoFirstCall(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+8*time.Minute),
		spawnedDeparture(2, spawnedNoon+14*time.Minute), spawnedDeparture(3, spawnedNoon+20*time.Minute))
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	first := r.flying(1)
	r.showMenu(t)
	press(r.console, 700*time.Millisecond)
	require.Equal(t, []string{first}, firstCalls(t, r.console.streams))
	second, third := r.callsAt(t, 2), r.callsAt(t, 3)
	r.console.holder.handOver(t.Context(), aipilot.ReasonConsoleStopping)

	next := r.spawnedOnNext(t, "console-b")
	next.holder.tick(t.Context())
	require.Len(t, next.cockpit.Aboard(), 3)
	press(next, 700*time.Millisecond)
	assert.Empty(t, firstCalls(t, next.streams))
	r.spawner, r.console = next.holder.spawner, next
	assert.WithinDuration(t, second, r.callsAt(t, 2), 0)
	assert.WithinDuration(t, third, r.callsAt(t, 3), 0)
	at, overdue := r.firstCall("WEST", spawnedNoon+15*time.Minute, time.Now())
	assert.True(t, overdue)
	assert.WithinDuration(t, third.Add(overdueGap), at, time.Millisecond, "the next one waits behind them")
}

// A console that died leaves calls whose time passes before anybody flies its
// aircraft again. They are not all made at that moment.
func TestTheCallsMissedWhileNobodyFlewAreSpreadOut(t *testing.T) {
	t.Parallel()
	r := spawnedOver(t, spawnedNoon, spawnedDeparture(1, spawnedNoon+40*time.Minute), spawnedDeparture(2, spawnedNoon+35*time.Minute),
		spawnedDeparture(3, spawnedNoon+30*time.Minute), spawnedHeavy(4, spawnedNoon+45*time.Minute))
	r.pilotAt(worldWest, true, 0)
	require.NoError(t, r.tick(t.Context()))
	r.showMenu(t)
	died := time.Now().Add(-4 * time.Minute)
	// 3 had called before it died; the times of 2 and 1 passed after; 4 is still to come.
	ids := []string{r.flying(3), r.flying(2), r.flying(1), r.flying(4)}
	for i, at := range []time.Time{died.Add(-time.Minute), died.Add(time.Minute), died.Add(2 * time.Minute), time.Now().Add(10 * time.Minute)} {
		r.pilots.ReadyAt(ids[i], at)
	}
	saved := map[string][]byte{}
	for _, id := range ids {
		_, body, ok := r.console.holder.keep(r.roster.aircraft()[id])
		require.True(t, ok)
		saved[id] = body
	}
	r.console.holder.handOver(t.Context(), aipilot.ReasonConsoleStopping)
	next := r.spawnedOnNext(t, "console-b")
	for id, body := range saved {
		var k kept
		require.NoError(t, json.Unmarshal(body, &k))
		if id == ids[0] {
			menu := wantsClearance()
			k.Mind.Mind.Menu = &menu
			k.Mind.Mind = k.Mind.Mind.Pressing(aipilot.Action{Kind: aipilot.Press, Item: menu.Items[0]})
			k.Mind.Mind.PressedAt = time.Now()
		}
		body, err := json.Marshal(k)
		require.NoError(t, err)
		written, err := next.holder.store.Save(t.Context(), id, 1, body, nil, died)
		require.NoError(t, err)
		require.True(t, written)
	}

	now := time.Now()
	next.holder.tick(t.Context())
	require.Len(t, next.cockpit.Aboard(), 4)
	r.spawner, r.console = next.holder.spawner, next
	spacedFrom(t, now, r.callsAt(t, 2), r.callsAt(t, 1))
	assert.WithinDuration(t, now.Add(10*time.Minute), r.callsAt(t, 4), 5*time.Second)
	press(next, 700*time.Millisecond)
	assert.Equal(t, ids[1:2], slices.Compact(firstCalls(t, next.streams)), "one call, by the first whose time had passed")
}
