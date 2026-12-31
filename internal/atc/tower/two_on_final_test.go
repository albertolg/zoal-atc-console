package tower_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ohareElevationFt is the field's.
const ohareElevationFt = 668

// ohare is 27R at O'Hare, and the runway beside it.
func ohare() contract.Surface {
	strip := func(east, west string, latitude, from, to float64) contract.Runway {
		return contract.Runway{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: east, LatitudeDeg: latitude, LongitudeDeg: from}, {Ident: west, LatitudeDeg: latitude, LongitudeDeg: to},
		}}
	}
	return contract.Surface{AirportID: "KORD", Name: "Chicago O'Hare Intl", Runways: []contract.Runway{
		strip("27R", "09L", 42.0028, -87.8993, -87.9268),
		strip("27C", "09C", 41.9882, -87.8880, -87.9290),
	}}
}

// arrival is one of the aircraft two harnesses share a sky with.
type arrival struct {
	id, runway string
	// out is miles from the threshold.
	out, altitudeFt, kts float64
}

func (a *arrival) point() geo.Point {
	surface := ohare()
	runway, _ := surface.FindRunway(a.runway)
	end, _ := runway.End(a.runway)
	threshold := end.Position()
	return threshold.Destination(90, a.out)
}

func (a *arrival) track() contract.Track {
	at := a.point()
	return contract.Track{
		ID: "track-" + a.id, FlightID: a.id, Callsign: a.id, Class: contract.TrackParticipant, AircraftType: "CRJ7",
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: a.altitudeFt,
		GroundTrackDeg: 270, GroundspeedKts: a.kts, Motion: contract.MotionMoving,
	}
}

// seeing is the picture this arrival is decided from, with the others where
// their own reports put them.
func (a *arrival) seeing(others ...*arrival) contract.WorldView {
	at := a.point()
	view := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: a.altitudeFt,
		GroundTrackDeg: 270, GroundTrackKnown: true, HeadingDeg: 270, GroundspeedKts: a.kts,
	}}
	for _, other := range others {
		view.Tracks = append(view.Tracks, other.track())
	}
	return view
}

// chicago is Tower at O'Hare working one arrival, on the runway authority every
// arrival shares.
func chicago(t *testing.T, runways *authority, a *arrival) *scenario.Harness {
	t.Helper()
	h := working(t, "KORD", "KORD_TWR", tower.Dependencies{
		Model: judging("inbound_report", 0.95, map[string]string{"runway": a.runway, "request": "full_stop"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return ohare(), true, nil
		}),
		Runways: runways, Weather: reporting(observedAt, contract.Wind{DirectionDeg: 200, SpeedKts: 5}),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{
				{ID: "KORD_TWR", Facility: "KORD", Role: contract.RoleTower, FrequencyHz: towerChannel},
				{ID: "KORD_APP", Facility: "KORD", Role: contract.RoleApproach, FrequencyHz: departureChannel},
			}, nil
		}),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "KORD", ElevationFt: ohareElevationFt}, true, nil
		}),
	})
	return h.Flight(contract.FlightView{ID: a.id, Callsign: a.id}).Tune(towerChannel)
}

// says is what Tower says when this arrival calls, or on its next report.
func says(t *testing.T, h *scenario.Harness, view contract.WorldView, call bool) string {
	t.Helper()
	h.World(view)
	decide := func() (atcruntime.Result, error) {
		if call {
			return h.Pilot(context.Background(), "inbound for landing")
		}
		return h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	}
	result, err := decide()
	require.NoError(t, err)
	if result.Transmission == nil {
		return ""
	}
	return result.Transmission.Text
}

