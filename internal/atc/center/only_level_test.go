package center_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// onlyLevel is a strip whose one level is the whole flight's, with no cruise
// beside it.
func onlyLevel(altitudeFt int) *board { return departing(altitudeFt, 0) }

// checkInAt is what Toronto Centre, whose sky it is, answers an aircraft
// bound for Hamilton that has just been handed over.
func checkInAt(t *testing.T, strips contract.Strips, world contract.WorldView, handed *contract.CoordinationEvent, levels contract.Levels) string {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}),
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return highCentre, true, nil
		}),
		Strips: strips, Airports: fields(), Levels: levels,
	}))
	require.NoError(t, err)
	h.Station(highCentre)
	h.Tune(highCentre.FrequencyHz).World(world)
	if handed != nil {
		_, err = h.Coordination(context.Background(), *handed)
		require.NoError(t, err)
	}
	result, err := h.Pilot(context.Background(), "Toronto center, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "radar contact")
	return result.Transmission.Text
}

func stoppedByDepartureAt(altitudeFt int) *contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]any{"callsign": "TEST123", "altitudeFt": altitudeFt})
	return &contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter, Payload: payload,
	}
}

// RPA4768 out of Louisville, 26 December 2026: FL230 on the strip and no cruise
// beside it, stopped at four thousand by Departure and handed over at 3,724
// feet. It heard "radar contact" and flew to Chicago at four thousand.
func TestAnAircraftDepartureStoppedIsClimbedToTheOnlyLevelOnItsStrip(t *testing.T) {
	said := checkInAt(t, onlyLevel(23000), flying(-74, 3724, 90), stoppedByDepartureAt(4000), nil)
	assert.Equal(t, "TEST123, radar contact, climb and maintain flight level two three zero.", said)
}

// The next centre gives it too, where the last one handed the aircraft on
// without it.
func TestTheNextCentreClimbsItToo(t *testing.T) {
	handed := handedBy("CZUL_CTR", map[string]any{"callsign": "TEST123", "altitudeFt": 8000})
	said := checkInAt(t, onlyLevel(23000), flying(-74, 8000, 90), &handed, nil)
	assert.Contains(t, said, "climb and maintain flight level two three zero")
}

// The only level is bound by the rules any other is.
func TestTheOnlyLevelIsBoundedLikeAnyOther(t *testing.T) {
	t.Run("wrong for the direction of flight", func(t *testing.T) {
		said := checkInAt(t, onlyLevel(23000), flying(-74, 3724, 270), stoppedByDepartureAt(4000), nil)
		assert.Contains(t, said, "climb and maintain flight level two two zero")
	})
	t.Run("held by traffic", func(t *testing.T) {
		book := newLevelBook()
		require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
			FlightID: "dal114", AltitudeFt: 34000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
		}))
		said := checkInAt(t, onlyLevel(34000), participant(westbound(13000), "dal114", 270, 2, 13500, 270, 400), nil, book)
		assert.Equal(t, "TEST123, radar contact, unable flight level three four zero due traffic, expect higher.", said)
	})
}

// No level is given where the strip's is not one still to climb to.
func TestTheOnlyLevelIsNotAlwaysAClimb(t *testing.T) {
	descending := flying(-74, 15000, 90)
	descending.Ownship.VerticalSpeedFpm = -1500
	nearHamilton := flying(hamilton.LongitudeDeg+1.27, 11000, 90)
	nearHamilton.Ownship.LatitudeDeg = hamilton.LatitudeDeg
	vfr := onlyLevel(23000)
	vfr.strip.IFR, vfr.strip.DestinationICAO = false, ""
	handedDown := handedBy("CZUL_CTR", map[string]any{"callsign": "TEST123", "altitudeFt": 11000})
	for name, at := range map[string]struct {
		strips contract.Strips
		world  contract.WorldView
		handed *contract.CoordinationEvent
	}{
		"no strip":                     {&board{}, flying(-74, 3724, 90), stoppedByDepartureAt(4000)},
		"no level on the strip":        {onlyLevel(0), flying(-74, 3724, 90), stoppedByDepartureAt(4000)},
		"not an IFR clearance":         {vfr, flying(-74, 3724, 90), nil},
		"at the level, a little below": {onlyLevel(23000), flying(-74, 22900, 90), nil},
		"coming down":                  {onlyLevel(23000), descending, nil},
		"cleared to a level below it":  {onlyLevel(23000), flying(-74, 15000, 90), &handedDown},
		// Fifty-five miles from Hamilton, where the descent from FL230 has
		// begun, and level at the bottom of it.
		"already brought down for its destination": {onlyLevel(23000), nearHamilton, &handedDown},
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotContains(t, checkInAt(t, at.strips, at.world, at.handed, nil), "climb")
		})
	}
}

// ENY3398, the same day: descended to ten thousand feet by one centre and handed
// to the next ninety-seven miles from Chicago, with FL140 the only level on its
// strip. The level it was brought down to goes with the handoff, whether the
// centre planned the descent or the pilot asked for it.
func TestALevelTheLastCentreDescendedToIsNotClimbedBackFrom(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "20000"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "20000"}},
	}}
	last := enroute(t, model, onlyLevel(34000), flying(-79, 34000, 270))
	for _, words := range []string{"centre, test one two three with you", "request flight level two zero zero", "down to flight level two zero zero"} {
		_, err := last.Pilot(context.Background(), words)
		require.NoError(t, err)
	}
	last.World(flying(-81, 20000, 270))
	crossed, err := last.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, crossed.Coordination, 1)
	handed := contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleCenter, Payload: crossed.Coordination[0].Payload,
	}

	said := checkInAt(t, onlyLevel(34000), flying(-84, 20000, 270), &handed, nil)
	assert.NotContains(t, said, "climb")
}
