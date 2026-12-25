package activation_test

import (
	"context"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

func (f flights) List(context.Context) ([]flight.Record, error) {
	records := make([]flight.Record, 0, len(f))
	for _, record := range f {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
	return records, nil
}

func runwayChanged(airport string) event.Delivery {
	change := runwayinuse.Change{Airport: airport, From: "25", To: "07", Reason: "most into wind", At: flying}
	envelope, _ := event.New(change.ID(), event.TypeFieldRunwayChanged, flying, change)
	return event.Delivery{EntryID: "1-0", Event: envelope}
}

// When a field changes runways, every role working an aircraft from it hears at
// once, as a world change carrying the world, so it rechecks the runway it gave
// without waiting for the next report. A role working the aircraft from
// somewhere else does not.
func TestARunwayChangeReachesTheRolesWorkingAircraftAtTheField(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "CYOW", ""))
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleTower, "cyow", ""))
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleCenter, "CZUL", ""))

	require.NoError(t, worker.Turned(context.Background(), runwayChanged("CYOW")))

	for _, role := range []contract.Role{contract.RoleGround, contract.RoleTower} {
		inputs := out.inputs(t, role)
		require.Len(t, inputs, 1, "role %s", role)
		assert.Equal(t, contract.InputWorldChanged, inputs[0].Kind)
		require.NotNil(t, inputs[0].WorldEvent)
		assert.Equal(t, contract.WorldRunwayChanged, inputs[0].WorldEvent.Kind)
		assert.Equal(t, "CYOW 25 to 07", inputs[0].WorldEvent.Detail)
		assert.Equal(t, "TEST123", inputs[0].Flight.Callsign, "with the flight and world as a report carries them")
		assert.NoError(t, inputs[0].Validate())
	}
	assert.Empty(t, out.inputs(t, contract.RoleCenter), "a centre working it from elsewhere hears at its next report")
}

// Another field changing runways does not concern this aircraft.
func TestARunwayChangeElsewhereReachesNobody(t *testing.T) {
	worker, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "CYOW", ""))
	require.NoError(t, worker.Turned(context.Background(), runwayChanged("CYUL")))
	assert.Empty(t, out.inputs(t, contract.RoleGround))
}

// Two consoles carrying one change produce one input per role.
func TestTwoConsolesCarryingOneRunwayChangeAgreeOnTheEventID(t *testing.T) {
	first, out, _, noted := console(t)
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "CYOW", ""))
	require.NoError(t, first.Turned(context.Background(), runwayChanged("CYOW")))
	second, other, _, alsoNoted := console(t)
	require.NoError(t, alsoNoted.Note(context.Background(), "flight-a", contract.RoleGround, "CYOW", ""))
	require.NoError(t, second.Turned(context.Background(), runwayChanged("CYOW")))

	mine, theirs := out.inputs(t, contract.RoleGround), other.inputs(t, contract.RoleGround)
	require.Len(t, mine, 1)
	require.Len(t, theirs, 1)
	assert.Equal(t, mine[0].EventID, theirs[0].EventID)
}

// One aircraft per channel is marked to tell everybody tuned there, the first
// by flight ID that is tuned to it; an aircraft working a position from
// another channel tells nobody, and the rest hear it said to that one.
func TestEachChannelIsToldThroughOneAircraftTunedToIt(t *testing.T) {
	on := func(id string, hz contract.FrequencyHz) flight.Record {
		return flight.Record{ID: id, Callsign: "C" + id[len(id)-1:], AirportID: "CYOW", ActiveFrequencyHz: hz,
			ObservedAt: flying, Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true}}
	}
	known := flights{
		"flight-b": on("flight-b", groundChannel), "flight-a": on("flight-a", groundChannel),
		"flight-c": on("flight-c", towerChannel),
	}
	worker, out, _, noted := consoleOver(t, known, pictures{}, &stations{published: map[contract.Role]contract.StationView{
		contract.RoleGround: {ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
		contract.RoleTower:  {ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
	}, airspace: contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Role: contract.RoleCenter, FrequencyHz: centreChannel}, owned: true})
	for _, id := range []string{"flight-a", "flight-b"} {
		require.NoError(t, noted.Note(context.Background(), id, contract.RoleGround, "CYOW", ""))
	}
	for _, id := range []string{"flight-a", "flight-c"} {
		require.NoError(t, noted.Note(context.Background(), id, contract.RoleTower, "CYOW", ""))
	}

	require.NoError(t, worker.Turned(context.Background(), runwayChanged("CYOW")))

	announcers := map[contract.Role][]string{}
	for _, role := range []contract.Role{contract.RoleGround, contract.RoleTower} {
		inputs := out.inputs(t, role)
		require.Len(t, inputs, 2, "role %s", role)
		for _, input := range inputs {
			if input.WorldEvent.Announce {
				announcers[role] = append(announcers[role], input.Flight.ID)
			}
		}
	}
	assert.Equal(t, []string{"flight-a"}, announcers[contract.RoleGround], "the first of the two on Ground")
	assert.Equal(t, []string{"flight-c"}, announcers[contract.RoleTower],
		"the one tuned to Tower, not flight-a, whom Tower works but who is on Ground")
}
