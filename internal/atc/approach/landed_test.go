package approach_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const groundChannel contract.FrequencyHz = 121900000

// groundOn is Ottawa with its Ground on this channel, or with none at all.
func groundOn(channel contract.FrequencyHz) contract.Stations {
	return contract.StationsFunc(func(ctx context.Context, icao string) ([]contract.StationView, error) {
		published, err := stations().At(ctx, icao)
		if err != nil || channel == 0 || len(published) == 0 {
			return published, err
		}
		return append(published, contract.StationView{
			ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: channel,
		}), nil
	})
}

// onTheRunway is the aircraft down at the field at this speed.
func onTheRunway(knots float64) contract.WorldView {
	view := out(0.3, 70, 374)
	view.Ownship.OnGround = true
	view.Ownship.GroundspeedKts = knots
	return view
}

// vectoredIn is an arrival on vectors, with a heading it never read back:
// N508SB as it came down to Tuxtla.
func vectoredIn(t *testing.T, published contract.Stations, next ...judgementStub) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R}
	model := requestingTheILS()
	model.turns = append(model.turns, next...)
	h := working(t, approach.Dependencies{
		Model: model, Stations: published, Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
	})
	h.World(relativeTo(-10, 4, 250, 8000))
	for _, words := range []string{"ottawa approach, test one two three with you", "request vectors for the ILS runway zero eight right"} {
		_, err := h.Pilot(context.Background(), words)
		require.NoError(t, err)
	}
	state := approachState(t, h)
	require.NotNil(t, state.Vectoring)
	require.NotNil(t, state.Assigned)
	require.False(t, state.Assigned.ReadBack)
	return h
}

// report is one position report, and what Approach did with it.
func report(t *testing.T, h *scenario.Harness, at contract.WorldView) contract.Outcome {
	t.Helper()
	result, err := h.Advance(flown).World(at).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result.Outcome
}

var asksToTaxi = judgementStub{Intent: "off_procedure", Confidence: 0.9}

// Into Tuxtla on 16 December N508SB was given four headings on the ground, and
// "request taxi to gate 5" was answered "negative. turn right heading one four
// five" (#1459).
func TestAnArrivalThatLandedIsNotVectored(t *testing.T) {
	h := vectoredIn(t, groundOn(groundChannel), asksToTaxi)

	touched := report(t, h, onTheRunway(110))
	assert.Nil(t, touched.Transmission)
	assert.NotNil(t, approachState(t, h).Vectoring, "still fast enough to be touching and going")

	slowed := report(t, h, onTheRunway(20))
	assert.Nil(t, slowed.Transmission)
	assert.Equal(t, "approach_arrival_landed", slowed.NoActionReason)
	assert.Empty(t, slowed.Coordination, "Ground is on its own channel, and nobody has called")
	require.NotEmpty(t, slowed.Timers, "the readback of the heading is not waited for any more")
	assert.True(t, slowed.Timers[0].Cancel)

	for range 4 {
		assert.Nil(t, report(t, h, onTheRunway(8)).Transmission)
	}

	result, err := h.Pilot(context.Background(), "test one two three, request taxi to gate 5")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.RoleGround, result.Coordination[0].To)
	assert.Equal(t, "CYOW_GND", result.Coordination[0].StationID)
}

// A call made before any report of the landing has been decided is answered the
// same way: the heading is still on record then.
func TestACallBeforeTheLandingIsNoticedIsGroundsToo(t *testing.T) {
	for name, heard := range map[string]judgementStub{
		"a taxi request":                        asksToTaxi,
		"taken for the readback of the heading": {Intent: "readback", Confidence: 0.9},
		"asking for the frequency":              {Intent: "frequency_change", Confidence: 0.9},
		"asking for an approach":                {Intent: "approach_request", Confidence: 0.9, Slots: map[string]string{"runway": "08R"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := vectoredIn(t, groundOn(groundChannel), heard)
			h.World(onTheRunway(0))
			result, err := h.Pilot(context.Background(), "test one two three, request taxi to gate 5")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
			assert.Nil(t, approachState(t, h).Vectoring)
		})
	}
}

// Tuxtla has one controller and one channel for everything. There is nobody to
// send the pilot to, so the aircraft is passed to Ground as it slows and the
// pilot's next call is Ground's.
func TestWhereGroundSharesTheChannelTheAircraftIsPassedToItSilently(t *testing.T) {
	h := vectoredIn(t, groundOn(approachChannel), asksToTaxi, judgementStub{Intent: "readback", Confidence: 0.9})

	slowed := report(t, h, onTheRunway(20))
	assert.Nil(t, slowed.Transmission)
	require.Len(t, slowed.Coordination, 1)
	assert.Equal(t, "approach.handoff", slowed.Coordination[0].Kind)
	assert.Equal(t, contract.RoleGround, slowed.Coordination[0].To)
	assert.Equal(t, "CYOW_GND", slowed.Coordination[0].StationID)
	assert.Empty(t, report(t, h, onTheRunway(8)).Coordination, "once")

	// A call that still reaches this seat, because routing keeps a shared
	// channel with whoever is owed a readback for two minutes.
	// The pilot has asked once: Ground is given the words, and nothing is said
	// here, which is what ends that wait (#1460).
	result, err := h.Pilot(context.Background(), "test one two three, request taxi to gate 5")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "test one two three, request taxi to gate 5", passedToGround(t, result.Outcome))

	// The heading said back at last: silence, which ends that wait.
	result, err = h.Pilot(context.Background(), "right heading one four five, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
}