// SKW5213 came to Tower level with RPA4443 on the 27C final, and SKW5105 half a mile behind
// RPA4768. Both were told to continue, and sent around a minute later, 5.7 miles out.
func TestOneTooCloseToAnotherIsSentAroundOnItsFirstCall(t *testing.T) {
	for name, pair := range map[string][2]*arrival{
		"level": {{id: "RPA4443", runway: "27C", out: 8.15, altitudeFt: 3340, kts: 179}, {id: "SKW5213", runway: "27C", out: 8.19, altitudeFt: 3354, kts: 179}},
		"half a mile behind": {{id: "RPA4768", runway: "27C", out: 8.43, altitudeFt: 3430, kts: 179},
			{id: "SKW5105", runway: "27C", out: 8.95, altitudeFt: 3596, kts: 179}},
	} {
		t.Run(name, func(t *testing.T) {
			runways := newAuthority()
			first, second := pair[0], pair[1]
			assert.Contains(t, says(t, chicago(t, runways, first), first.seeing(second), true), "continue")
			assert.Equal(t, second.id+", go around, landing traffic. Go around.", says(t, chicago(t, runways, second), second.seeing(first), true))
		})
	}
}

// At nine miles, one the traffic ahead is leaving behind may still have the room.
func TestOneWhoseSpacingWillOpenIsNotSentAroundFarOut(t *testing.T) {
	runways := newAuthority()
	ahead := &arrival{id: "RPA4768", runway: "27C", out: 8.4, altitudeFt: 3430, kts: 180}
	own := &arrival{id: "SKW5105", runway: "27C", out: 9.0, altitudeFt: 3596, kts: 160}
	assert.Contains(t, says(t, chicago(t, runways, own), own.seeing(ahead), true), "continue")
	own.kts = 175
	assert.Contains(t, says(t, chicago(t, runways, own), own.seeing(ahead), true), "go around", "not by enough")
}

// SKW5414 and SKW6204 at O'Hare, level on the 27R final from nineteen miles.
// Each had been told to continue for the other, and one was sent around at 2.9 miles.
// One of them goes, whichever is decided first, and the other is cleared.
func TestOfTwoArrivalsAbreastExactlyOneGoesAround(t *testing.T) {
	for name, apart := range map[string]float64{"level": 0, "one a little ahead": 0.08, "one plainly ahead": 0.4} {
		for order, firstDecided := range []int{0, 1} {
			t.Run(name+[]string{", one decided first", ", the other decided first"}[order], func(t *testing.T) {
				runways := newAuthority()
				pair := []*arrival{
					{id: "SKW5414", runway: "27R", out: 8.4 - apart, altitudeFt: 3000, kts: 170},
					{id: "SKW6204", runway: "27R", out: 8.4, altitudeFt: 3000, kts: 170},
				}
				works := []*scenario.Harness{chicago(t, runways, pair[0]), chicago(t, runways, pair[1])}
				around := map[string]float64{}
				for _, i := range []int{firstDecided, 1 - firstDecided} {
					if strings.Contains(says(t, works[i], pair[i].seeing(pair[1-i]), true), "go around") {
						around[pair[i].id] = pair[i].out
					}
				}
				for pair[1].out > 3 {
					for _, i := range []int{firstDecided, 1 - firstDecided} {
						if strings.Contains(says(t, works[i], pair[i].seeing(pair[1-i]), false), "go around") {
							around[pair[i].id] = pair[i].out
						}
					}
					for _, a := range pair {
						a.out -= 0.1
						a.altitudeFt -= 30
					}
				}
				require.Len(t, around, 1, "exactly one")
				for id, out := range around {
					assert.Greater(t, out, 8.0, "on its first call")
					if apart > 0.3 {
						assert.Equal(t, "SKW6204", id, "the one behind")
					}
				}
				for i, h := range works {
					if _, gone := around[pair[i].id]; !gone {
						says(t, h, pair[i].seeing(), false)
						assert.NotNil(t, towerState(t, h).Clearance, "the other is cleared to land")
					}
				}
			})
		}
	}
}

// Each of the two sees the other where it was some seconds ago, farther out, so
// each takes itself to be ahead.
func TestTwoArrivalsWithOldPicturesOfEachOtherStillLeaveOne(t *testing.T) {
	runways := newAuthority()
	a := &arrival{id: "SKW5414", runway: "27R", out: 5, altitudeFt: 2300, kts: 170}
	b := &arrival{id: "SKW6204", runway: "27R", out: 5, altitudeFt: 2300, kts: 170}
	late := func(of *arrival) *arrival { return &arrival{of.id, of.runway, of.out + 0.2, of.altitudeFt, of.kts} }
	said := []string{
		says(t, chicago(t, runways, a), a.seeing(late(b)), true),
		says(t, chicago(t, runways, b), b.seeing(late(a)), true),
	}
	assert.NotContains(t, said[0], "go around")
	assert.Contains(t, said[1], "go around")
}

