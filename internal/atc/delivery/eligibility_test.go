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

// Who this position clears out.
//
// Tuning the frequency was the whole of the evidence that somebody was
// departing this field, and an arrival, a pilot on the wrong channel and an
// airborne aircraft asking for a pickup all produced a normal departure
// clearance built out of an airport they were not at.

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

// An aircraft on the ground at the field is exactly who this is for, and the
// gate must not become the reason an ordinary departure stops working.
func TestAnAircraftOnTheFieldIsClearedNormally(t *testing.T) {
	h := asking(t).World(onTheGroundAt(45.3225, -75.6692))

	result, state := requested(t, h)
	assert.Contains(t, result.Transmission.Text, "cleared to")
	require.NotNil(t, state.Clearance)
}

// A clearance is asked for at the gate, during push and halfway down a taxiway,
// and none of those is a different aircraft.
func TestAnAircraftTaxiingIsStillOnTheField(t *testing.T) {
	// A mile and a half from the reference point, which is the far end of a
	// large airport rather than a different one.
	h := asking(t).World(onTheGroundAt(45.3475, -75.6692))

	result, state := requested(t, h)
	assert.Contains(t, result.Transmission.Text, "cleared to")
	require.NotNil(t, state.Clearance)
}

// An airborne IFR pickup belongs to the radar controller, and this field
// publishes which one. Delivery names it rather than issuing a departure
// clearance out of an airport the aircraft has already left.
func TestAnAirborneAircraftIsSentToTheRadarController(t *testing.T) {
	h := asking(t).World(airborneOver(45.3225, -75.6692))

	result, state := requested(t, h)
	assert.Equal(t, "TEST123, unable, contact Departure one two eight point one seven five.",
		result.Transmission.Text)
	assert.Nil(t, state.Clearance, "nothing was issued, so nothing is held")
	assert.Equal(t, "airborne", placementRecorded(t, result))
}

// A field with no single published Departure position gets the refusal without
// a channel, for the same reason every other handoff here does: naming the
// wrong one of several is worse than naming none.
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

// On the ground somewhere that is not here. The console cannot say which
// airport it is, only that it is not this one, so it says what it sees.
func TestAnAircraftOnTheGroundAtAnotherAirportIsNotCleared(t *testing.T) {
	// Gatineau, thirteen miles up the river from Ottawa.
	h := asking(t).World(onTheGroundAt(45.5217, -75.5636))

	result, state := requested(t, h)
	assert.Equal(t,
		"TEST123, unable, I do not show you at Ottawa Macdonald-Cartier Intl. Say your position.",
		result.Transmission.Text)
	assert.Nil(t, state.Clearance)
	assert.Equal(t, "on_the_ground_elsewhere", placementRecorded(t, result))
}

// The refusal is a fact about the aircraft, not about the words. A judgement
// certain the pilot asked for a clearance does not make one available.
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

// A VFR departure is a code and a channel off this field, so an airborne
// aircraft is no more entitled to one than to a clearance.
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

// What the console has not been told is not evidence that the aircraft is
// somewhere else. A real controller has less than this and takes the pilot's
// word for it; refusing a departure because telemetry has not arrived would
// refuse the ordinary case.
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

// Null island is the absence of a report rather than a position in the Gulf of
// Guinea, and nobody is refused for it.
func TestNullIslandIsNotAPosition(t *testing.T) {
	h := asking(t).World(reportedAt(0, 0, true, 2*time.Second))

	_, state := requested(t, h)
	require.NotNil(t, state.Clearance)
}

// A field with no published reference point gives nothing to measure against.
// Refusing a departure because the dataset is thin blames the pilot for it.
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

// The gate is about issuing a clearance, not about reading one back. An
// aircraft cleared on the ground that asks again after it has left still holds
// what it was given, and hearing it repeated is the answer.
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

// Nor is it offered one. At LaGuardia JZA536, on the channel Billy Bishop's
// Ground and Delivery share with LaGuardia Ground, was offered Billy Bishop's
// IFR clearance as the call expected, and asked for it (#1295).
func TestAnAircraftElsewhereIsOfferedNoDepartureFromHere(t *testing.T) {
	// Gatineau, thirteen miles up the river from Ottawa.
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
