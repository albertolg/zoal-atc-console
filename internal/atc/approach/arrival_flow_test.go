package approach_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The scenarios of A86: Washington National on 13 December, one final fed from
// both sides.

// another is a second arrival, placed as relativeTo places the first.
func another(outboundNM, leftNM, headingTrue, altitudeFt float64) contract.Track {
	own := relativeTo(outboundNM, leftNM, headingTrue, altitudeFt).Ownship
	return contract.Track{
		ID: "participant:ai:RPA4342", FlightID: "ai:RPA4342", Callsign: "RPA4342", AircraftType: "E75L",
		Class: contract.TrackParticipant, LatitudeDeg: own.LatitudeDeg, LongitudeDeg: own.LongitudeDeg,
		AltitudeFtMSL: altitudeFt, GroundTrackDeg: headingTrue, GroundspeedKts: own.GroundspeedKts, Motion: contract.MotionMoving,
	}
}

func with(view contract.WorldView, tracks ...contract.Track) contract.WorldView {
	view.Tracks = tracks
	return view
}

// levelsAt is the shared record of assigned levels, as a fixture writes it.
type levelsAt map[string]contract.LevelAssignment

func (l levelsAt) Assign(_ context.Context, assignment contract.LevelAssignment) error {
	l[assignment.FlightID] = assignment
	return nil
}

func (l levelsAt) Assigned(_ context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	assigned, found := l[flightID]
	return assigned, found, nil
}

// vectoredArrival is an arrival asked onto the ILS 08R with the levels everybody was
// given, its first vector read back.
func vectoredArrival(t *testing.T, world contract.WorldView, levels contract.Levels) (*scenario.Harness, string) {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R}
	h := working(t, approach.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95},
			{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
			{Intent: "readback", Confidence: 0.95},
		}},
		Stations: stations(), Weather: vfr(), Levels: levels,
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
	h.World(world)
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	vector, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, vector.Transmission, vector.NoActionReason)
	require.NoError(t, h.Played(context.Background()))
	_, err = h.Pilot(context.Background(), "roger")
	require.NoError(t, err)
	return h, vector.Transmission.Text
}

func observed(t *testing.T, h *scenario.Harness, world contract.WorldView) (string, *contract.Transmission) {
	t.Helper()
	result, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission == nil {
		t.Log(result.NoActionReason)
		return "", nil
	}
	return result.Transmission.Text, result.Transmission
}

// Two on opposite bases turn onto the final; they do not fly on through it at
// each other. Projected straight they pass a mile apart, and the other is
// called as traffic; flown the way they are going to be, there is nothing to
// say.
func TestArrivalsOnOppositeBasesAreNotAlerted(t *testing.T) {
	h, _ := vectoredArrival(t, relativeTo(5, 4, 279, 4000), nil)
	// Down the downwind until it is given its base.
	for outbound := 8.0; !approachState(t, h).Vectoring.Base; outbound += 2 {
		require.Less(t, outbound, 20.0, "never given a base")
		h.Advance(flown)
		if _, said := observed(t, h, relativeTo(outbound, 4, 259, 4000)); said == nil {
			continue
		}
		require.NoError(t, h.Played(context.Background()))
		_, err := h.Pilot(context.Background(), "roger")
		require.NoError(t, err)
	}
	h.Advance(flown)

	_, said := observed(t, h, with(relativeTo(12, 3.5, 169, 4000), another(11, -7, 349, 3200)))
	assert.Nil(t, said)
}

// The terminal minimum lost, and nobody in danger: worked as separation, said
// as an ordinary instruction or a traffic call (2-1-6 is unsafe proximity).
func TestALossThatIsNotUnsafeIsNotAnAlert(t *testing.T) {
	h, _ := vectoredArrival(t, relativeTo(5, 4, 279, 4000), nil)
	h.Advance(flown)
	// Overtaken on a parallel track two miles away at its own altitude.
	text, said := observed(t, h, with(relativeTo(8, 4, 279, 4000), another(8, 6, 277, 4000)))
	require.NotNil(t, said)
	assert.NotContains(t, text, "traffic alert")
	assert.NotContains(t, text, "immediately")
	assert.NotEqual(t, contract.CategorySafetyAlert, said.Category)
}

