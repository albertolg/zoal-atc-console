package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohare is the whole of O'Hare as the global scenery has it.
func ohare(t *testing.T) contract.Surface {
	t.Helper()
	body, err := os.ReadFile("testdata/kord_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	return surface
}

// ohareDeparture is Ground at O'Hare with one aircraft at its gate, departing
// from one runway.
func ohareDeparture(t *testing.T, zones contract.SurfaceZones, callsign, runway string) *scenario.Harness {
	t.Helper()
	surface := ohare(t)
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: &contract.AbsentModel{}, Zones: zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: runway}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Flight(contract.FlightView{ID: callsign, Callsign: callsign})
	h.Station(contract.StationView{ID: "KORD_GND", Facility: "KORD", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// The four aircraft pushed back between Terminal 1's concourses in 40 seconds at a
// simulated O'Hare, where they were recorded at their gates, in the order they went.
var (
	ual436  = parked{"UAL436", 41.980368, -87.906936, 109.7}
	ual2802 = parked{"UAL2802", 41.978794, -87.907268, 98.6}
	eny3634 = parked{"ENY3634", 41.974985, -87.908767, 161}
	skw4996 = parked{"SKW4996", 41.981715, -87.906142, 180.7}
	// edv5029 was held at the next gate to SKW4996 for the rest of the run.
	edv5029 = parked{"EDV5029", 41.981945, -87.905174, 180}
)

type parked struct {
	callsign        string
	lat, lon, faces float64
}

func (p *parked) world() contract.WorldView {
	world := standingAt(p.lat, p.lon)
	world.Ownship.HeadingDeg = p.faces
	return world
}

// pushed asks for the push and is given it, and answers the aircraft where the push
// leaves it, as another aircraft sees it.
func pushed(t *testing.T, h *scenario.Harness, from parked) contract.Track {
	t.Helper()
	approved, err := h.World(from.world()).Press(t.Context(), "pushback")
	require.NoError(t, err)
	push := pushbackElement(t, approved.Transmission)
	end := push.Route[len(push.Route)-1]
	return contract.Track{
		ID: from.callsign, FlightID: from.callsign, Callsign: from.callsign, AircraftType: "B738",
		Class: contract.TrackParticipant, Actor: contract.ActorAircraft, Identification: contract.IdentificationReported,
		Source: contract.SourceReported, Accuracy: contract.AccuracyPrecise, ObservedAt: scenarioNow,
		LatitudeDeg: end.LatitudeDeg, LongitudeDeg: end.LongitudeDeg, GroundTrackDeg: *push.FacingDeg,
		OnGround: true, Motion: contract.MotionStopped,
	}
}

// At a simulated O'Hare SKW4996, UAL2802 and EDV5029 were faced away from the
// runway, because the other way was more than a right angle from the way they were
// pushed. The way they faced was up to three kilometres longer, and into each other.
func TestAPushFacesTheShortWayWhicheverSideOfItsStandThatIs(t *testing.T) {
	for _, from := range []struct {
		parked
		facing float64
	}{{skw4996, 90}, {ual2802, 9}, {edv5029, 90}, {ual436, 0}, {eny3634, 10}} {
		t.Run(from.callsign, func(t *testing.T) {
			at := pushed(t, ohareDeparture(t, newAuthority(), from.callsign, "27L"), from.parked)
			off := at.GroundTrackDeg - from.facing
			if off > 180 {
				off -= 360
			}
			assert.InDelta(t, 0, off, 2)
		})
	}
}

// The recorded standoff. UAL436 asked for its taxi while the three pushed after it
// stood round it, and was still there when the run ended 48 minutes later.
func TestAircraftPushedIntoOneLaneCanAllLeaveIt(t *testing.T) {
	zones := newAuthority()
	order := []parked{ual436, ual2802, eny3634, skw4996}
	flights := map[string]*scenario.Harness{}
	var standing []contract.Track
	for _, from := range order {
		h := ohareDeparture(t, zones, from.callsign, "27L")
		flights[from.callsign] = h
		standing = append(standing, pushed(t, h, from))
	}

	// Each asks again as the others go, until nobody more can.
	for left := len(standing) + 1; left > len(standing); {
		left = len(standing)
		for i, track := range standing {
			world := standingAt(track.LatitudeDeg, track.LongitudeDeg)
			world.Ownship.HeadingDeg = track.GroundTrackDeg
			world.Tracks = standing
			h := flights[track.FlightID]
			_, err := h.World(world).Press(t.Context(), "taxi_departure")
			require.NoError(t, err)
			if groundState(t, h).Taxi != nil {
				require.NoError(t, zones.Release(t.Context(), "KORD", track.FlightID), "gone")
				standing = append(append([]contract.Track{}, standing[:i]...), standing[i+1:]...)
				break
			}
		}
	}
	assert.Empty(t, standing, "everybody taxied out")
}
