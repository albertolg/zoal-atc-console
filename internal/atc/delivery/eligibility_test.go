package delivery_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Who this position clears out. Tuning the frequency does not prove an aircraft
// is departing this field, so its reported position is checked too.

// asking is a Delivery controller at Ottawa that will hear a clearance request
// however the aircraft turns out to be placed.
func asking(t *testing.T) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
}

// requested asks for a clearance and hands back what was said and what was kept.
func requested(t *testing.T, h *scenario.Harness) (atcruntime.Result, delivery.State) {
	t.Helper()
	result, err := h.Pilot(context.Background(),
		"Ottawa delivery, test one two three, IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result, deliveryState(t, h)
}

// The position check must not stop an ordinary departure.
func TestAnAircraftOnTheFieldIsClearedNormally(t *testing.T) {
	h := asking(t).World(onTheGroundAt(45.3225, -75.6692))

	result, state := requested(t, h)
	assert.Contains(t, result.Transmission.Text, "cleared to")
	require.NotNil(t, state.Clearance)
}

// A clearance may be asked for at the gate, during push or while taxiing.
func TestAnAircraftTaxiingIsStillOnTheField(t *testing.T) {
	// A mile and a half from the reference point, still within a large airport.
	h := asking(t).World(onTheGroundAt(45.3475, -75.6692))

	result, state := requested(t, h)
	assert.Contains(t, result.Transmission.Text, "cleared to")
	require.NotNil(t, state.Clearance)
}

// An airborne IFR pickup belongs to the radar controller, so Delivery names
// that position instead of issuing a departure clearance.
func TestAnAirborneAircraftIsSentToTheRadarController(t *testing.T) {
	h := asking(t).World(airborneOver(45.3225, -75.6692))

	result, state := requested(t, h)
	assert.Equal(t, "TEST123, unable, contact Departure one two eight point one seven five.",
		result.Transmission.Text)
	assert.Nil(t, state.Clearance, "nothing was issued, so nothing is held")
	assert.Equal(t, "airborne", placementRecorded(t, result))
}

// A field with no published Departure position gives the refusal without a
// channel.
func TestAnAirborneAircraftWhereNoDeparturePositionIsPublishedIsStillRefused(t *testing.T) {
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	}).World(airborneOver(45.5217, -75.5636))

	result, state := requested(t, h)
	assert.Equal(t, "TEST123, unable, Delivery clears departures from this field only.",
		result.Transmission.Text)
	assert.Nil(t, state.Clearance)
}

// On the ground at another field. The console knows only that the aircraft is
// not at this airport, so it says that and asks for a position.
func TestAnAircraftOnTheGroundAtAnotherAirportIsNotCleared(t *testing.T) {
	// Gatineau, thirteen miles from Ottawa.
	h := asking(t).World(onTheGroundAt(45.5217, -75.5636))

	result, state := requested(t, h)
	assert.Equal(t,
		"TEST123, unable, I do not show you at Ottawa Macdonald-Cartier Intl. Say your position.",
		result.Transmission.Text)
	assert.Nil(t, state.Clearance)
	assert.Equal(t, "on_the_ground_elsewhere", placementRecorded(t, result))
}

// The refusal rests on where the aircraft is, however certain the model is that
// a clearance was requested.
func TestTheJudgementCannotTalkAnAirborneAircraftIntoAClearance(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 1.0,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	}).World(airborneOver(45.3225, -75.6692))

	_, state := requested(t, h)
	assert.Nil(t, state.Clearance)
}

// A VFR departure also starts on this field, so an airborne aircraft is refused
// one.
func TestAnAirborneVFRRequestIsRefusedToo(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("vfr_request", 0.95, nil),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	}).World(airborneOver(45.3225, -75.6692))

	result, err := h.Pilot(context.Background(), "test one two three, VFR to the north, request squawk")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "unable")
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// A missing position report is not evidence that the aircraft is elsewhere, so
// the pilot's word is taken.
func TestAnUnknownPositionDoesNotRefuseAnybody(t *testing.T) {
	h := asking(t).World(contract.WorldView{})

	result, state := requested(t, h)
	assert.Contains(t, result.Transmission.Text, "cleared to")
	require.NotNil(t, state.Clearance)
	assert.Empty(t, placementRecorded(t, result), "nobody was refused, so nothing was recorded")
}

// A report too old to stand on says where an aircraft was, not where it is.
func TestAStaleReportIsTreatedAsNoReport(t *testing.T) {
	h := asking(t).World(reportedAt(45.5217, -75.5636, true, 10*time.Minute))

	result, state := requested(t, h)
	assert.Contains(t, result.Transmission.Text, "cleared to",
		"a position from ten minutes ago is not why somebody is refused")
	require.NotNil(t, state.Clearance)
}

// Zero latitude and longitude mean no report, not a position.
func TestNullIslandIsNotAPosition(t *testing.T) {
	h := asking(t).World(reportedAt(0, 0, true, 2*time.Second))

	_, state := requested(t, h)
	require.NotNil(t, state.Clearance)
}

// A field with no published reference point gives nothing to measure against,
// so nobody on the ground is refused.
func TestAFieldWithNoCoordinatesClearsAnybodyOnTheGround(t *testing.T) {
	unplaced := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		if icao == "CYOW" {
			return contract.Airport{ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl"}, true, nil
		}
		return contract.Airport{ICAO: "CYYZ", Name: "Toronto Lester B Pearson Intl"}, true, nil
	})
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: unplaced, Stations: stations(), Plans: nothingFiled(),
	}).World(onTheGroundAt(45.5217, -75.5636))

	result, state := requested(t, h)
	assert.Contains(t, result.Transmission.Text, "cleared to")
	require.NotNil(t, state.Clearance)
}

// The position check applies to issuing a clearance, not to repeating one
// already held.
func TestAnAircraftAlreadyClearedStillGetsItReadBack(t *testing.T) {
	h := asking(t)
	_, state := requested(t, h)
	require.NotNil(t, state.Clearance)
	issued := state.Clearance.Text

	h.World(airborneOver(45.3225, -75.6692))
	result, again := requested(t, h)
	assert.Equal(t, issued, result.Transmission.Text)
	require.NotNil(t, again.Clearance)
}

// placementRecorded is the controller's own record of where it decided the
// aircraft was, read from the journal rather than re-derived from the words.
func placementRecorded(t *testing.T, result atcruntime.Result) string {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.not_departing_here" {
			continue
		}
		var payload struct {
			Placement string `json:"placement"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Placement
	}
	return ""
}

// An aircraft elsewhere is not offered a departure from here on its menu, even
// though a shared channel can put it on this position's frequency.
func TestAnAircraftElsewhereIsOfferedNoDepartureFromHere(t *testing.T) {
	// Gatineau, thirteen miles from Ottawa.
	h := asking(t).World(onTheGroundAt(45.5217, -75.5636))
	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	for _, item := range menu.Items {
		assert.False(t, item.Expected, item.Key)
		assert.NotEqual(t, "clearance_ifr", item.Key)
		assert.NotEqual(t, "vfr_departure", item.Key)
	}

	h = asking(t).World(onTheGroundAt(45.3225, -75.6692))
	menu, _, err = h.Menu(context.Background())
	require.NoError(t, err)
	item, offered := menu.Offered("clearance_ifr")
	require.True(t, offered, "on the field it is the first call")
	assert.True(t, item.Expected)
}
