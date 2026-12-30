package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// denverTurning is a departure taxiing to 25 at Denver down Golf, a kilometre long. The runways in use and the wind can be changed.
type denverTurning struct {
	*scenario.Harness
	zones *authority
	inUse contract.RunwayInUse
	wind  *contract.Wind
	// asks is what the pilot is read as asking of the taxi.
	asks map[string]string
}

func onGolfFor25(t *testing.T) *denverTurning {
	t.Helper()
	body, err := os.ReadFile("testdata/kden_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	d := &denverTurning{zones: newAuthority(), inUse: contract.RunwayInUse{Runway: "25"},
		wind: &contract.Wind{DirectionDeg: 340, SpeedKts: 12}, asks: map[string]string{}}
	d.Harness, err = scenario.New(ground.New(ground.Dependencies{
		Model: judging("taxi_request", 0.95, d.asks), Zones: d.zones,
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) { return d.inUse, true, nil }),
		Weather: contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
			if d.wind == nil {
				return contract.Observation{}, false, nil
			}
			return contract.Observation{Station: station, ObservedAt: scenarioNow, Wind: *d.wind}, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil }),
	}))
	require.NoError(t, err)
	d.Flight(contract.FlightView{ID: "UAL480", Callsign: "UAL480"})
	d.Station(contract.StationView{ID: "KDEN_GND", Facility: "KDEN", FrequencyHz: groundChannel})
	d.Tune(groundChannel)
	// Coming on to Golf from the north-east.
	taxiing := standingAt(39.852095, -104.683230)
	taxiing.Ownship.HeadingDeg, taxiing.Ownship.GroundspeedKts = 253, 15
	_, err = d.World(taxiing).Pilot(t.Context(), "Ground, request taxi")
	require.NoError(t, err)
	require.Equal(t, "25", groundState(t, d.Harness).Taxi.Destination)
	require.Contains(t, groundState(t, d.Harness).Taxi.Path, "n468", "down Golf")
	return d
}

// golfWith is the departure this far up Golf, with others standing at these latitudes.
func golfWith(own float64, others ...float64) contract.WorldView {
	world := standingAt(own, -104.684080)
	world.Ownship.HeadingDeg = 180
	for i, latitude := range others {
		id := "ahead-" + strconv.Itoa(i)
		world.Tracks = append(world.Tracks, contract.Track{ID: id, FlightID: id, Callsign: id, Class: contract.TrackParticipant,
			LatitudeDeg: latitude, LongitudeDeg: -104.684120, GroundTrackDeg: 180, OnGround: true, Motion: contract.MotionStopped})
	}
	return world
}

// line is aircraft a hundred metres apart from the hold line of 25 back, the last of them
// 130 metres ahead of a departure at 39.8501.
var line = []float64{39.8417, 39.8426, 39.8435, 39.8444, 39.8453, 39.8462, 39.8471, 39.8480, 39.8489}

// kept reports whether the departure keeps 25 after three reports. One that does not is
// taxiing to 34L, or waits for a way there: those behind it can hold the only taxiway.
func (d *denverTurning) kept(t *testing.T, world contract.WorldView) bool {
	t.Helper()
	for _, ahead := range world.Tracks {
		for _, zone := range contract.ZonesAlong("KDEN", ahead.FlightID, "taxi", time.Time{}, []string{"n467", "n468", "n393"}) {
			d.zones.give(zone)
		}
	}
	for range 3 {
		d.Advance(5 * time.Second)
		_, err := d.World(world).WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
	}
	taxi := groundState(t, d.Harness).Taxi
	moved := taxi.Destination == "34L" || taxi.ChangeWaits.Runway == "34L"
	require.True(t, moved || taxi.KeptFrom == "34L", "neither kept nor moved")
	return !moved
}

// At a simulated Denver the field turned at minute 60 with 13 aircraft in line for 35L. All
// were sent round the field to 25, which took 43 to over 100 minutes, and eight of them
// never took off.
func TestADepartureInLineKeepsItsRunwayThroughAChange(t *testing.T) {
	d := onGolfFor25(t)
	d.inUse.Runway = "34L"
	assert.True(t, d.kept(t, golfWith(39.850100, line...)))
	assert.True(t, d.kept(t, golfWith(39.850100, line[:5]...)), "the line moves up with a gap in it")

	d.wind = &contract.Wind{DirectionDeg: 80, SpeedKts: 12}
	assert.False(t, d.kept(t, golfWith(39.850100, line[:5]...)), "the wind has come round behind it")
}

func TestADepartureIsSentToTheNewRunwayUnlessItMayWaitForTheOldOne(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*denverTurning)
		ahead  []float64
	}{
		{"nobody ahead of it", func(*denverTurning) {}, nil},
		{"a gap in the line", func(*denverTurning) {}, append([]float64{line[0], line[1]}, line[7:]...)},
		{"the wind behind the old runway", func(d *denverTurning) { d.wind = &contract.Wind{DirectionDeg: 80, SpeedKts: 12} }, line},
		{"no report of the wind", func(d *denverTurning) { d.wind = nil }, line},
		{"landing on the other end of it", func(d *denverTurning) { d.inUse.Landing = []string{"07"} }, line},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := onGolfFor25(t)
			d.inUse.Runway = "34L"
			test.change(d)
			assert.False(t, d.kept(t, golfWith(39.850100, test.ahead...)))
		})
	}
}

func TestADepartureAtItsRunwayKeepsItWithNobodyAhead(t *testing.T) {
	d := onGolfFor25(t)
	d.inUse.Runway = "34L"
	assert.True(t, d.kept(t, golfWith(39.8436)))
}

func TestADepartureKeptInLineGetsTheNewRunwayWhenItAsks(t *testing.T) {
	d := onGolfFor25(t)
	d.inUse.Runway = "34L"
	require.True(t, d.kept(t, golfWith(39.8436)))

	d.asks["destination"] = "runway 34L"
	said, err := d.Pilot(t.Context(), "Ground, request taxi to runway three four left")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	taxi := groundState(t, d.Harness).Taxi
	assert.Equal(t, "34L", taxi.Destination)
	assert.Empty(t, taxi.KeptFrom)
}
