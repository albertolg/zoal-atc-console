package approach

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// ohareRunways are O'Hare's three westbound parallels and one drawn too close to
// 27C for independent approaches, as {threshold, far end}.
func ohareRunways() map[string][2]geo.Point {
	return map[string][2]geo.Point{
		"27R": {geo.At(42.0028, -87.8993), geo.At(42.0028, -87.9268)},
		"27C": {geo.At(41.9882, -87.8880), geo.At(41.9882, -87.9290)},
		"28C": {geo.At(41.9657, -87.8916), geo.At(41.9657, -87.9316)},
		"27L": {geo.At(41.9862, -87.8880), geo.At(41.9862, -87.9290)},
	}
}

func ohareFinal(runway string) final {
	ends := ohareRunways()[runway]
	east, north := ends[0].OffsetMeters(ends[1])
	length := math.Hypot(east, north)
	return final{runway: runway, thresholdLat: ends[0].LatitudeDeg, thresholdLon: ends[0].LongitudeDeg,
		unitEast: east / length, unitNorth: north / length,
		trueCourse: math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)}
}

// givenRunway is a field that gives each flight the runway listed for it.
type givenRunway map[string]string

func (g givenRunway) InUse(_ context.Context, _ string, query contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	runway, known := g[query.FlightID]
	return contract.RunwayInUse{Runway: runway}, known, nil
}

func ohareApproach(given givenRunway) *Module {
	surface := contract.Surface{AirportID: "KORD"}
	for ident, ends := range ohareRunways() {
		surface.Runways = append(surface.Runways, contract.Runway{Ends: []contract.RunwayEnd{
			{Ident: ident, LatitudeDeg: ends[0].LatitudeDeg, LongitudeDeg: ends[0].LongitudeDeg},
			{Ident: "far of " + ident, LatitudeDeg: ends[1].LatitudeDeg, LongitudeDeg: ends[1].LongitudeDeg}}})
	}
	levels := recordedLevels{}
	for id := range given {
		levels[id] = contract.LevelAssignment{FlightID: id, AltitudeFt: 4000, Role: contract.RoleApproach}
	}
	return New(Dependencies{Field: given, Levels: levels, Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return surface, true, nil
	})})
}

// ohareWith is an arrival for 27C and one other aircraft, each placed in miles out
// along 27C's final and to the north of it.
func ohareWith(own, other [2]float64, ownFt, otherFt, ownTrack, otherTrack float64) contract.Input {
	at := func(place [2]float64) geo.Point {
		threshold := ohareRunways()["27C"][0]
		out := threshold.Destination(90, place[0])
		return out.Destination(0, place[1])
	}
	here, there := at(own), at(other)
	return contract.Input{Flight: contract.FlightView{ID: "own"}, World: contract.WorldView{
		Ownship: contract.AircraftState{LatitudeDeg: here.LatitudeDeg, LongitudeDeg: here.LongitudeDeg, AltitudeFtMSL: ownFt,
			HeadingDeg: ownTrack, GroundTrackDeg: ownTrack, GroundTrackKnown: true, GroundspeedKts: 210, IndicatedAirspeedKts: 210},
		Tracks: []contract.Track{{ID: "other", FlightID: "other", LatitudeDeg: there.LatitudeDeg, LongitudeDeg: there.LongitudeDeg,
			AltitudeFtMSL: otherFt, GroundTrackDeg: otherTrack, GroundspeedKts: 210, Class: contract.TrackParticipant, Motion: contract.MotionMoving}},
	}}
}

// At a simulated O'Hare a quarter of the arrivals sent out again from their base were
// kept off the final only by one landing on another runway. It does not hold the turn
// where the parallel is far enough away and they are a thousand feet apart.
func TestAnArrivalToAnotherParallelDoesNotHoldTheTurnOntoFinal(t *testing.T) {
	for name, c := range map[string]struct {
		runway  string
		otherFt float64
		waits   bool
	}{
		"the parallel, a thousand feet up":       {"27R", 5000, false},
		"the parallel, seven hundred feet up":    {"27R", 4700, true},
		"the parallel, level":                    {"27R", 4000, true},
		"this runway, a thousand feet up":        {"27C", 5000, true},
		"a parallel too close to be independent": {"27L", 5000, true},
		"nobody knows which runway":              {"", 5000, true},
	} {
		t.Run(name, func(t *testing.T) {
			given := givenRunway{"own": "27C"}
			if c.runway != "" {
				given["other"] = c.runway
			}
			input := ohareWith([2]float64{14, 3}, [2]float64{14, 2}, 4000, c.otherFt, 240, 240)
			assert.Equal(t, c.waits, ohareApproach(given).turnOnWaits(t.Context(), State{}, input, ohareFinal("27C")))
		})
	}
}