// passedToGround is the transmission Ground was given to answer.
func passedToGround(t *testing.T, outcome contract.Outcome) string {
	t.Helper()
	for _, effect := range outcome.Coordination {
		if effect.Kind != "approach.call_for_ground" {
			continue
		}
		assert.Equal(t, contract.RoleGround, effect.To)
		var call struct {
			Text    string `json:"text"`
			Ordinal uint64 `json:"ordinal"`
		}
		require.NoError(t, json.Unmarshal(effect.Payload, &call))
		assert.NotZero(t, call.Ordinal)
		return call.Text
	}
	t.Fatal("the call was not given to Ground")
	return ""
}

// Words this seat could not place, or a request behind a readback, are Ground's
// to read as well: it is the seat with the aircraft.
func TestACallThisSeatCannotReadAfterLandingIsGroundsWhereTheyShareAChannel(t *testing.T) {
	for name, heard := range map[string]judgementStub{
		"in doubt":                   {Intent: "off_procedure", Confidence: 0.2},
		"a request after a readback": {Intent: "readback", Confidence: 0.9, Also: []judgementStub{{Intent: "off_procedure", Confidence: 0.9, Slots: map[string]string{}}}},
	} {
		t.Run(name, func(t *testing.T) {
			h := vectoredIn(t, groundOn(approachChannel), heard)
			h.World(onTheRunway(0))
			result, err := h.Pilot(context.Background(), "request taxi to gate 5")
			require.NoError(t, err)
			assert.Nil(t, result.Transmission)
			assert.Equal(t, "request taxi to gate 5", passedToGround(t, result.Outcome))
		})
	}
}

// With no tower there is no Ground. The pilot is not given a heading, a level
// or an approach while parked, and a question is still looked into.
func TestAtAFieldWithNoGroundAParkedAircraftIsGivenNothingToFly(t *testing.T) {
	for heard, want := range map[string]string{
		"approach_request": "TEST123, roger.",
		"descent_request":  "TEST123, roger.",
		"check_in":         "TEST123, roger.",
		"readback":         "TEST123, roger.",
		"off_procedure":    "TEST123, stand by.",
	} {
		t.Run(heard, func(t *testing.T) {
			h := vectoredIn(t, groundOn(0), judgementStub{Intent: heard, Confidence: 0.9, Slots: map[string]string{"runway": "08R"}})
			h.World(onTheRunway(0))
			result, err := h.Pilot(context.Background(), "test one two three, down and clear")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, want, result.Transmission.Text)
			assert.False(t, approachState(t, h).Identified)
			assert.Nil(t, approachState(t, h).Assigned)
		})
	}
}

// Down at a satellite under this position's terminal area, the field's own
// Ground is the wrong one to be sent to.
func TestAnAircraftDownAtAnotherFieldIsNotSentToThisOnesGround(t *testing.T) {
	h := vectoredIn(t, groundOn(groundChannel), judgementStub{Intent: "check_in", Confidence: 0.9})
	elsewhere := onTheRunway(0)
	elsewhere.Ownship.LatitudeDeg += 0.2
	report(t, h, elsewhere)
	result, err := h.Pilot(context.Background(), "test one two three, down and clear")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text)
	assert.Empty(t, result.Coordination)
}

// A mayday on the ground is a mayday, and the runway named in it is where the
// aircraft is.
func TestAMaydayOnTheGroundIsAnsweredAndNotVectored(t *testing.T) {
	h := vectoredIn(t, groundOn(groundChannel),
		judgementStub{Intent: "distress", Confidence: 0.95, Slots: map[string]string{"runway": "08R", "problem": "engine fire"}})
	report(t, h, onTheRunway(0))
	result, err := h.Pilot(context.Background(), "mayday, engine fire, stopped on runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say intentions.", result.Transmission.Text)
}

// The simulator's replay put N508SB back on final for twelve seconds. It is
// nobody's arrival until the pilot calls, and then it is worked afresh.
func TestAirborneAgainItIsWorkedWhenThePilotCalls(t *testing.T) {
	h := vectoredIn(t, groundOn(groundChannel), asksToTaxi, judgementStub{Intent: "check_in", Confidence: 0.95})
	report(t, h, onTheRunway(0))
	_, err := h.Pilot(context.Background(), "test one two three, request taxi to gate 5")
	require.NoError(t, err)

	assert.Nil(t, report(t, h, relativeTo(1, 0, 99, 540)).Transmission)

	h.World(relativeTo(-10, 4, 250, 8000))
	_, err = h.Pilot(context.Background(), "ottawa approach, test one two three with you")
	require.NoError(t, err)
	state := approachState(t, h)
	assert.True(t, state.Identified)
	assert.Empty(t, state.HandedTo)
	require.NotNil(t, report(t, h, relativeTo(-8, 4, 250, 6000)).Transmission)
	assert.NotNil(t, approachState(t, h).Vectoring)
}

// With no model the button is the only way a pilot down on this channel learns
// Ground's, and the console's own aircraft press what is expected.
func TestAfterLandingTheButtonIsTaxi(t *testing.T) {
	h := vectoredIn(t, groundOn(groundChannel))
	report(t, h, onTheRunway(0))
	menu, _, err := h.Menu(context.Background())
	require.NoError(t, err)
	item, ok := menu.Offered("request_taxi")
	require.True(t, ok)
	assert.Equal(t, "Request taxi", item.Label)
	for _, key := range []string{"approach", "check_in", "field_in_sight", "descent"} {
		_, offered := menu.Offered(key)
		assert.False(t, offered, key)
	}
	_, owed := h.ReadbackKey(context.Background())
	assert.False(t, owed)

	result, err := h.Press(context.Background(), "request_taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ground one two one point niner.", result.Transmission.Text)
	menu, _, err = h.Menu(context.Background())
	require.NoError(t, err)
	_, ok = menu.Offered("request_taxi")
	assert.False(t, ok)
	assert.Equal(t, groundChannel, menu.NextFrequencyHz)
}
