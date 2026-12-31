package activation_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

func sessionEnded(id, reason string) event.Delivery {
	ended := flight.SessionEnded{FlightID: "flight-a", Reason: reason, At: flying}
	envelope, _ := event.New(id, event.TypeFlightSessionEnded, flying, ended)
	envelope.FlightID = "flight-a"
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

// An ended session reaches every role that has been working the flight.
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

// The interest record expires but a controller's state about the flight does
// not, so an ended session reaches roles the record no longer names.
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
// ID derives from the session event rather than from either console, and the
// runtime deduplicates on it.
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

// A role that cannot be placed right now still hears it. The pilot may press
// "new flight" before the new flight's first telemetry, while the record still
// has the aircraft where the last one ended.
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

// The runtime commits an ended session at every position still holding a record
// of the flight, after custody was forgotten. None of them becomes the holder
// of the next flight.
//
// Los Angeles Center worked UAL1424 near Las Vegas until its session ended. An
// hour and a quarter later it was on short final at Denver, on Denver Tower's
// 135.3, which Los Angeles publishes too, and Los Angeles sent it to Denver
// Approach (kden/13, 31 December 2026). UAL1281 had the same from Minneapolis
// (kden/12).
func TestAPositionToldThatASessionEndedDoesNotHoldTheNextFlight(t *testing.T) {
	for name, tc := range map[string]struct {
		left    contract.StationView
		ownship contract.AircraftState
		// silent is a role that commits nothing for the end, as Delivery may.
		silent bool
	}{
		"UAL1424": {
			left: contract.StationView{ID: "KZLA_CTR", Facility: "KZLA", Role: contract.RoleCenter, FrequencyHz: 135_300_000},
			ownship: contract.AircraftState{
				LatitudeDeg: 39.670162, LongitudeDeg: -104.662403, AltitudeFtMSL: 8534, GroundspeedKts: 173.7},
		},
		"UAL1281": {
			left: contract.StationView{ID: "KZMP_CTR", Facility: "KZMP", Role: contract.RoleCenter, FrequencyHz: 133_400_000},
			ownship: contract.AircraftState{
				LatitudeDeg: 39.462086, LongitudeDeg: -104.53022, AltitudeFtMSL: 8800, GroundspeedKts: 234},
		},
		"with nothing recorded": {
			left: contract.StationView{ID: "KZLA_CTR", Facility: "KZLA", Role: contract.RoleCenter, FrequencyHz: 135_300_000},
			ownship: contract.AircraftState{
				LatitudeDeg: 39.670162, LongitudeDeg: -104.662403, AltitudeFtMSL: 8534, GroundspeedKts: 173.7},
			silent: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			known := flights{"flight-a": {
				ID: "flight-a", ActiveFrequencyHz: tc.left.FrequencyHz, ObservedAt: flying, Ownship: tc.ownship,
			}}
			worker, out, _, noted := consoleOver(t, known, pictures{}, &namedCentres{
				stations: stations{owned: true, airspace: contract.StationView{
					ID: "KDEN_APP", Facility: "KDEN", Role: contract.RoleApproach, FrequencyHz: 119_300_000}},
				byID: map[string]contract.StationView{tc.left.ID: tc.left},
			})
			require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleCenter, tc.left.Facility, tc.left.ID))

			require.NoError(t, worker.Ended(t.Context(), sessionEnded("ended-1", "ai_left_the_bubble")))
			told := out.inputs(t, contract.RoleCenter)
			require.Len(t, told, 1)
			out.published = map[string][]event.Envelope{}
			forgot := contract.Outcome{NoActionReason: "center_flight_session_ended"}
			if !tc.silent {
				forgot.Events = []contract.DomainEvent{{Kind: "center.flight_session_ended", Payload: []byte(`{}`)}}
			}
			for _, position := range []string{"", tc.left.ID} {
				envelope, err := event.New(told[0].EventID+"@"+position+":outcome", event.TypeControllerOutcome, flying,
					atcruntime.OutcomeEvent{
						InputEventID: told[0].EventID, Role: contract.RoleCenter, FlightID: "flight-a",
						StationID: position, StateVersion: 1, Outcome: forgot,
					})
				require.NoError(t, err)
				require.NoError(t, worker.Outcome(t.Context(), "controller-outcome-center",
					event.Delivery{EntryID: "1-0", Event: envelope}))
			}

			_, held, err := noted.Station(t.Context(), "flight-a", contract.RoleCenter)
			require.NoError(t, err)
			assert.False(t, held)
			require.NoError(t, worker.Reported(t.Context(), telemetry(flying)))
			assert.Empty(t, out.inputs(t, contract.RoleCenter), "the centre it left hears nothing of the next flight")
		})
	}
}