// One of a pair is worked, not both: the one farther from the field.
func TestOneAircraftOfAPairIsWorked(t *testing.T) {
	for name, tc := range map[string]struct {
		station string
		worked  bool
	}{
		"both on this position":          {"CYOW_APP", false},
		"the other is somebody else's":   {"CYOW_TWR", true},
		"nobody has given it a level":    {"", true},
		"the other is at another sector": {"CYOW_APP_2", true},
	} {
		t.Run(name, func(t *testing.T) {
			levels := levelsAt{}
			h, _ := vectoredArrival(t, relativeTo(5, 4, 279, 3000), levels)
			h.Advance(flown)
			if tc.station != "" {
				levels["ai:RPA4342"] = contract.LevelAssignment{FlightID: "ai:RPA4342", AltitudeFt: 3000, Role: contract.RoleApproach, Station: tc.station}
			}
			observed(t, h, with(relativeTo(8, 4, 279, 3000), another(9.5, 6, 277, 3000)))
			assert.Equal(t, tc.worked, len(approachState(t, h).AlertedTracks) == 1)
		})
	}
}

// A real alert goes ahead of the queue, and its level is read back.
func TestAnAlertWithALevelIsReadBack(t *testing.T) {
	h := onTheILS(t)
	_, alert := observed(t, h.Advance(flown), besideOnFinal(14, 4400, 3700))
	require.NotNil(t, alert)
	assert.Equal(t, contract.CategorySafetyAlert, alert.Category)
	assert.True(t, alert.RequiresReadback)
	assert.False(t, alert.StaleAt.IsZero(), "an alert about where the traffic was is no alert")
}

// The base waited six and a half minutes for the channel, and was said then.
// It carries how long it is right for; never said, it is taken back, and the
// next report works out one from where the aircraft is, in the same place in
// line.
func TestAVectorNeverSaidIsWorkedOutAgain(t *testing.T) {
	ctx := context.Background()
	h, _ := vectoredArrival(t, relativeTo(8, 4, 279, 3000), nil)
	before := approachState(t, h)
	h.Advance(flown)
	_, base := observed(t, h, relativeTo(14, 4, 279, 3000))
	require.NotNil(t, base)
	require.True(t, approachState(t, h).Vectoring.Base)
	require.False(t, base.StaleAt.IsZero())
	assert.True(t, base.OwedSince.IsZero())

	// Waiting for the channel, nothing more is said.
	h.Advance(40 * time.Second)
	text, _ := observed(t, h, relativeTo(16, 4, 279, 3000))
	assert.Empty(t, text)

	_, err := h.Delivery(ctx, contract.DeliveryResult{TransmissionID: base.ID, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	state := approachState(t, h)
	assert.False(t, state.Vectoring.Base, "a turn nobody heard was never given")
	assert.Equal(t, before.Assigned.ID, state.Assigned.ID)
	assert.Equal(t, before.Assigned.HeadingDeg, state.Assigned.HeadingDeg)

	text, again := observed(t, h.Advance(5*time.Second), relativeTo(16.5, 4, 279, 3000))
	require.NotNil(t, again)
	assert.Contains(t, text, "heading")
	assert.True(t, approachState(t, h).Vectoring.Base)
	assert.True(t, again.OwedSince.Before(again.StaleAt.Add(-60*time.Second)), "it keeps the first one's place in line")
	require.NoError(t, h.Played(ctx))
	assert.Empty(t, approachState(t, h).Unheard)
}

// What a pilot was told on their own request stays said, whatever becomes of a
// traffic call made while it waited.
func TestAnAnswerToAPilotNeverGoesStale(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(8, 4, 279, 4000))
	vector, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, vector.Transmission)
	assert.True(t, vector.Transmission.StaleAt.IsZero())
	assert.Empty(t, approachState(t, h).Unheard)
}

