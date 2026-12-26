package activation_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// groundSeats is a field with several Ground positions, each on a channel of
// its own, where the shared double keeps one position to a role.
type groundSeats struct {
	stations
	seats []contract.StationView
	// away is a position the aircraft is out of reach of.
	away string
}

func (g *groundSeats) At(context.Context, string) ([]contract.StationView, error) {
	return g.seats, nil
}

func (g *groundSeats) Reaches(_ context.Context, stationID string, channel contract.FrequencyHz, _ contract.AircraftState) (contract.StationView, bool, error) {
	for _, seat := range g.seats {
		if seat.ID == stationID && seat.FrequencyHz == channel && seat.ID != g.away {
			return seat, true, nil
		}
	}
	return contract.StationView{}, false, nil
}

// decidedAt is an outcome one named position of a role committed.
func decidedAt(t *testing.T, station contract.StationView, inputEventID string, out contract.Outcome) event.Delivery {
	t.Helper()
	envelope, err := event.New(inputEventID+":outcome", event.TypeControllerOutcome, flying, atcruntime.OutcomeEvent{
		InputEventID: inputEventID, Role: station.Role, FlightID: "flight-a",
		StationID: station.ID, Facility: station.Facility, StateVersion: 1, Outcome: out,
	})
	require.NoError(t, err)
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

// The pilot calls the second Ground, which approves the pushback, while a
// position report is still with the first. The first answers it with silence,
// and the aircraft stays with the second: it is the one that hears it move.
//
// At O'Hare the first became the owner again and Delta 2570 stood at its gate
// for good, never offered the taxi call.
func TestASilentOutcomeDoesNotTakeAnAircraftFromThePositionThePilotIsTalkingTo(t *testing.T) {
	// The test's flight is tuned to groundChannel.
	seat := func(id string, channel contract.FrequencyHz) contract.StationView {
		return contract.StationView{ID: id, Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: channel}
	}
	left := seat("CYOW_GND", towerChannel)
	silent := contract.Outcome{NoActionReason: "nothing_to_say"}

	for name, tc := range map[string]struct {
		working contract.StationView
		answers contract.StationView
		away    string
		out     contract.Outcome
		has     string
	}{
		"silent": {
			working: seat("CYOW_GND_2", groundChannel), answers: left, out: silent, has: "CYOW_GND_2"},
		"silent, setting its own reminder again": {
			working: seat("CYOW_GND_2", groundChannel), answers: left, has: "CYOW_GND_2",
			out: contract.Outcome{Timers: []contract.TimerChange{{ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: flying}}}},
		"taken without a word": {
			working: seat("CYOW_GND_2", groundChannel), answers: left, has: "CYOW_GND",
			out: contract.Outcome{NoActionReason: "expected", Events: []contract.DomainEvent{{Kind: "ground.coordination_received", Payload: []byte(`{}`)}}}},
		"a handoff accepted": {
			working: seat("CYOW_GND_2", groundChannel), answers: left, has: "CYOW_GND",
			out: contract.Outcome{Coordination: []contract.CoordinationEffect{{
				Kind: contract.CoordinationHandoffAccepted, From: contract.RoleGround, To: contract.RoleTower}}}},
		"spoken": {
			working: seat("CYOW_GND_2", groundChannel), answers: left, has: "CYOW_GND",
			out: contract.Outcome{Transmission: &contract.Transmission{
				ID: "tx", Role: contract.RoleGround, StationID: left.ID, FrequencyHz: towerChannel, Text: "hold position"}}},
		"silent, and the pilot is talking to neither": {
			working: seat("CYOW_GND_2", departureChannel), answers: left, out: silent, has: "CYOW_GND"},
		"silent, on a channel both work": {
			working: seat("CYOW_GND_2", groundChannel), answers: seat("CYOW_GND", groundChannel), out: silent, has: "CYOW_GND"},
		"silent, and the aircraft is out of the other's reach": {
			working: seat("CYOW_GND_2", groundChannel), answers: left, away: "CYOW_GND_2", out: silent, has: "CYOW_GND"},
	} {
		t.Run(name, func(t *testing.T) {
			worker, _, _, noted := consoleWithStations(t, &groundSeats{
				seats: []contract.StationView{tc.working, tc.answers}, away: tc.away,
			})
			require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleGround, "CYOW", tc.working.ID))

			require.NoError(t, worker.Outcome(t.Context(), "controller-outcome-ground",
				decidedAt(t, tc.answers, "flight-a:world:1", tc.out)))

			has, _, err := noted.Station(t.Context(), "flight-a", contract.RoleGround)
			require.NoError(t, err)
			assert.Equal(t, tc.has, has)
		})
	}
}

