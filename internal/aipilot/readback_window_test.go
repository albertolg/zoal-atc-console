package aipilot_test

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// told is a pilot on Ground that has just heard one instruction, with the
// channel kept for its readback as the console keeps it.
type told struct {
	t         *testing.T
	streams   *redisstore.Streams
	occupancy *redisstore.OccupancyStore
	cockpit   *aipilot.Cockpit
	pilots    *aipilot.Pilots
	menus     int
}

const heardGeneration = 7

func pilotTold(t *testing.T) *told {
	t.Helper()
	shared, own, streams := openConsole(t)
	r := &told{t: t, streams: streams, occupancy: redisstore.NewOccupancyStore(shared)}
	var err error
	r.pilots, r.cockpit, err = aipilot.NewPilots(own, streams,
		aipilot.CockpitConfig{Consumer: "console-a", Sleep: func(context.Context, time.Duration) error { return nil }},
		aipilot.PilotsConfig{Occupancy: r.occupancy}, nil)
	require.NoError(t, err)
	require.NoError(t, r.cockpit.Board(t.Context(), aircraft, onStand(121.9)))
	t.Cleanup(func() { _ = r.cockpit.Leave(context.Background(), aircraft.FlightID, "test") })

	r.hears(heardGeneration)
	require.NoError(t, r.occupancy.Occupy(t.Context(), 121900000, frequency.Site{},
		frequency.ReadbackHolder(aircraft.FlightID), time.Now().Add(time.Minute)))
	return r
}

func (r *told) hears(generation uint64) {
	r.t.Helper()
	envelope, err := gateway.NewInstructionEnvelope("tx-"+strconv.FormatUint(generation, 10), time.Now(), aircraft.FlightID, 0,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: generation, FrequencyHz: 121900000,
			Text: "Air Canada four fifty one, contact Tower one one eight point eight."}, nil)
	require.NoError(r.t, err)
	r.send(envelope)
	id := strconv.FormatUint(generation, 10)
	require.Eventually(r.t, func() bool {
		mind, found := r.pilots.Snapshot(aircraft.FlightID)
		return found && mind.HeardID == aircraft.FlightID+":"+id
	}, 3*time.Second, 5*time.Millisecond)
}

// shown is a position's menu reaching the cockpit as the carrier sends it, and
// acted on: the cockpit takes one frame at a time, so once a menu sent after it
// is held the first has been dealt with.
func (r *told) shown(role contract.Role, heard uint64, items ...panel.PilotMenuItem) {
	r.t.Helper()
	r.menu(121900000, role, heard, items...)
	r.menu(118800000, contract.RoleTower, 0)
	require.Eventually(r.t, func() bool {
		mind, found := r.pilots.Snapshot(aircraft.FlightID)
		return found && mind.Seats[118800000]["CYOW_tower"].Menu.Revision == uint64(r.menus)
	}, 3*time.Second, 5*time.Millisecond)
}

func (r *told) menu(channel contract.FrequencyHz, role contract.Role, heard uint64, items ...panel.PilotMenuItem) {
	r.t.Helper()
	r.menus++
	body, err := json.Marshal(panel.PilotMenu{FrequencyHz: channel, Role: role, Station: "CYOW_" + string(role),
		Revision: uint64(r.menus), Items: items})
	require.NoError(r.t, err)
	envelope, err := gateway.NewMenuEnvelope("menu-"+strconv.Itoa(r.menus), time.Now(), aircraft.FlightID,
		wire.NewGUIEvent(panel.MenuEvent, body), heard)
	require.NoError(r.t, err)
	r.send(envelope)
}

func (r *told) send(envelope event.Envelope) {
	r.t.Helper()
	_, err := r.streams.Publish(r.t.Context(), gateway.EgressStream(aircraft.FlightID), envelope)
	require.NoError(r.t, err)
}

// kept is whether the channel is still held for the readback.
func (r *told) kept() bool {
	r.t.Helper()
	now := time.Now()
	quiet, err := r.occupancy.QuietFrom(r.t.Context(), 121900000, frequency.Site{}, now)
	require.NoError(r.t, err)
	return quiet.After(now)
}

// Ground's "contact Tower" at Chicago kept the channel silent for six seconds
// for a readback its menu never offered. The pilot gives the silence back when
// it is shown it has nothing to say, and not before.
func TestAPilotWithNothingToReadBackGivesTheChannelBack(t *testing.T) {
	calls := panel.PilotMenuItem{Key: "radio_check", Label: "Radio check"}
	readback := panel.PilotMenuItem{Key: "readback:tx-7", Label: "Read back", Sentence: "taxi via alpha", Readback: true}
	for name, tc := range map[string]struct {
		then func(r *told)
		kept bool
	}{
		"the menu after it offers no readback": {func(r *told) {
			r.shown(contract.RoleGround, heardGeneration, calls)
		}, false},
		"the menu after it offers one": {func(r *told) {
			r.shown(contract.RoleGround, heardGeneration, readback, calls)
		}, true},
		"no menu comes": {func(*told) {}, true},
		"a menu decided before it was heard": {func(r *told) {
			r.shown(contract.RoleGround, 0, calls)
		}, true},
		"the menu after an earlier transmission comes late": {func(r *told) {
			r.shown(contract.RoleGround, heardGeneration-1, calls)
		}, true},
		"another position on the channel is owed one": {func(r *told) {
			r.shown(contract.RoleDelivery, 0, readback)
			r.shown(contract.RoleGround, heardGeneration, calls)
		}, true},
		"the aircraft leaves": {func(r *told) {
			require.NoError(t, r.cockpit.Leave(t.Context(), aircraft.FlightID, "parked"))
		}, false},
		"another console takes the aircraft on": {func(r *told) {
			require.NoError(t, r.cockpit.Drop(t.Context(), aircraft.FlightID, "handover"))
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := pilotTold(t)
			require.True(t, r.kept())
			tc.then(r)
			if tc.kept {
				assert.True(t, r.kept(), "given back while a readback may still come")
				return
			}
			assert.Eventually(t, func() bool { return !r.kept() }, time.Second, 5*time.Millisecond,
				"kept silent for a readback nobody will make")
		})
	}
}
