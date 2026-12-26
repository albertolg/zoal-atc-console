package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// hamilton is a field with several published arrivals, one of which is on this
// flight's route, and an approach control worked by Toronto Terminal from
// elsewhere.
var hamilton = contract.Airport{
	ICAO: "CYHM", Name: "John C Munro Hamilton Intl",
	LatitudeDeg: 43.1736, LongitudeDeg: -79.9350,
	Procedures: []contract.Procedure{
		{Kind: contract.ProcedureSTAR, Ident: "AVSOX3", Runways: []string{"06", "12", "24", "30"}},
		{Kind: contract.ProcedureSTAR, Ident: "TICAT1", Runways: []string{"06", "12", "24", "30"},
			Transitions: []string{"ILUSI"}},
		{Kind: contract.ProcedureApproach, Ident: "I12", Runways: []string{"12"}},
	},
}

func fields() contract.Airports {
	return contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		if icao == "CYHM" {
			return hamilton, true, nil
		}
		return contract.Airport{}, false, nil
	})
}

// published is CYHM's position directory: an approach control and a tower.
func published() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, airportID string) ([]contract.StationView, error) {
		if airportID != "CYHM" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYHM_APP", Facility: "CYHM", Name: "Toronto Terminal APP",
				Role: contract.RoleApproach, FrequencyHz: 119700000},
			{ID: "CYHM_TWR", Facility: "CYHM", Name: "HAMILTON",
				Role: contract.RoleTower, FrequencyHz: 125000000},
		}, nil
	})
}

// filedTo is a strip for a flight into Hamilton on the route this one filed.
func filedTo(route string) *board {
	return &board{strip: contract.Strip{
		FlightID: "flight-1", Facility: "CYOW", Callsign: "TEST123", IFR: true,
		DestinationICAO: "CYHM", Route: route, AltitudeFt: 34000,
		SquawkCode: "1374", ClearanceID: "cx-1", IssuedBy: "CYOW_DEL",
	}}
}

// torontoAirspace is the column over Hamilton as the dataset draws it: the
// tower's zone to four thousand feet, then Toronto Centre to the top. There is
// no terminal area over the field, so a handoff decided by the boundary alone
// would send an IFR arrival from the centre straight to the tower.
func torontoAirspace() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, _, _, altitudeFt float64) (contract.StationView, bool, error) {
		if altitudeFt <= 4000 {
			return contract.StationView{
				ID: "CYHM_TWR", Facility: "CYHM", Name: "HAMILTON",
				Role: contract.RoleTower, FrequencyHz: 125000000,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})
}

// arriving is a centre working an aircraft inbound to Hamilton.
func arriving(t *testing.T, strips contract.Strips, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h := checkedIn(t, judging("check_in", 0.95, map[string]string{}), strips, world, published())
	require.True(t, centerState(t, h).Identified)
	h.World(world)
	return h
}

// checkedIn is Toronto Centre, judging with model, called by an aircraft at
// world that has just checked in.
func checkedIn(t *testing.T, model contract.LanguageModel, strips contract.Strips, world contract.WorldView,
	stations contract.Stations) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: torontoAirspace(), Strips: strips, Airports: fields(), Stations: stations,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(world)
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)
	return h
}

// handedToApproach flies an arrival from its clearance to the position report
// after it, which hands it to the terminal controller, and returns that
// report's result.
func handedToApproach(t *testing.T, h *scenario.Harness) atcruntime.Result {
	t.Helper()
	// The arrival is cleared first; the handoff is the turn after it.
	_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	h.Advance(flown).World(near(38, 15000))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	return handed
}

// near puts the aircraft a given number of miles north-east of Hamilton.
func near(miles, altitudeFt float64) contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg:   hamilton.LatitudeDeg + miles/60,
		LongitudeDeg:  hamilton.LongitudeDeg,
		AltitudeFtMSL: altitudeFt, HeadingDeg: 180, GroundspeedKts: 440,
	}}
}

// The clearance is the procedure name and nothing else: its route and altitudes
// are printed on the chart the pilot already has.
func TestTheFiledArrivalIsCleared(t *testing.T) {
	h := arriving(t, filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(100, 34000))

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cleared via the TICAT one arrival.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback)
	assert.Equal(t, "TICAT1", centerState(t, h).Arrival)
}

// A clearance repeated without cause makes the pilot wonder what changed.
func TestTheArrivalIsClearedOnlyOnce(t *testing.T) {
	h := arriving(t, filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(100, 34000))
	_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	h.World(near(90, 30000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "cleared via")
	}
}

