package dashboard_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/web/dashboard"
)

type tails map[string][]event.Delivery

func (t tails) Tail(_ context.Context, stream string, _ int64) ([]event.Delivery, error) {
	return t[stream], nil
}

type flights map[string]flight.Record

func (f flights) Get(_ context.Context, id string) (flight.Record, bool, error) {
	record, ok := f[id]
	return record, ok, nil
}

type said map[string][]conversation.Entry

func (s said) Read(_ context.Context, id string, _ int) ([]conversation.Entry, error) {
	return s[id], nil
}

func outcomeAt(t *testing.T, role contract.Role, station, flightID string, at time.Time, tx *contract.Transmission) event.Delivery {
	t.Helper()
	envelope, err := event.New(station+flightID+at.String(), event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		Role: role, FlightID: flightID, StationID: station, Facility: "ZUUU",
		Outcome: contract.Outcome{Transmission: tx},
	})
	require.NoError(t, err)
	return event.Delivery{Event: envelope}
}

func TestPositionsShowWhoIsWorkingWhatTheyCanSeeAndWhatWasSaid(t *testing.T) {
	now := time.Now().UTC()
	approach := atcruntime.ControllerOutcomeStream(contract.RoleApproach)
	center := atcruntime.ControllerOutcomeStream(contract.RoleCenter)
	tower := atcruntime.ControllerOutcomeStream(contract.RoleTower)
	streams := tails{
		// Tower watched the connected pilot and said nothing: not working them.
		tower: {outcomeAt(t, contract.RoleTower, "ZUUU_TWR", "flight-a", now.Add(-time.Minute), nil)},
		approach: {outcomeAt(t, contract.RoleApproach, "ZUUU_APP", "flight-a", now.Add(-2*time.Minute),
			&contract.Transmission{Text: "ACA21, radar contact.", FrequencyHz: 124850000})},
		center: {
			// Spoke to a pilot who has since disconnected.
			outcomeAt(t, contract.RoleCenter, "ZPKM_CTR", "flight-b", now.Add(-time.Minute),
				&contract.Transmission{Text: "DAL114, roger.", FrequencyHz: 125300000}),
			outcomeAt(t, contract.RoleCenter, "ZHWH_CTR", "flight-a", now.Add(-time.Hour), nil),
		},
	}
	pilots := flights{
		"flight-a": {ID: "flight-a", Callsign: "ACA21", Connected: true, ActiveFrequencyHz: 124850000,
			Ownship: contract.AircraftState{LatitudeDeg: 30.5, LongitudeDeg: 103.9, AltitudeFtMSL: 5000, SquawkCode: 1621}},
		"flight-b": {ID: "flight-b", Callsign: "DAL114", Connected: false,
			Ownship: contract.AircraftState{LatitudeDeg: 25, LongitudeDeg: 102, AltitudeFtMSL: 35000}},
	}
	lines := said{"flight-a": {
		{Kind: conversation.SpeakerPilot, Text: "Approach, Air Canada 21 with you.", At: now.Add(-3 * time.Minute), TurnID: "t1", FrequencyHz: 124850000},
		{Kind: conversation.SpeakerATC, Text: "ACA21, radar contact.", At: now.Add(-2 * time.Minute), TurnID: "t1",
			SpokenBy: contract.RoleApproach, Station: "ZUUU_APP", Delivered: true},
		{Kind: conversation.SpeakerATC, Text: "ACA21, contact Chengdu Approach.", At: now.Add(-4 * time.Minute),
			SpokenBy: contract.RoleCenter, Station: "ZPKM_CTR"},
	}}
	radar := fakePictures{pictures: []surveillance.Picture{{FacilityID: "N30E102", Tracks: []surveillance.Track{
		{ID: "own", FlightID: "flight-a", Callsign: "ACA21", Class: contract.TrackParticipant,
			LatitudeDeg: 30.5, LongitudeDeg: 103.9, Connected: true},
		{ID: "near", Callsign: "CES2101", Class: contract.TrackNonParticipant,
			LatitudeDeg: 30.6, LongitudeDeg: 103.95},
		{ID: "far", Callsign: "CCA1", Class: contract.TrackNonParticipant,
			LatitudeDeg: 33, LongitudeDeg: 106},
	}}}}

	dash, err := dashboard.New(&fakeFlow{}, &radar, dashboard.Config{
		Tails: streams, Flights: pilots, Conversations: lines,
	})
	require.NoError(t, err)
	view, err := dash.Positions(t.Context())
	require.NoError(t, err)

	require.Len(t, view.Positions, 1,
		"not an hour-old position, not one that only watched, not one whose pilot has gone")
	assert.Equal(t, "ZUUU_APP", view.Positions[0].ID)

	app := view.Positions[0]
	assert.Equal(t, contract.FrequencyHz(124850000), app.FrequencyHz)
	require.Len(t, app.Flights, 1)
	assert.Equal(t, "1621", app.Flights[0].Squawk)
	require.Len(t, app.Traffic, 2, "in range, and not the aircraft 200 miles away")
	assert.Equal(t, "ACA21", app.Traffic[0].Callsign)
	assert.Equal(t, "1621", app.Traffic[0].Squawk)
	assert.True(t, app.Traffic[0].Participant)
	assert.False(t, app.Traffic[1].Participant)
	require.Len(t, app.Conversation, 2, "its own lines and the pilot it answered, not the centre's")
	assert.Equal(t, "pilot", app.Conversation[0].Kind)
	assert.Equal(t, "atc", app.Conversation[1].Kind)
}