// A base is not given behind an arrival to the same runway that will reach it just
// ahead, though that one is still too far beside the final to be joining it. Given, it
// ended in a turn back out. One to another runway, well ahead, or behind holds nobody.
func TestABaseWaitsForTheArrivalJustAheadFromTheSameSide(t *testing.T) {
	waits := func(runway string, own, other [2]float64, otherTrack float64) bool {
		// A thousand feet apart, or the base would lead into the other (baseLeadsInto).
		input := ohareWith(own, other, 4000, 5000, 90, otherTrack)
		m := ohareApproach(givenRunway{"own": "27C", "other": runway})
		m.levels = recordedLevels{"other": {FlightID: "other", AltitudeFt: 5000, Role: contract.RoleApproach}}
		return m.baseWaits(t.Context(), State{}, input, ohareFinal("27C"))
	}
	assert.True(t, waits("27C", [2]float64{13, 6}, [2]float64{16, 5}, 180), "on its base, just ahead")
	assert.False(t, waits("27R", [2]float64{13, 6}, [2]float64{16, 5}, 180), "to another runway")
	assert.False(t, waits("27C", [2]float64{13, 6}, [2]float64{12, 6}, 90), "on the downwind behind")
	assert.False(t, waits("27C", [2]float64{13, 6}, [2]float64{10, 5}, 180), "turned in, nine miles ahead")
}

// Two pairs at a simulated O'Hare turned in beside each other onto one final, and flew
// it together. The other of each was flying along the final two and four miles beside
// it, and was taken for an arrival to a parallel though the field had given both the
// same runway. One that is landing on the parallel, or whose runway nobody knows, still
// holds nobody from there.
func TestAnArrivalToThisRunwayBesideTheFinalHoldsTheTurn(t *testing.T) {
	type place struct{ lat, lon, ft, track, kts float64 }
	for name, c := range map[string]struct {
		runway     string
		own, other place
	}{
		"SKW6204 beside SKW5414": {"27R", place{42.058396, -87.364792, 3000, 260.5, 210}, place{42.035194, -87.363978, 4000, 284.6, 180}},
		"RPA3454 beside SKW6198": {"27C", place{42.056291, -87.400880, 6720, 146.6, 250}, place{42.049023, -87.349199, 5000, 255.4, 210}},
	} {
		waits := func(landing string, climbFpm float64) bool {
			given := givenRunway{"own": c.runway}
			if landing != "" {
				given["other"] = landing
			}
			input := contract.Input{Flight: contract.FlightView{ID: "own"}, World: contract.WorldView{
				Ownship: contract.AircraftState{LatitudeDeg: c.own.lat, LongitudeDeg: c.own.lon, AltitudeFtMSL: c.own.ft,
					HeadingDeg: c.own.track, GroundTrackDeg: c.own.track, GroundTrackKnown: true, GroundspeedKts: c.own.kts},
				Tracks: []contract.Track{{ID: "other", FlightID: "other", LatitudeDeg: c.other.lat, LongitudeDeg: c.other.lon,
					AltitudeFtMSL: c.other.ft, GroundTrackDeg: c.other.track, GroundspeedKts: c.other.kts, VerticalSpeedFpm: climbFpm,
					Class: contract.TrackParticipant, Motion: contract.MotionMoving}},
			}}
			return ohareApproach(given).turnOnWaits(t.Context(), State{}, input, ohareFinal(c.runway))
		}
		t.Run(name, func(t *testing.T) {
			assert.True(t, waits(c.runway, 0), "landing on this runway")
			assert.False(t, waits("28C", 0), "landing on a parallel")
			assert.False(t, waits("", 0), "nobody knows which runway")
			assert.False(t, waits(c.runway, 2000), "climbing away")
		})
	}
}

// placed is an aircraft where a recording has it.
type placed struct {
	latitude, longitude, altitudeFt, track, knots float64
}

// baseHeld is whether an arrival for 27C at O'Hare waits with its base for another.
func baseHeld(t *testing.T, own, other placed) bool {
	t.Helper()
	input := ohareWith([2]float64{14, 5}, [2]float64{14, 0}, own.altitudeFt, other.altitudeFt, own.track, other.track)
	ship, track := &input.World.Ownship, &input.World.Tracks[0]
	ship.LatitudeDeg, ship.LongitudeDeg, ship.GroundspeedKts = own.latitude, own.longitude, own.knots
	track.LatitudeDeg, track.LongitudeDeg, track.GroundspeedKts = other.latitude, other.longitude, other.knots
	m := ohareApproach(givenRunway{"own": "27C", "other": "27C"})
	m.levels = recordedLevels{"other": {FlightID: "other", AltitudeFt: int(other.altitudeFt), Role: contract.RoleApproach}}
	return m.baseWaits(t.Context(), State{}, input, ohareFinal("27C"))
}

// SKW5402 on its downwind to 27C in kord/24, 21 miles out, with UAL529 turning in from the
// other side. It was given its base, and 53 seconds later a heading back out for UAL529.
func TestABaseTheTurnOntoFinalWouldNotFollowIsHeld(t *testing.T) {
	SKW5402 := placed{42.038, -87.4123, 5000, 80.7, 210}
	UAL529 := placed{42.0012, -87.2983, 6000, 318, 210}
	assert.True(t, baseHeld(t, SKW5402, UAL529))

	ahead := UAL529
	ahead.longitude -= 0.35
	assert.False(t, baseHeld(t, SKW5402, ahead), "sixteen miles further in")

	beyond := SKW5402
	beyond.longitude += 0.1
	assert.False(t, baseHeld(t, beyond, UAL529), "past where the final can be joined")
}