// A route that names no published arrival gets none, and neither does an
// aircraft still hundreds of miles out.
func TestNoArrivalIsInvented(t *testing.T) {
	for name, at := range map[string]struct {
		strips contract.Strips
		world  contract.WorldView
	}{
		"the route names no arrival":    {filedTo("DCT TUKIR Q806 ILUSI"), near(100, 34000)},
		"the field does not publish it": {filedTo("DCT SOMETHING9"), near(100, 34000)},
		"still a long way out":          {filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(300, 38000)},
		"no route on the strip at all":  {filedTo(""), near(100, 34000)},
	} {
		t.Run(name, func(t *testing.T) {
			h := arriving(t, at.strips, at.world)
			result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			if result.Transmission != nil {
				assert.NotContains(t, result.Transmission.Text, "cleared via")
			}
			assert.Empty(t, centerState(t, h).Arrival)
		})
	}
}

// An aircraft on the ground is not flying an arrival, however close its
// destination is.
func TestNoArrivalForAnAircraftOnTheGround(t *testing.T) {
	parked := near(50, 600)
	parked.Ownship.OnGround = true
	parked.Ownship.GroundspeedKts = 0
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Strips: filedTo("DCT TUKIR Q806 ILUSI TICAT1"),
		Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(parked)

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_aircraft_on_the_ground", result.NoActionReason)
	assert.Empty(t, centerState(t, h).Arrival)
}

