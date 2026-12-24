package activation_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

func sessionEnded(id, reason string) event.Delivery {
	ended := flight.SessionEnded{FlightID: "flight-a", Reason: reason, At: flying}
	envelope, _ := event.New(id, event.TypeFlightSessionEnded, flying, ended)
	envelope.FlightID = "flight-a"
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

// The pilot has said the journey is over, and every role that has been working
// them has to hear it. Which roles those are is a question this package already
// answers for an aircraft that moved.
func TestAnEndedSessionReachesEveryControllerWorkingTheFlight(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleTower, "", ""))

	require.NoError(t, worker.Ended(context.Background(), sessionEnded("ended-1", "pilot_ended")))

	for _, role := range []contract.Role{contract.RoleGround, contract.RoleTower} {
		inputs := out.inputs(t, role)
		require.Len(t, inputs, 1, "role %s", role)
		assert.Equal(t, contract.InputWorldChanged, inputs[0].Kind)
		require.NotNil(t, inputs[0].WorldEvent)
		assert.Equal(t, contract.WorldSessionEnded, inputs[0].WorldEvent.Kind)
		assert.Equal(t, "pilot_ended", inputs[0].WorldEvent.Detail,
			"how the console came to know is worth carrying, even though nothing decides on it")
		assert.NoError(t, inputs[0].Validate())
	}
	require.Len(t, out.inputs(t, contract.RoleCenter), 1,
		"every role hears it: the record of who worked the flight can expire while their state does not")
}

// The interest record lingers two hours; a controller's state about the flight
// does not expire. Out of Incheon the pilot pressed "new flight" three hours
// after the last one, nobody was named, and Delivery kept the old clearance
// and silently dropped the readback of the new one.
func TestAnEndedSessionReachesControllersTheRecordHasForgotten(t *testing.T) {
	worker, out, _, _ := console(t)

	require.NoError(t, worker.Ended(context.Background(), sessionEnded("ended-1", "pilot_ended")))

	for _, role := range contract.Roles {
		inputs := out.inputs(t, role)
		require.Len(t, inputs, 1, "role %s", role)
		assert.Equal(t, contract.WorldSessionEnded, inputs[0].WorldEvent.Kind)
	}
}

// An ended session is not an aircraft that moved, and a controller must be able
// to tell the two apart without guessing from anything else in the input.
func TestAnEndedSessionIsNotAPositionReport(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))

	require.NoError(t, worker.Reported(context.Background(), telemetry(flying)))
	require.NoError(t, worker.Ended(context.Background(), sessionEnded("ended-1", "pilot_ended")))

	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 2)
	assert.Equal(t, contract.WorldPositionReport, inputs[0].WorldEvent.Kind)
	assert.Equal(t, contract.WorldSessionEnded, inputs[1].WorldEvent.Kind)
}

// Two consoles carrying the same ended session produce one input per role. The
// id is the fact's own rather than either console's, which is what the runtime
// deduplicates on.
func TestTwoConsolesCarryingOneEndedSessionAgreeOnTheEventID(t *testing.T) {
	first, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))
	require.NoError(t, first.Ended(context.Background(), sessionEnded("ended-1", "pilot_ended")))

	second, other, _, alsoNoted := console(t)
	require.NoError(t, alsoNoted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))
	require.NoError(t, second.Ended(context.Background(), sessionEnded("ended-1", "pilot_ended")))

	mine := out.inputs(t, contract.RoleGround)
	theirs := other.inputs(t, contract.RoleGround)
	require.Len(t, mine, 1)
	require.Len(t, theirs, 1)
	assert.Equal(t, mine[0].EventID, theirs[0].EventID)
}

// A frame that is not an ended session is acknowledged and carried nowhere,
// rather than stopping the carrier.
func TestSomethingElseOnTheSessionStreamIsLetPast(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "", ""))

	stray, _ := event.New("stray-1", event.TypeWeatherReported, flying, map[string]string{})
	require.NoError(t, worker.Ended(context.Background(), event.Delivery{EntryID: "1-0", Event: stray}))

	assert.Empty(t, out.inputs(t, contract.RoleGround))
}

// A role that cannot be placed right now still hears it. Pressed before the new
// flight's first telemetry, the session ended with the record still where the
// last flight left the aircraft, no role resolved a station there, and every
// one of them kept the old flight.
func TestAnEndedSessionReachesARoleThatCannotBePlaced(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-nowhere", contract.RoleDeparture, "", ""))

	ended := flight.SessionEnded{FlightID: "flight-nowhere", Reason: "pilot_ended", At: flying}
	envelope, _ := event.New("ended-nowhere", event.TypeFlightSessionEnded, flying, ended)
	envelope.FlightID = "flight-nowhere"
	require.NoError(t, worker.Ended(context.Background(), event.Delivery{EntryID: "1-0", Event: envelope}))

	inputs := out.inputs(t, contract.RoleDeparture)
	require.Len(t, inputs, 1)
	require.NotNil(t, inputs[0].WorldEvent)
	assert.Equal(t, contract.WorldSessionEnded, inputs[0].WorldEvent.Kind)
	assert.Equal(t, "flight-nowhere", inputs[0].Flight.ID)
	assert.NoError(t, inputs[0].Validate())
}

// "New flight" lets go of the aircraft: who was working it is forgotten, so
// the next flight's first call is not held by the last one's positions.
func TestAnEndedSessionForgetsWhoWasWorkingIt(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleApproach, "KORD", "KORD_APP"))

	require.NoError(t, worker.Ended(context.Background(), sessionEnded("ended-1", "pilot_ended")))

	inputs := out.inputs(t, contract.RoleApproach)
	require.Len(t, inputs, 1)
	assert.Empty(t, inputs[0].Station.ID, "told with no station, so its outcome holds nothing")
	_, held, err := noted.Station(context.Background(), "flight-a", contract.RoleApproach)
	require.NoError(t, err)
	assert.False(t, held)
	assert.Equal(t, []string{"flight-a"}, noted.forgotten)
}
