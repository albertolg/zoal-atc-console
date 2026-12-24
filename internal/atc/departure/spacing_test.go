package departure_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// engineClasses is the FAA's published engine class for the types these fly.
func engineClasses() contract.AircraftSizes {
	published := map[string]string{"A321": "jet", "DH8D": "turboprop", "C172": "piston"}
	return contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
		engine, found := published[strings.ToUpper(designator)]
		return contract.AircraftSize{WingspanFt: 100, Engine: engine}, found
	})
}

// overtakingJet is an A321 checked in and cleared to eight thousand, the climb
// read back.
func overtakingJet(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"},
	}, {
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	}, {
		Intent: "readback", Confidence: 0.95,
	}}, next...)}
	h := working(t, departure.Dependencies{
		Model: model, Airports: airports(), Airspace: terminal(), Sizes: engineClasses(),
	})
	world := out(4, 45, 2500)
	world.Ownship.AircraftType = "A321"
	h.World(world)
	_, err := h.Pilot(context.Background(), "departure, passing two thousand for five thousand")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Identified)
	_, err = h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "climb eight thousand, test one two three")
	require.NoError(t, err)
	require.Equal(t, 8000, departureState(t, h).Climb.AltitudeFt)
	return h
}

// closingOn is the jet eight miles out at four thousand, 280 knots on the
// ground and 270 indicated, with a leader ahead on its course at five thousand
// doing leaderKts: six miles ahead and closing, four and a half minutes from
// three miles at forty knots of closure.
func closingOn(leaderKts float64, aheadMiles float64) contract.WorldView {
	world := out(8, 45, 4000)
	world.Ownship.AircraftType = "A321"
	world.Ownship.GroundspeedKts = leaderKts + 40
	world.Ownship.IndicatedAirspeedKts = 270
	world = alongside(world, "leader", 46, aheadMiles, 5000)
	world.Tracks[0].AircraftType = "DH8D"
	world.Tracks[0].GroundTrackDeg = 45
	world.Tracks[0].GroundspeedKts = leaderKts
	return world
}

// blocked has the jet at 4,500 and every level this position could stop it at
// taken by traffic two miles off its right side, so no altitude separates it.
func blocked(world contract.WorldView) contract.WorldView {
	world.Ownship.AltitudeFtMSL = 4500
	for _, feet := range []float64{4000, 3000, 2000, 1000} {
		world = alongside(world, "below-"+strings.Repeat("x", int(feet/1000)), 135, 2, feet)
		last := &world.Tracks[len(world.Tracks)-1]
		last.GroundTrackDeg = 315
		last.GroundspeedKts = 120
	}
	return world
}

// Out of CYUL AC21 left three miles behind a DH8D on the same course and was a
// mile behind it at Departure's first look. Closing, the first remedy is an
// altitude: stopped a thousand feet below the leader, which is separated
// however fast it closes (FAA JO 7110.65 4-5-1).
func TestAnOvertakingDepartureIsStoppedBelowTheLeader(t *testing.T) {
	h := overtakingJet(t)

	result, err := h.World(closingOn(180, 6)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, maintain four thousand.", result.Transmission.Text)
	assert.True(t, result.Transmission.RequiresReadback)
	assert.Equal(t, 4000, departureState(t, h).Climb.AltitudeFt)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "maintain four thousand", "one remedy per encounter")
	}
}

// With no altitude clear, the follower is slowed to the leader's speed where an
// assignable one does that: a jet is never assigned less than 230 knots on
// departure (5-7-3).
func TestWithNoLevelClearTheFollowerIsSlowed(t *testing.T) {
	h := overtakingJet(t)

	result, err := h.World(blocked(closingOn(260, 6))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// 260 knots over the ground is about 238 indicated at 4,500 feet, and a
	// speed is assigned in tens, down.
	assert.Equal(t, "TEST123, reduce speed to two three zero.", result.Transmission.Text)
	speed := departureState(t, h).Speed
	require.NotNil(t, speed)
	assert.Equal(t, 230, speed.Kts)
}

// A leader slower than any speed a jet may be given is not fixed by a speed,
// and the jet is turned away from the side it is on: "vector for spacing"
// (5-6-2), magnetic, thirty degrees.
func TestALeaderTooSlowToMatchIsAVectorForSpacing(t *testing.T) {
	h := overtakingJet(t)

	result, err := h.World(blocked(closingOn(180, 6))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	// 45 true, thirty left, 13.5 west variation: 28.5 magnetic, assigned 030.
	assert.Equal(t, "TEST123, turn left heading zero three zero, vector for spacing.", result.Transmission.Text)
	vector := departureState(t, h).Vector
	require.NotNil(t, vector)
	assert.Equal(t, "leader", vector.Spacing)
}

// A speed restriction is taken off once the leader is no longer a factor,
// because one nobody cancels is flown into the next controller's airspace.
func TestASpeedRestrictionIsTakenOffWhenTheLeaderIsNoLongerAFactor(t *testing.T) {
	h := overtakingJet(t, judgementStub{Intent: "readback", Confidence: 0.95})
	_, err := h.World(blocked(closingOn(260, 6))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "reduce speed two four zero, test one two three")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Speed.ReadBack)

	spaced := blocked(closingOn(260, 7))
	spaced.Ownship.GroundspeedKts = 260
	result, err := h.World(spaced).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, resume normal speed.", result.Transmission.Text)
}

// Following at its own speed is not overtaking, and a leader a thousand feet
// above the level this aircraft is cleared to is separated already.
func TestNoRemedyWhereNothingIsClosing(t *testing.T) {
	for name, world := range map[string]contract.WorldView{
		"same speed": func() contract.WorldView {
			view := closingOn(180, 6)
			view.Ownship.GroundspeedKts = 185
			return view
		}(),
		"a thousand feet above the assigned level": func() contract.WorldView {
			view := closingOn(180, 6)
			view.Tracks[0].AltitudeFtMSL = 9000
			return view
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			h := overtakingJet(t)
			result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			if result.Transmission != nil {
				text := result.Transmission.Text
				assert.False(t, strings.Contains(text, "maintain") || strings.Contains(text, "speed") ||
					strings.Contains(text, "spacing"), text)
			}
		})
	}
}

// A speed the pilot never heard is not being flown, and this position must
// not believe it is.
func TestASpeedTheAircraftNeverHeardIsWithdrawn(t *testing.T) {
	h := overtakingJet(t)
	_, err := h.World(blocked(closingOn(260, 6))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	issued := departureState(t, h).Speed.ID

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued, Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Equal(t, "departure_speed_not_delivered", result.NoActionReason)
	assert.Nil(t, departureState(t, h).Speed)
}
