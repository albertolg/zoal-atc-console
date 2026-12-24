package tower_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// categories is Doc 8643's answer for the types these scenarios fly.
func categories() contract.WakeCategories {
	published := map[string]contract.WakeCategory{
		"A339": contract.WakeHeavy, "A388": contract.WakeSuper,
		"DH8D": contract.WakeMedium, "C172": contract.WakeLight,
	}
	return contract.WakeCategoriesFunc(func(_ context.Context, designator string) (contract.WakeCategory, bool) {
		category, found := published[strings.ToUpper(designator)]
		return category, found
	})
}

// departedAhead is an aircraft that has just departed 25, a number of miles out
// along its departure path.
func departedAhead(view contract.WorldView, miles float64, designator string) contract.WorldView {
	from, to := places["threshold25"], places["threshold07"]
	east := (to[1] - from[1]) * 60 * math.Cos(from[0]*math.Pi/180)
	north := (to[0] - from[0]) * 60
	length := math.Hypot(east, north)
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "ahead", Callsign: "AC24", AircraftType: designator, Class: contract.TrackParticipant,
		LatitudeDeg:   from[0] + north/length*miles/60,
		LongitudeDeg:  from[1] + east/length*miles/(60*math.Cos(from[0]*math.Pi/180)),
		AltitudeFtMSL: 3000, GroundspeedKts: 180, Motion: contract.MotionMoving,
		GroundTrackDeg: bearing("threshold25", "threshold07"),
	})
	return view
}

func holdingAs(designator string) contract.WorldView {
	view := at("holdshort25", true)
	view.Ownship.AircraftType = designator
	return view
}

func ottawaWithWake(t *testing.T) *scenario.Harness {
	t.Helper()
	return ottawaWithWakeHearing(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
}

func ottawaWithWakeHearing(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    model,
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(),
	})
}

// In the convoy replay AC23, an A330, was cleared for takeoff about thirty
// seconds after AC24, another A330, lifted off the same runway. A heavy behind
// a heavy needs four miles (7110.65 5-5-4); it waits on the runway for them.
func TestAHeavyWaitsForFourMilesBehindAHeavy(t *testing.T) {
	h := ottawaWithWakeHearing(t, readyThenReadsBack("25"))
	h.World(departedAhead(holdingAs("A339"), 2.5, "A339"))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
	assert.Equal(t, tower.ClearanceLineUp, towerState(t, h).Clearance.Kind)
	readsBackLineUp(t, h)

	// Still inside four miles: waiting.
	lined := departedAhead(at("threshold25", true), 3.5, "A339")
	lined.Ownship.AircraftType = "A339"
	still, err := h.World(lined).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission)
	assert.Equal(t, "tower_line_up_wake_turbulence", still.NoActionReason)

	// Past four: cleared.
	world := departedAhead(at("threshold25", true), 4.5, "A339")
	world.Ownship.AircraftType = "A339"
	cleared, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
}

// The minimum depends on both: a medium behind a heavy needs five, and behind a
// super a heavy needs six.
func TestTheMinimumIsTheLeaderAndTheFollowersCategories(t *testing.T) {
	for name, test := range map[string]struct {
		leader, follower string
		miles            float64
		waits            bool
	}{
		"medium 4.5 behind heavy":   {"A339", "DH8D", 4.5, true},
		"medium 5.5 behind heavy":   {"A339", "DH8D", 5.5, false},
		"heavy 5 behind super":      {"A388", "A339", 5, true},
		"light behind a medium":     {"DH8D", "C172", 3.5, false},
		"behind an unknown type":    {"ZZZZ", "A339", 3.5, false},
		"unknown type behind heavy": {"A339", "ZZZZ", 4.5, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := ottawaWithWake(t)
			h.World(departedAhead(holdingAs(test.follower), test.miles, test.leader))
			result, err := h.Pilot(context.Background(), "holding short two five, ready")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			if test.waits {
				assert.Contains(t, result.Transmission.Text, "line up and wait")
			} else {
				assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
			}
		})
	}
}

// AC21, a heavy, was cleared off 32 at Ottawa behind an E195, a medium, with
// nothing between them but the runway, and Departure's first two calls were the
// E195 at one mile and then a traffic alert. No wake minimum applies behind a
// medium, but radar separation between successive departures does: three miles
// on a common course, one mile where the leader has turned fifteen degrees or
// more away (FAA JO 7110.65 5-8-3).
func TestSuccessiveDeparturesAreRadarSeparated(t *testing.T) {
	for name, test := range map[string]struct {
		miles, turnedDeg float64
		altitudeFt       float64
		waits            bool
	}{
		// This field's 07/25 is about 1.65 miles long, and a leader still over
		// it is held for by runway separation whatever this rule says, so
		// every leader here is past the far end.
		"heavy 2 behind a medium on the same course":   {2, 0, 2200, true},
		"heavy 2.8 behind a medium on the same course": {2.8, 0, 3000, true},
		"heavy 3.5 behind a medium on the same course": {3.5, 0, 3500, false},
		"heavy 2 behind a medium turned twenty":        {2, 20, 2200, false},
		"crossing the departure path":                  {2, 90, 2200, false},
		"overflying the field well above":              {2, 0, 9000, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := ottawaWithWake(t)
			world := departedAhead(holdingAs("A339"), test.miles, "E195")
			world.Tracks[0].GroundTrackDeg = math.Mod(world.Tracks[0].GroundTrackDeg+test.turnedDeg, 360)
			world.Tracks[0].AltitudeFtMSL = test.altitudeFt
			h.World(world)
			result, err := h.Pilot(context.Background(), "holding short two five, ready")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			if test.waits {
				assert.Contains(t, result.Transmission.Text, "line up and wait")
			} else {
				assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
			}
		})
	}
}
