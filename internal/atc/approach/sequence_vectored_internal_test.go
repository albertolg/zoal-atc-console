package approach

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// final24R is Los Angeles' 24R final, from its published thresholds.
func final24R() final {
	threshold := contract.RunwayEnd{Ident: "24R", LatitudeDeg: 33.952100, LongitudeDeg: -118.401945}
	far := contract.RunwayEnd{Ident: "06L", LatitudeDeg: 33.949106, LongitudeDeg: -118.431158}
	at := threshold.Position()
	east, north := at.OffsetMeters(far.Position())
	length := math.Hypot(east, north)
	f := final{runway: "24R", thresholdLat: threshold.LatitudeDeg, thresholdLon: threshold.LongitudeDeg,
		unitEast: east / length, unitNorth: north / length}
	f.trueCourse = math.Mod(math.Atan2(f.unitEast, f.unitNorth)*180/math.Pi+360, 360)
	return f
}

// laxArrival is one of the two arrivals of the next test at 4,000 feet, as a
// track and as the aircraft being worked.
type laxArrival struct {
	id                           string
	latitude, longitude, heading float64
}

func (a *laxArrival) track() contract.Track {
	return contract.Track{ID: a.id, FlightID: a.id, LatitudeDeg: a.latitude, LongitudeDeg: a.longitude, AltitudeFtMSL: 4000,
		GroundTrackDeg: a.heading, GroundspeedKts: 210, Class: contract.TrackParticipant, Motion: contract.MotionMoving}
}

func (a *laxArrival) ownship() contract.AircraftState {
	return contract.AircraftState{LatitudeDeg: a.latitude, LongitudeDeg: a.longitude, AltitudeFtMSL: 4000, HeadingDeg: a.heading,
		GroundTrackDeg: a.heading, GroundTrackKnown: true, GroundspeedKts: 210, IndicatedAirspeedKts: 210}
}

// At a simulated Los Angeles SKW5426 was turned base from the north of the
// final, and 57 seconds later SWA2536 from the south, at the same level: each
// had the fewer miles to go when it was asked about, and SKW5426, slanting in
// to its downwind, was in nobody's sequence. They met 1.4 miles apart. One of
// the two waits, and the same one both times, whichever has the lower ID.
func TestTwoArrivalsAbreastOnOppositeSidesAgreeWhoTurnsFirst(t *testing.T) {
	f := final24R()
	waits := func(own, other *laxArrival, role contract.Role) bool {
		m := New(Dependencies{Levels: recordedLevels{other.id: {FlightID: other.id, AltitudeFt: 4000, Role: role}}})
		return m.baseWaits(context.Background(), State{}, contract.Input{
			Flight: contract.FlightView{ID: own.id},
			World:  contract.WorldView{Ownship: own.ownship(), Tracks: []contract.Track{other.track()}},
		}, f)
	}
	for _, ids := range [][2]string{{"a", "b"}, {"b", "a"}} {
		skw, swa := ids[0], ids[1]
		first := waits(&laxArrival{skw, 34.058, -118.121, 121}, &laxArrival{swa, 33.876, -118.152, 56}, contract.RoleApproach)
		second := waits(&laxArrival{swa, 33.908, -118.096, 56}, &laxArrival{skw, 34.030, -118.062, 125}, contract.RoleApproach)
		assert.NotEqual(t, first, second, "IDs %v: one is turned in and the other waits", ids)
		assert.Equal(t, skw == "b", first, "IDs %v", ids)
	}
	assert.False(t, waits(&laxArrival{"b", 33.908, -118.096, 56}, &laxArrival{"a", 34.030, -118.062, 125}, contract.RoleCenter),
		"somebody else's aircraft passing over is not in the sequence")
}

// At a simulated Los Angeles AAL774 from the south and UAL2808 from the north were
// cleared for the 24R ILS fifteen seconds apart, 33 miles out and level, and flew
// the whole final on top of each other. One of the two waits, and only one.
func TestTwoArrivalsLevelOnOppositeSidesAreNotBothTurnedOn(t *testing.T) {
	f := final24R()
	waits := func(own, other *laxArrival) bool {
		m := New(Dependencies{Levels: recordedLevels{other.id: {FlightID: other.id, AltitudeFt: 4000, Role: contract.RoleApproach}}})
		return m.turnOnWaits(context.Background(), State{}, contract.Input{
			Flight: contract.FlightView{ID: own.id},
			World:  contract.WorldView{Ownship: own.ownship(), Tracks: []contract.Track{other.track()}},
		}, f)
	}
	for _, ids := range [][2]string{{"a", "b"}, {"b", "a"}} {
		aal, ual := &laxArrival{ids[0], 33.940, -117.730, 271}, &laxArrival{ids[1], 34.065, -117.735, 275}
		assert.Equal(t, ids[0] == "b", waits(aal, ual), "IDs %v", ids)
		assert.Equal(t, ids[1] == "b", waits(ual, aal), "IDs %v", ids)
	}
	assert.False(t, waits(&laxArrival{"b", 33.940, -117.730, 271}, &laxArrival{"a", 34.030, -117.950, 266}),
		"one ten miles ahead leaves room")
}