// The next report goes to the position that kept the aircraft.
func TestTheNextReportGoesToThePositionThatKeptTheAircraft(t *testing.T) {
	left := contract.StationView{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: towerChannel}
	working := contract.StationView{ID: "CYOW_GND_2", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel}
	worker, out, _, _ := consoleWithStations(t, &groundSeats{seats: []contract.StationView{left, working}})
	silent := contract.Outcome{NoActionReason: "nothing_to_say"}
	for _, delivery := range []event.Delivery{
		decidedAt(t, left, "flight-a:world:1", silent),
		decidedAt(t, working, "turn-1", contract.Outcome{Transmission: &contract.Transmission{
			ID: "turn-1:tx", Role: contract.RoleGround, StationID: working.ID, FrequencyHz: groundChannel, Text: "push back approved"}}),
		decidedAt(t, left, "flight-a:world:2", silent),
	} {
		require.NoError(t, worker.Outcome(t.Context(), "controller-outcome-ground", delivery))
	}

	require.NoError(t, worker.Reported(t.Context(), telemetry(flying)))

	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 1)
	assert.Equal(t, working.ID, inputs[0].Station.ID)
}

// The first position to answer for a flight is recorded even when it did
// nothing, and a role stays interested when its position does not change.
func TestASilentOutcomeStillKeepsTheRoleInterested(t *testing.T) {
	left := contract.StationView{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: towerChannel}
	worker, _, _, noted := consoleWithStations(t, &groundSeats{seats: []contract.StationView{left}})

	require.NoError(t, worker.Outcome(t.Context(), "controller-outcome-ground",
		decidedAt(t, left, "flight-a:world:1", contract.Outcome{NoActionReason: "nothing_to_say"})))

	has, _, err := noted.Station(t.Context(), "flight-a", contract.RoleGround)
	require.NoError(t, err)
	assert.Equal(t, left.ID, has)
	roles, err := noted.Roles(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.Equal(t, []contract.Role{contract.RoleGround}, roles)
}

// A centre the pilot is still on keeps its aircraft over the boundary, though
// the centre whose sky it is has answered a report with silence.
func TestASilentCentreDoesNotTakeAnAircraftStillOnAnothersChannel(t *testing.T) {
	west := contract.StationView{ID: "CZUL_WEST_CTR", Facility: "CZUL", Role: contract.RoleCenter, FrequencyHz: groundChannel}
	east := contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Role: contract.RoleCenter, FrequencyHz: centreChannel}
	worker, _, _, noted := consoleWithStations(t, &namedCentres{
		airspace: east, owned: true, covering: []contract.StationView{east},
		byID: map[string]contract.StationView{west.ID: west, east.ID: east},
	})
	require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleCenter, west.Facility, west.ID))

	require.NoError(t, worker.Outcome(t.Context(), "controller-outcome-center",
		decidedAt(t, east, "flight-a:world:1", contract.Outcome{NoActionReason: "nothing_to_say"})))

	has, _, err := noted.Station(t.Context(), "flight-a", contract.RoleCenter)
	require.NoError(t, err)
	assert.Equal(t, west.ID, has)
}

var _ activation.Stations = (*groundSeats)(nil)