// Close in, either of two level arrivals may be the one to go. The second to be
// decided is not sent around for one that has just been told to leave.
func TestTwoArrivalsCloseInAreNotBothSentAround(t *testing.T) {
	for _, first := range []int{0, 1} {
		runways := newAuthority()
		pair := []*arrival{
			{id: "SKW5414", runway: "27R", out: 2.8, altitudeFt: 1600, kts: 132},
			{id: "SKW6204", runway: "27R", out: 2.8, altitudeFt: 1600, kts: 132},
		}
		for _, i := range []int{first, 1 - first} {
			said := says(t, chicago(t, runways, pair[i]), pair[i].seeing(pair[1-i]), true)
			assert.Equal(t, i == first, strings.Contains(said, "go around"), "%s: %s", pair[i].id, said)
		}
	}
}

// Two arrivals level with each other on the finals to 24L and 24R at Los
// Angeles, 217 metres apart, are each alone on their own.
func TestAnArrivalAbreastOnTheParallelFinalIsNoReasonToGoAround(t *testing.T) {
	field := klax()
	place := func(end string, miles float64) geo.Point {
		runway, _ := field.FindRunway(end)
		threshold, _ := runway.End(end)
		at := threshold.Position()
		return at.Destination(83, miles)
	}
	for own, other := range map[string]string{"24L": "24R", "24R": "24L"} {
		t.Run(own, func(t *testing.T) {
			for _, miles := range []float64{9, 5.5, 2.5, 1} {
				_, call := losAngeles(t, 10000, own, "inbound_report")
				at, beside := place(own, miles), place(other, miles)
				view := contract.WorldView{Ownship: contract.AircraftState{
					LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: 128 + 318*miles,
					HeadingDeg: 263, GroundspeedKts: 140,
				}}
				view = inbound(view, beside.LatitudeDeg, beside.LongitudeDeg, 128+318*miles)
				view.Tracks[0].FlightID = "SKW3743"
				said := "cleared to land"
				if miles > 6 {
					said = "continue"
				}
				assert.Contains(t, call(view), said, "%v miles", miles)
			}
		})
	}
}

// With a third close behind the one sent around, the third waits to see the
// final without it, and has room behind the first.
func TestTheThirdArrivalWaitsForTheOneSentAroundToLeave(t *testing.T) {
	runways := newAuthority()
	first := &arrival{id: "AAL1", runway: "27R", out: 4.0, altitudeFt: 2000, kts: 140}
	second := &arrival{id: "AAL2", runway: "27R", out: 4.7, altitudeFt: 2200, kts: 140}
	third := &arrival{id: "AAL3", runway: "27R", out: 5.5, altitudeFt: 2500, kts: 140}
	require.Contains(t, says(t, chicago(t, runways, second), second.seeing(first, third), true), "go around")

	h := chicago(t, runways, third)
	assert.Contains(t, says(t, h, third.seeing(first, second), true), "continue")
	assert.NotContains(t, says(t, h, third.seeing(first), false), "go around")
}

// Sent around once and back from Approach, an arrival can need it again.
func TestASecondApproachCanBeSentAroundToo(t *testing.T) {
	runways := newAuthority()
	ahead := &arrival{id: "AAL1", runway: "27R", out: 5.0, altitudeFt: 2300, kts: 140}
	own := &arrival{id: "AAL2", runway: "27R", out: 5.5, altitudeFt: 2500, kts: 140}
	h := chicago(t, runways, own)
	require.Contains(t, says(t, h, own.seeing(ahead), true), "go around")
	_, err := h.Press(context.Background(), "going_around")
	require.NoError(t, err)
	require.Equal(t, string(contract.RoleApproach), towerState(t, h).HandedTo)

	_, err = h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "approach.handoff", From: contract.RoleApproach, To: contract.RoleTower,
		Payload: []byte(`{"runway":"27R","approach":"ils"}`),
	})
	require.NoError(t, err)
	assert.Contains(t, says(t, h, own.seeing(ahead), true), "go around")
}
