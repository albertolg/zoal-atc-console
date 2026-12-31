package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	denverElevationFt = 5434
	usa               = "USA United States"
)

// ual8100 is lined up on Denver's 34R behind UAL2269, as recorded 76 minutes into a
// simulated flight.
var ual8100 = contract.AircraftState{
	LatitudeDeg: 39.864684, LongitudeDeg: -104.687199, AltitudeFtMSL: denverElevationFt, HeadingDeg: 0.6,
	OnGround: true, AircraftType: "B738",
}

// ual2269 is the aircraft ahead of it, at a recorded place on its climb.
func ual2269(latitude, longitude, altitudeFt, kts, fpm, course float64) contract.Track {
	return contract.Track{
		ID: "track-UAL2269", FlightID: "UAL2269", Callsign: "UAL2269", AircraftType: "B738", Class: contract.TrackParticipant,
		LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: altitudeFt, GroundspeedKts: kts,
		VerticalSpeedFpm: fpm, GroundTrackDeg: course, Motion: contract.MotionMoving, OnGround: altitudeFt == denverElevationFt,
	}
}

// The recorded climb, by the seconds since it left the ground.
var (
	leaves34R  = ual2269(39.882945, -104.686987, 5436, 152.6, 232, 0.5)
	eightAfter = ual2269(39.888898, -104.686918, 5602, 168.6, 2000, 0.5) // 2,691 metres ahead, over the runway.
	after18    = ual2269(39.897173, -104.686828, 5936, 188.6, 2000, 0.4) // At the runway end.
	after24    = ual2269(39.902580, -104.686778, 6136, 200.6, 2000, 0.4) // 2.3 miles from the threshold.
	after38    = ual2269(39.916443, -104.685754, 6602, 228.6, 2000, 12.8)
)

// linedUpAtDenver is UAL8100 on 34R, its line-up read back, at a field in this country.
func linedUpAtDenver(t *testing.T, country string, wake contract.WakeCategories) *scenario.Harness {
	t.Helper()
	h := working(t, "KDEN", "KDEN_TWR", tower.Dependencies{
		Model: readyThenReadsBack("34R"), Runways: newAuthority(), Stations: stations(), Wake: wake,
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "KDEN", Name: "Denver Intl", Runways: []contract.Runway{{WidthFt: 150, Ends: []contract.RunwayEnd{
				{Ident: "16L", LatitudeDeg: 39.8970398, LongitudeDeg: -104.6868232},
				{Ident: "34R", LatitudeDeg: 39.8641071, LongitudeDeg: -104.6872056}}}}}, true, nil
		}),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "KDEN", Country: country, ElevationFt: denverElevationFt}, true, nil
		}),
	}).Flight(contract.FlightView{ID: "UAL8100", Callsign: "UAL8100"}).Tune(towerChannel)
	h.World(behindAtDenver(ual2269(39.880211, -104.687019, denverElevationFt, 141.5, 0, 0.5)))
	lined, err := h.Pilot(t.Context(), "ready for departure, runway three four right")
	require.NoError(t, err)
	require.Contains(t, lined.Transmission.Text, "line up and wait")
	_, err = h.Pilot(t.Context(), "runway three four right, line up and wait, united eighty-one hundred")
	require.NoError(t, err)
	require.True(t, towerState(t, h).Clearance.ReadBack)
	return h
}

func behindAtDenver(ahead contract.Track) contract.WorldView {
	return contract.WorldView{Ownship: ual8100, Tracks: []contract.Track{ahead}}
}

// silentAt is why UAL8100 is not cleared with UAL2269 there, or nothing where it is.
func silentAt(t *testing.T, h *scenario.Harness, ahead contract.Track) string {
	t.Helper()
	result, err := h.World(behindAtDenver(ahead)).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		require.Contains(t, result.Transmission.Text, "cleared for takeoff")
		return ""
	}
	return result.NoActionReason
}

const (
	stillOccupied = "tower_line_up_runway_still_occupied"
	tooClose      = "tower_line_up_wake_turbulence"
)

// UAL8100 waited for UAL2269 to pass the end of the runway, 18 seconds after it was in the
// air and 6,000 feet away (FAA JO 7110.65 3-9-6).
func TestADepartureClimbingAwayFarDownTheRunwayIsNotOnIt(t *testing.T) {
	sinking, low, slow := eightAfter, eightAfter, eightAfter
	sinking.VerticalSpeedFpm = -300
	low.AltitudeFtMSL = denverElevationFt + 60
	slow.LatitudeDeg, slow.GroundspeedKts = 39.876, 120 // 1,260 metres ahead, and 2,180 when the roll begins.
	near := slow
	near.LatitudeDeg = 39.870 // 590 metres ahead: 1,520 by then.
	for name, test := range map[string]struct {
		country string
		ahead   contract.Track
		because string
	}{
		"in the air and far enough":       {usa, eightAfter, tooClose},
		"far enough when the roll begins": {usa, slow, tooClose},
		"not far enough by then":          {usa, near, stillOccupied},
		"just leaving the ground":         {usa, leaves34R, stillOccupied},
		"not yet 100 feet up":             {usa, low, stillOccupied},
		"not climbing":                    {usa, sinking, stillOccupied},
		"under the Canadian order":        {"CAN Canada", eightAfter, stillOccupied},
		"at a field with no country":      {"", eightAfter, stillOccupied},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.because, silentAt(t, linedUpAtDenver(t, test.country, nil), test.ahead))
		})
	}
}

// UAL2269 is 2.3 miles from the threshold 24 seconds after it left the ground, and 3.1
// when the roll of one cleared then begins (7110.65 3-9-5, 5-5-4).
func TestTheThreeMilesBehindADepartureAreAskedForWhenTheRollBegins(t *testing.T) {
	level, heavy := after24, after24
	level.VerticalSpeedFpm, heavy.AircraftType = 0, "A339"
	farther := after38
	farther.AircraftType = "A339"
	for name, test := range map[string]struct {
		country string
		ahead   contract.Track
		because string
	}{
		"three miles by then":         {usa, after24, ""},
		"not three miles by then":     {usa, after18, tooClose},
		"three miles now":             {usa, after38, ""},
		"not climbing":                {usa, level, tooClose},
		"behind a heavy":              {usa, heavy, tooClose},
		"behind a heavy, three miles": {usa, farther, tooClose},
		"under the Canadian order":    {"CAN Canada", after24, tooClose},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.because, silentAt(t, linedUpAtDenver(t, test.country, categories()), test.ahead))
		})
	}
}
