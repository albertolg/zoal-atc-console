package activation_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A sector keeps an aircraft that has crossed into another of its own centre's
// until it hands it on, while the pilot is still on its channel. Asked of the
// sky alone, the sector the aircraft just left would never hear of it again
// and could not tell the pilot where to go. Once the pilot has changed channel,
// or the sky belongs to another centre, the sector there has it.
func TestASectorKeepsAnAircraftStillOnItsChannelAcrossItsCentresBoundary(t *testing.T) {
	sector := func(id, facility string, channel contract.FrequencyHz) contract.StationView {
		return contract.StationView{ID: id, Facility: facility, Role: contract.RoleCenter, FrequencyHz: channel}
	}
	// The test's flight is tuned to groundChannel.
	for name, tc := range map[string]struct {
		left, entered contract.StationView
		has           string
	}{
		"still on the sector it left": {
			sector("CZUL_WEST_CTR", "CZUL", groundChannel), sector("CZUL_EAST_CTR", "CZUL", centreChannel), "CZUL_WEST_CTR"},
		"changed to the sector it entered": {
			sector("CZUL_WEST_CTR", "CZUL", centreChannel), sector("CZUL_EAST_CTR", "CZUL", groundChannel), "CZUL_EAST_CTR"},
		"in another centre's sky": {
			sector("CZUL_WEST_CTR", "CZUL", groundChannel), sector("CZYZ_CTR", "CZYZ", centreChannel), "CZYZ_CTR"},
	} {
		t.Run(name, func(t *testing.T) {
			worker, out, _, noted := consoleWithStations(t, &namedCentres{
				airspace: tc.entered, owned: true, covering: []contract.StationView{tc.entered},
				byID: map[string]contract.StationView{tc.left.ID: tc.left, tc.entered.ID: tc.entered},
			})
			require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleCenter, tc.left.Facility, tc.left.ID))

			require.NoError(t, worker.Reported(t.Context(), telemetry(flying)))

			inputs := out.inputs(t, contract.RoleCenter)
			require.Len(t, inputs, 1)
			assert.Equal(t, tc.has, inputs[0].Station.ID)
		})
	}
}

// A centre's reminder is that centre's to give, whoever is on the radio by
// then. Over its own sky it fires there on its channel; anywhere else it still
// fires there, on none, so the centre keeps its record and speaks to nobody.
func TestACentresReminderFiresAtThatCentre(t *testing.T) {
	onRadio := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Role: contract.RoleCenter, FrequencyHz: groundChannel}
	overhead := contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Role: contract.RoleCenter, FrequencyHz: centreChannel}
	for name, tc := range map[string]struct {
		set     string
		channel contract.FrequencyHz
	}{
		"in its own sky":   {overhead.ID, centreChannel},
		"far from its own": {"CZWG_CTR", 0},
		"and on its radio": {onRadio.ID, groundChannel},
	} {
		t.Run(name, func(t *testing.T) {
			worker, out, held, noted := consoleWithStations(t, &namedCentres{
				airspace: overhead, owned: true, byID: map[string]contract.StationView{onRadio.ID: onRadio},
			})
			require.NoError(t, noted.Handed(t.Context(), "flight-a", contract.RoleCenter, onRadio.ID, groundChannel, time.Time{}))
			require.NoError(t, held.Schedule(t.Context(), activation.Timer{
				FlightID: "flight-a", Role: contract.RoleCenter, ID: "tx:readback", Kind: "center.readback_overdue",
				Deadline: flying.Add(-time.Second), Station: tc.set, Facility: contract.StationFacility(tc.set),
			}))

			require.NoError(t, worker.FireDue(t.Context()))

			inputs := out.inputs(t, contract.RoleCenter)
			require.Len(t, inputs, 1)
			assert.Equal(t, tc.set, inputs[0].Station.ID)
			assert.Equal(t, tc.channel, inputs[0].Station.FrequencyHz)
		})
	}
}