// 5-9-1: a thousand feet between opposite bases. The one behind is held above,
// and has the rest when the one ahead is on final.
func TestTheSecondOfTwoOppositeArrivalsIsHeldAbove(t *testing.T) {
	ahead := another(9, -4, 279, 3000)
	h, vector := vectoredArrival(t, with(relativeTo(6, 4, 279, 6000), ahead), nil)
	assert.Contains(t, vector, "four thousand")
	state := approachState(t, h)
	require.Equal(t, 4000, state.Assigned.AltitudeFt)
	require.Equal(t, 3000, state.WantedFt)

	h.Advance(flown)
	text, _ := observed(t, h, with(relativeTo(9, 4, 279, 4000), another(13, -3, 9, 3000)))
	assert.NotContains(t, text, "three thousand", "still on the other base")

	text, _ = observed(t, h.Advance(flown), with(relativeTo(10, 4, 279, 4000), another(9, 0, 99, 3000)))
	assert.Contains(t, text, "descend and maintain three thousand")
}

// Both already at the altitude they join at: it is the base that waits.
func TestABaseWaitsForTheArrivalTurningInOpposite(t *testing.T) {
	h, _ := vectoredArrival(t, relativeTo(6, 4, 279, 3000), nil)
	h.Advance(flown)
	turning := with(relativeTo(13, 4, 279, 3000), another(13, -3, 9, 3000))
	observed(t, h, turning)
	assert.False(t, approachState(t, h).Vectoring.Base)
	observed(t, h.Advance(20*time.Second), with(relativeTo(14, 4, 279, 3000), another(9.5, 0, 99, 2900)))
	assert.True(t, approachState(t, h).Vectoring.Base, "the one ahead is on the final")
}

// RPA4342 flew through the final and on for seventeen minutes with nothing
// said. An arrival its vectors no longer bring anywhere is given new ones.
func TestAnArrivalThatMissedFinalIsTakenRound(t *testing.T) {
	h, _ := vectoredArrival(t, relativeTo(8, 4, 279, 3000), nil)
	h.Advance(flown)
	observed(t, h, relativeTo(14, 4, 279, 3000))
	require.True(t, approachState(t, h).Vectoring.Base)
	require.NoError(t, h.Played(context.Background()))

	// Through the final, nine miles the other side of it and going away.
	text, _ := observed(t, h.Advance(4*time.Minute), relativeTo(12.5, -9, 189, 3000))
	require.Contains(t, text, "heading")
	state := approachState(t, h)
	assert.Greater(t, approachTurn(state.Assigned.HeadingTrueDeg, 189), 60.0, "back toward the field: %s", text)
}

func approachTurn(a, b float64) float64 {
	d := a - b
	for d > 180 {
		d -= 360
	}
	for d < -180 {
		d += 360
	}
	if d < 0 {
		return -d
	}
	return d
}

// The base did not play in the cockpit. It stayed on record as given, so it was
// never given again, and the aircraft flew on down its downwind (A88, #1433).
func TestABaseTheCockpitDidNotPlayIsGivenAgain(t *testing.T) {
	for _, reason := range []string{"aircraft_speech_unavailable", "aircraft_reported_failure:timeout", "not_on_frequency"} {
		t.Run(reason, func(t *testing.T) {
			ctx := context.Background()
			h, _ := vectoredArrival(t, relativeTo(8, 4, 279, 3000), nil)
			before := approachState(t, h)
			_, base := observed(t, h.Advance(flown), relativeTo(14, 4, 279, 3000))
			require.NotNil(t, base)
			require.True(t, approachState(t, h).Vectoring.Base)

			_, err := h.Delivery(ctx, contract.DeliveryResult{TransmissionID: base.ID, Reason: reason})
			require.NoError(t, err)
			state := approachState(t, h)
			assert.False(t, state.Vectoring.Base, "a turn nobody heard was never given")
			assert.Equal(t, before.Assigned.ID, state.Assigned.ID)
			assert.Empty(t, state.Unheard)

			text, again := observed(t, h.Advance(5*time.Second), relativeTo(14.5, 4, 279, 3000))
			require.NotNil(t, again)
			assert.Contains(t, text, "heading")
			require.NoError(t, h.Played(ctx))
			assert.True(t, approachState(t, h).Vectoring.Base)
			assert.Zero(t, approachState(t, h).Unplayed)
		})
	}
}