// An arrival goes to the approach control its destination publishes, not to
// whoever owns the volume it is flying through. Where the airspace file draws
// no terminal area, the boundary alone would skip the controller that sequences
// it.
func TestAnArrivalIsHandedToItsDestinationsApproach(t *testing.T) {
	h := arriving(t, filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(100, 34000))
	// The arrival first.
	_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	h.Advance(flown).World(near(40, 16000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Terminal")
	assert.Contains(t, result.Transmission.Text, "one one niner point seven")
	assert.Equal(t, "approach", centerState(t, h).HandedTo)

	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"callsign":"TEST123"`)
}

// A field with no approach control published is not handed to the tower from
// forty miles out, because that is still the centre's airspace.
func TestAFieldWithNoApproachControlIsLeftToTheBoundary(t *testing.T) {
	bare := contract.StationsFunc(func(_ context.Context, airportID string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYHM_TWR", Facility: "CYHM", Role: contract.RoleTower, FrequencyHz: 125000000},
		}, nil
	})
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Strips: filedTo("DCT ILUSI TICAT1"),
		Airports: fields(), Stations: bare,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(near(40, 16000))
	_, err = h.Pilot(context.Background(), "centre, test one two three with you")
	require.NoError(t, err)

	// The arrival is cleared first; a handoff would be the turn after it.
	for range 2 {
		result, err := h.Advance(flown).World(near(40, 16000)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "contact")
		}
	}
	assert.Empty(t, centerState(t, h).HandedTo)
}

// For a field with no approach control the centre is the approach controller,
// and hands the arrival to the tower close in.
func TestAnArrivalToAFieldWithNoApproachIsHandedToTheTowerOnFinal(t *testing.T) {
	bare := contract.StationsFunc(func(_ context.Context, airportID string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYHM_TWR", Facility: "CYHM", Name: "HAMILTON", Role: contract.RoleTower, FrequencyHz: 125000000},
		}, nil
	})
	h := arrivingWith(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000), bare)
	_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	h.Advance(flown).World(near(15, 5500))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Hamilton Tower one two five point zero")
	assert.NotContains(t, result.Transmission.Text, "remain this frequency")
	assert.Equal(t, "tower", centerState(t, h).HandedTo)
}

// Two approach positions on one frequency are two sectors of one facility,
// reached on one channel, so there is no ambiguity about what to say.
func TestTwoPositionsOnOneChannelAreOneChannel(t *testing.T) {
	twoSectors := contract.StationsFunc(func(_ context.Context, _ string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYHM_APP", Facility: "CYHM", Name: "Toronto Terminal APP",
				Role: contract.RoleApproach, FrequencyHz: 119700000},
			{ID: "CYHM_APP_2", Facility: "CYHM", Name: "Toronto Terminal DEP",
				Role: contract.RoleApproach, FrequencyHz: 119700000},
		}, nil
	})
	h := arrivingWith(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000), twoSectors)
	result := handedToApproach(t, h)
	assert.Contains(t, result.Transmission.Text, "one one niner point seven")
}

// With two channels for one role and nothing to say which sector works the
// aircraft, the first published is named. Every frequency a field publishes for
// a role reaches that role, so either is right, and an arrival sent to
// "approach" with no number would have to find one on a chart.
func TestTwoApproachChannelsGetTheFirstPublished(t *testing.T) {
	twoChannels := contract.StationsFunc(func(_ context.Context, _ string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYHM_APP", Facility: "CYHM", Name: "Toronto Terminal APP",
				Role: contract.RoleApproach, FrequencyHz: 119700000},
			{ID: "CYHM_APP_2", Facility: "CYHM", Name: "Toronto Terminal North",
				Role: contract.RoleApproach, FrequencyHz: 124500000},
		}, nil
	})
	h := arrivingWith(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000), twoChannels)
	result := handedToApproach(t, h)
	assert.Contains(t, result.Transmission.Text, "one one niner point seven",
		"the first published")
	assert.Equal(t, "approach", centerState(t, h).HandedTo)
}

// arrivingWith is arriving, with a position directory of the scenario's own.
func arrivingWith(t *testing.T, strips contract.Strips, world contract.WorldView, stations contract.Stations) *scenario.Harness {
	t.Helper()
	h := checkedIn(t, judging("check_in", 0.95, map[string]string{}), strips, world, stations)
	h.World(world)
	return h
}

// Controller state is private to a role and a flight, not to a position, so
// every centre a flight crosses shares it. A handoff recorded by one centre
// must not stop the next one from handing the aircraft on.
func TestTheCentreTakingAFlightOnIsNotBoundByTheLastOnesHandoff(t *testing.T) {
	// Montreal works the flight first while it is in Toronto's airspace, so the
	// first thing that happens is the handoff between them.
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Strips: filedTo("DCT TUKIR Q806 ILUSI TICAT1"),
		Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	// Montreal has a channel of its own: two centres on one channel would be
	// treated as one position.
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: 132450000,
	})
	h.Tune(132450000).World(near(100, 34000))
	handed, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Toronto")
	require.Equal(t, "center", centerState(t, h).HandedTo,
		"the state now says this flight has been handed on")

	// Toronto identifies the aircraft, and the arrival and the approach handoff
	// are both still to come.
	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(near(40, 16000))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)

	h.Advance(flown).World(near(40, 16000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "the next centre could do nothing at all")
	assert.Contains(t, result.Transmission.Text, "cleared via the TICAT one arrival")

	h.Advance(flown).World(near(38, 15000))
	result, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Terminal")
}

// One position still does not hand the same aircraft on twice.
func TestAPositionDoesNotHandTheSameAircraftOnTwice(t *testing.T) {
	h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
	first := handedToApproach(t, h)
	require.Contains(t, first.Transmission.Text, "contact Toronto Terminal")

	h.Advance(30 * time.Second).World(near(37, 14500))
	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "contact Toronto Terminal")
	}
}

// A pilot still here a minute after the handoff is told again, and at most
// twice more.
func TestAHandoffThePilotDidNotTakeIsSaidAgain(t *testing.T) {
	h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
	first := handedToApproach(t, h)
	require.Contains(t, first.Transmission.Text, "contact Toronto Terminal")

	for i, miles := range []float64{36, 34} {
		require.NoError(t, h.Played(context.Background()))
		h.Advance(time.Minute).World(near(miles, 14000))
		repeated, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		require.NotNil(t, repeated.Transmission, "repeat %d", i+1)
		assert.Equal(t, first.Transmission.Text, repeated.Transmission.Text)
	}
	require.NoError(t, h.Played(context.Background()))
	h.Advance(time.Minute).World(near(32, 13000))
	done, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if done.Transmission != nil {
		assert.NotContains(t, done.Transmission.Text, "contact Toronto Terminal")
	}
}

// An arrival is stepped down through whatever level it needs. The
// direction-of-flight table is for aircraft in cruise (FAA JO 7110.65 4-5-3).
func TestAnArrivalIsDescendedToAnEvenLevelEastbound(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "22000"}},
		{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "22000"}},
	}}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: torontoAirspace(), Strips: filedTo("TICAT1"),
		Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	eastbound := func(miles, altitudeFt float64) contract.WorldView {
		return contract.WorldView{Ownship: contract.AircraftState{
			LatitudeDeg: hamilton.LatitudeDeg, LongitudeDeg: hamilton.LongitudeDeg - miles/(60*0.73),
			AltitudeFtMSL: altitudeFt, HeadingDeg: 90, GroundspeedKts: 440,
		}}
	}
	h.Tune(centreChannel).World(eastbound(300, 33000))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)

	// Cruising three hundred miles out, the table applies.
	far, err := h.Pilot(context.Background(), "request flight level two two zero")
	require.NoError(t, err)
	require.NotNil(t, far.Transmission)
	assert.Contains(t, far.Transmission.Text, "wrong direction")

	// Sixty miles out and descending, it does not.
	h.World(eastbound(60, 27000))
	near, err := h.Pilot(context.Background(), "request flight level two two zero")
	require.NoError(t, err)
	require.NotNil(t, near.Transmission)
	assert.Contains(t, near.Transmission.Text, "descend and maintain flight level two two zero")
}

// Center plans the descent rather than waiting to be asked, and starts it once.
func TestCenterStartsAnArrivalDownOnAProfile(t *testing.T) {
	h := arriving(t, filedTo("TICAT1"), near(145, 34000))
	cleared, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "TICAT one arrival")

	early, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, early.Transmission, "a hundred and forty-five miles out is before the profile")

	// Down to ten thousand by the fifty-mile handoff is twenty-four thousand
	// feet, or seventy-two miles at three miles to the thousand, plus the miles
	// flown while the instruction is said.
	h.World(near(120, 34000))
	down, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, down.Transmission)
	assert.Equal(t, "TEST123, descend and maintain one zero thousand.", down.Transmission.Text)
	assert.True(t, down.Transmission.RequiresReadback)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 10000, centerState(t, h).Assigned.AltitudeFt)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "descend and maintain")
	}
}

// The arrival to expect is already on the strip, so the pilot is told it well
// before it is cleared.
func TestTheFiledArrivalIsWhatThePilotIsToldToExpect(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"expected_arrival"},
		preface: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}
	h := checkedIn(t, model, filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(200, 34000), published())

	heard, err := h.Pilot(context.Background(), "which arrival are we expecting today")
	require.NoError(t, err)
	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, "TEST123, expect the TICAT one arrival.", answered.Text)
	assert.Empty(t, centerState(t, h).Arrival, "telling them what to expect clears nothing")
}

// The landing runway is not Center's to answer: approach assigns it and the
// field's ATIS broadcasts it (FAA JO 7110.65 4-7-10). The question is
// recognised and referred.
func TestARunwayQuestionIsReferredToApproachAndTheATIS(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"landing_runway"},
		preface: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}
	h := checkedIn(t, model, filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(200, 34000), published())

	heard, err := h.Pilot(context.Background(), "which runway are we expecting today")
	require.NoError(t, err)
	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, "TEST123, Toronto Terminal will assign your runway, check the ATIS.", answered.Text)
	assert.NotContains(t, answered.Text, "runway two", "Center names no runway")
}

// A pilot already handed on who says the frequency back or signs off is not
// making a call, however the model labels it, and must not reach the slower
// open-question answer.
func TestTheGoodbyeAfterTheHandoffIsNotACall(t *testing.T) {
	calls := 0
	checkIn := judging("check_in", 0.95, map[string]string{})
	remark := judging("off_procedure", 0.9, map[string]string{})
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls++
		if calls == 1 {
			return checkIn.Invoke(ctx, request)
		}
		return remark.Invoke(ctx, request)
	})
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: torontoAirspace(), Strips: filedTo("DCT TUKIR Q806 ILUSI TICAT1"),
		Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(near(100, 34000))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)
	_, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	h.Advance(flown).World(near(40, 16000))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Toronto Terminal")

	goodbye, err := h.Pilot(context.Background(), "One 9.7, good day.")
	require.NoError(t, err)
	assert.Nil(t, goodbye.Transmission, "nothing said to a pilot on their way out")
	assert.Equal(t, "center_handed_on", goodbye.NoActionReason)
}

// With no strip, the plan the pilot filed says where the aircraft is going.
func TestWithNoStripTheFiledPlanIsTheArrival(t *testing.T) {
	plans := contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Destination: "CYHM", Route: "DCT TUKIR Q806 ILUSI TICAT1"}, true, nil
	})
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Plans: plans, Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(near(100, 34000))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)

	result, err := h.World(near(100, 34000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cleared via the TICAT one arrival.", result.Transmission.Text)
}

// A plan with a destination and no route is still an arrival. The console's own
// flights file from the timetable, which has no routes.
func TestAnArrivalThatFiledNoRouteIsStillDescended(t *testing.T) {
	plans := contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Destination: "cyhm"}, true, nil
	})
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Plans: plans, Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(near(120, 34000))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)

	var said []string
	for range 4 {
		result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			said = append(said, result.Transmission.Text)
		}
	}
	t.Log(said)
	assert.Contains(t, said, "TEST123, descend and maintain one zero thousand.")
}
