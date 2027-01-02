package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The places LXJ270 and DAL515 reported in klax/10: eight miles apart at 15:18:37, when
// the loss of separation was a minute and a half away, and at 15:19:05, when it was one.
// DAL515 is put 400 feet higher at the first, because there the two missed five miles by
// less than a tenth.
var (
	lxj270     = flyingAt{latitude: 33.90647, longitude: -118.49924, feet: 13000, track: 228.8, knots: 342}
	dal515     = flyingAt{latitude: 33.83035, longitude: -118.63641, feet: 9500, track: 143, knots: 250, fpm: 2000}
	lxj270Near = flyingAt{latitude: 33.87721, longitude: -118.53932, feet: 13000, track: 227, knots: 343}
	dal515Near = flyingAt{latitude: 33.8055, longitude: -118.61144, feet: 10030, track: 142.6, knots: 252, fpm: 2000}
)

type flyingAt struct{ latitude, longitude, feet, track, knots, fpm float64 }

// withTraffic is what an aircraft that called at a level, and was then given another where
// one is named, is told with the traffic there. Traffic has the level a position gave it.
func withTraffic(t *testing.T, own flyingAt, calledAt, givenTo string, traffic flyingAt, trafficID string, trafficTo int, station string) string {
	t.Helper()
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: trafficID, AltitudeFt: trafficTo, Role: contract.RoleCenter, Station: station,
		At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	centre := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": calledAt}},
			requesting(givenTo),
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": givenTo}},
		}},
		Levels: book,
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return centre, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(centre)
	h.Tune(centreChannel)

	// It calls, and is given its level, with nobody near.
	view := contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: own.latitude, LongitudeDeg: own.longitude,
		AltitudeFtMSL: own.feet, HeadingDeg: own.track, GroundspeedKts: own.knots, VerticalSpeedFpm: own.fpm}}
	h.World(view)
	said := []string{"center, with you"}
	if givenTo != "" {
		said = append(said, "request flight level three five zero", "climb and maintain flight level three five zero, test one two three")
	}
	for _, words := range said {
		_, err = h.Pilot(context.Background(), words)
		require.NoError(t, err)
	}
	require.True(t, centerState(t, h).Identified)

	view.Tracks = []contract.Track{{
		ID: "participant:" + trafficID, FlightID: trafficID, Class: contract.TrackParticipant, AircraftType: "A21N",
		LatitudeDeg: traffic.latitude, LongitudeDeg: traffic.longitude, AltitudeFtMSL: traffic.feet,
		GroundTrackDeg: traffic.track, GroundspeedKts: traffic.knots, VerticalSpeedFpm: traffic.fpm, Motion: contract.MotionMoving,
	}}
	result, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission == nil {
		return ""
	}
	return result.Transmission.Text
}

// LXJ270, level at 13,000 feet, was climbed to 15,000 for DAL515, which was climbing
// through both. They met there.
func TestAnAircraftIsNotClimbedIntoTheWayOfTrafficThatIsClimbing(t *testing.T) {
	said := withTraffic(t, lxj270, "13000", "", dal515, "z-dal515", 35000, "CZUL_CTR")
	assert.Contains(t, said, "traffic, twelve o'clock", "it is called all the same")
	assert.NotContains(t, said, "maintain")
}

// DAL515 is the one that is stopped, under the other, with a minute left.
func TestTheTrafficIsStoppedInsteadWithAMinuteLeft(t *testing.T) {
	said := withTraffic(t, dal515Near, "10000", "35000", lxj270Near, "a-lxj270", 13000, "CZUL_CTR")
	assert.Contains(t, said, "climb and maintain one one thousand")
}

// The level above is given as before where the traffic stops short of it, and where
// another position works the traffic and this one cannot stop it.
func TestALevelTheTrafficWillNotReachIsStillGiven(t *testing.T) {
	assert.Contains(t, withTraffic(t, lxj270, "13000", "", dal515, "z-dal515", 13000, "CZUL_CTR"), "climb and maintain one four thousand")
	assert.Contains(t, withTraffic(t, lxj270, "13000", "", dal515, "z-dal515", 35000, "CZUL_APP"), "climb and maintain one four thousand")
}