type handedTo struct {
	role    contract.Role
	station string
	channel contract.FrequencyHz
}

func (h *handedTo) HandedTo(context.Context, string) (contract.Role, bool, error) {
	return h.role, h.role != "", nil
}

func (h *handedTo) HandedStation(context.Context, string) (string, bool, error) {
	return h.station, h.station != "", nil
}

func (h *handedTo) HandedChannel(context.Context, string) (contract.FrequencyHz, bool, error) {
	return h.channel, h.channel != 0, nil
}

// The controller a pilot has just been sent to is on the board, faded, before
// the pilot calls; once it has spoken to them it is simply on line.
func TestThePositionAPilotWasHandedToIsExpectingThem(t *testing.T) {
	now := time.Now().UTC()
	approach := atcruntime.ControllerOutcomeStream(contract.RoleApproach)
	streams := tails{approach: {outcomeAt(t, contract.RoleApproach, "ZUUU_APP", "flight-a", now.Add(-time.Minute),
		&contract.Transmission{Text: "ACA21, contact Tower one one eight point eight five.", FrequencyHz: 119250000})}}
	pilots := flights{"flight-a": {ID: "flight-a", Callsign: "ACA21", Connected: true,
		Ownship: contract.AircraftState{LatitudeDeg: 30.6, LongitudeDeg: 103.9}}}
	dash, err := dashboard.New(&fakeFlow{}, &fakePictures{}, dashboard.Config{
		Tails: streams, Flights: pilots,
		Handoffs: &handedTo{role: contract.RoleTower, station: "ZUUU_TWR", channel: 118850000},
	})
	require.NoError(t, err)
	view, err := dash.Positions(t.Context())
	require.NoError(t, err)

	require.Len(t, view.Positions, 2)
	var tower dashboard.PositionView
	for _, p := range view.Positions {
		if p.ID == "ZUUU_TWR" {
			tower = p
		}
	}
	assert.True(t, tower.Expecting)
	assert.Equal(t, contract.RoleTower, tower.Role)
	assert.Equal(t, "ZUUU", tower.Facility)
	assert.Equal(t, contract.FrequencyHz(118850000), tower.FrequencyHz)
	require.Len(t, tower.Flights, 1)
	assert.Equal(t, "ACA21", tower.Flights[0].Callsign)
}

type tunedTo struct{ station contract.StationView }

func (t *tunedTo) Tuned(context.Context, flight.Record) (contract.StationView, bool, error) {
	return t.station, t.station.ID != "", nil
}