// A cockpit that plays nothing is not sent the same turn for ever. It is given
// again once something has played there.
func TestACockpitThatPlaysNothingIsNotVectoredForEver(t *testing.T) {
	ctx := context.Background()
	h, _ := vectoredArrival(t, relativeTo(8, 4, 279, 3000), nil)
	h.Advance(flown)
	given, last := 0, ""
	for outbound := 14.0; outbound < 17; outbound += 0.5 {
		_, said := observed(t, h.Advance(10*time.Second), relativeTo(outbound, 4, 279, 3000))
		if said == nil {
			continue
		}
		given, last = given+1, said.ID
		_, err := h.Delivery(ctx, contract.DeliveryResult{TransmissionID: said.ID, Reason: "aircraft_speech_unavailable"})
		require.NoError(t, err)
	}
	assert.Equal(t, 2, given)
	assert.False(t, approachState(t, h).Vectoring.Base)

	_, err := h.Delivery(ctx, contract.DeliveryResult{TransmissionID: last + "-answer", Delivered: true})
	require.NoError(t, err)
	_, base := observed(t, h.Advance(10*time.Second), relativeTo(17.5, 4, 279, 3000))
	require.NotNil(t, base)
	assert.True(t, approachState(t, h).Vectoring.Base)
}

// The turn onto final, with the clearance in it, is the last there is. Not
// heard, it left the aircraft flying its base through the final: cleared on
// record where it was dropped as out of date, and where the cockpit did not
// play it, sent out again to start over.
func TestATurnOntoFinalNobodyHeardIsGivenAgain(t *testing.T) {
	for _, reason := range []string{contract.DeliveryStale, "aircraft_speech_unavailable"} {
		t.Run(reason, func(t *testing.T) {
			ctx := context.Background()
			h, _ := vectoredArrival(t, relativeTo(8, 4, 279, 3000), nil)
			observed(t, h.Advance(flown), relativeTo(14, 4, 279, 3000))
			require.NoError(t, h.Played(ctx))
			text, turn := observed(t, h.Advance(flown), relativeTo(14, 2.5, 189, 3000))
			require.NotNil(t, turn)
			require.Contains(t, text, "cleared ILS")

			_, err := h.Delivery(ctx, contract.DeliveryResult{TransmissionID: turn.ID, Reason: reason})
			require.NoError(t, err)
			state := approachState(t, h)
			require.Nil(t, state.Approach, "cleared for nothing it heard")
			require.True(t, state.Vectoring.Base, "still on the base it did hear")

			text, _ = observed(t, h.Advance(4*time.Second), relativeTo(14, 2.2, 189, 3000))
			assert.Contains(t, text, "cleared ILS")
		})
	}
}

// Word that a transmission failed settles it as surely as word that it played.
// Kept, every one that did not reach the cockpit stayed in this position's
// memory for the rest of the flight, which the state exploration found.
func TestADeliveryThatFailedIsNotKept(t *testing.T) {
	h, _ := vectoredArrival(t, relativeTo(8, 4, 279, 3000), nil)
	_, base := observed(t, h.Advance(flown), relativeTo(14, 4, 279, 3000))
	require.NotNil(t, base)
	require.NotEmpty(t, approachState(t, h).Unheard)
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: base.ID, Reason: "not_on_frequency"})
	require.NoError(t, err)
	assert.Empty(t, approachState(t, h).Unheard)
}