// A connected pilot tuned to a position that has not spoken to them yet puts
// that position on the board as listening: the controller who would hear
// their call. At VVNB on 119.25 nothing was shown at all.
func TestThePositionAConnectedPilotIsTunedToIsListening(t *testing.T) {
	pilots := flights{"flight-a": {ID: "flight-a", Callsign: "ACA21", Connected: true, AirportID: "VVNB",
		ActiveFrequencyHz: 119250000, Ownship: contract.AircraftState{LatitudeDeg: 21.2, LongitudeDeg: 105.8, OnGround: true}}}
	radar := fakePictures{pictures: []surveillance.Picture{{FacilityID: "N20E104", Tracks: []surveillance.Track{
		{ID: "participant:flight-a", FlightID: "flight-a", Class: contract.TrackParticipant,
			LatitudeDeg: 21.2, LongitudeDeg: 105.8, Connected: true},
	}}}}
	dash, err := dashboard.New(&fakeFlow{}, &radar, dashboard.Config{
		Tails: tails{}, Flights: pilots,
		Tuned: &tunedTo{station: contract.StationView{ID: "VVNB_DEL", Facility: "VVNB", Role: contract.RoleDelivery, FrequencyHz: 119250000}},
	})
	require.NoError(t, err)
	view, err := dash.Positions(t.Context())
	require.NoError(t, err)

	require.Len(t, view.Positions, 1)
	assert.Equal(t, "VVNB_DEL", view.Positions[0].ID)
	assert.True(t, view.Positions[0].Listening)
	require.Len(t, view.Positions[0].Flights, 1)
	assert.Equal(t, "ACA21", view.Positions[0].Flights[0].Callsign)
}

// A position is one strip however many ways it is on the board. At CYYZ,
// Ground working the aircraft it had spoken to was sent again as listening
// for one tuned to it that had not called, Delivery the same, and the browser
// keyed both strips alike and left stale copies of them down the bay.
func TestAPositionIsOneStripHoweverItIsOnTheBoard(t *testing.T) {
	now := time.Now().UTC()
	ground := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	streams := tails{ground: {outcomeAt(t, contract.RoleGround, "CYYZ_GND", "flight-a", now.Add(-time.Minute),
		&contract.Transmission{Text: "ACA21, taxi via alpha.", FrequencyHz: 121900000})}}
	pilots := flights{
		"flight-a": {ID: "flight-a", Callsign: "ACA21", Connected: true, ActiveFrequencyHz: 121900000,
			Ownship: contract.AircraftState{LatitudeDeg: 43.68, LongitudeDeg: -79.63, OnGround: true}},
		"flight-b": {ID: "flight-b", Callsign: "JZA838", Connected: true, ActiveFrequencyHz: 121900000,
			Ownship: contract.AircraftState{LatitudeDeg: 43.68, LongitudeDeg: -79.62, OnGround: true}},
	}
	radar := fakePictures{pictures: []surveillance.Picture{{FacilityID: "N42W080", Tracks: []surveillance.Track{
		{ID: "participant:flight-a", FlightID: "flight-a", Class: contract.TrackParticipant,
			LatitudeDeg: 43.68, LongitudeDeg: -79.63, Connected: true},
		{ID: "participant:flight-b", FlightID: "flight-b", Class: contract.TrackParticipant,
			LatitudeDeg: 43.68, LongitudeDeg: -79.62, Connected: true},
	}}}}
	dash, err := dashboard.New(&fakeFlow{}, &radar, dashboard.Config{
		Tails: streams, Flights: pilots,
		// Both pilots were handed to Tower and neither has called it.
		Handoffs: &handedTo{role: contract.RoleTower, station: "CYYZ_TWR", channel: 118350000},
		Tuned:    &tunedTo{station: contract.StationView{ID: "CYYZ_GND", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121900000}},
	})
	require.NoError(t, err)
	view, err := dash.Positions(t.Context())
	require.NoError(t, err)

	strips := map[string]dashboard.PositionView{}
	for _, p := range view.Positions {
		key := string(p.Role) + ":" + p.ID
		require.NotContains(t, strips, key, "one strip per position")
		strips[key] = p
	}
	require.Len(t, strips, 2)
	gnd := strips["ground:CYYZ_GND"]
	assert.False(t, gnd.Listening, "on line for the pilot it spoke to")
	require.Len(t, gnd.Flights, 2, "and the pilot tuned to it beside them")
	assert.Equal(t, "ACA21", gnd.Flights[0].Callsign)
	assert.Equal(t, "JZA838", gnd.Flights[1].Callsign)
	twr := strips["tower:CYYZ_TWR"]
	assert.True(t, twr.Expecting)
	require.Len(t, twr.Flights, 2, "both pilots handed to it, on one strip")
}
