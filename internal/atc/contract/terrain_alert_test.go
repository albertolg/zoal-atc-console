package contract_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// meshed is the ground as a function of the place, or an error, or no tile.
type meshed struct {
	height  func(geo.Point) float64
	missing bool
	err     error
}

func (m *meshed) Minimum(context.Context, contract.TerrainQuery) (contract.TerrainMinimum, error) {
	return contract.TerrainMinimum{}, nil
}

func (m *meshed) Ground(_ context.Context, path []geo.Point) (float64, bool, error) {
	if m.err != nil || m.missing {
		return 0, false, m.err
	}
	highest := m.height(path[0])
	for _, point := range path {
		highest = max(highest, m.height(point))
	}
	return highest, true, nil
}

const fieldFt = 1000.0

// The runway runs north from this threshold, so north of it is past it and
// south of it is the final.
var (
	threshold = geo.At(45, 10)
	northward = contract.TerrainRunway{Threshold: threshold, End: milesFrom(threshold, 0, 1.5), ElevationFt: fieldFt}
)

func milesFrom(from geo.Point, bearing, nm float64) geo.Point {
	return from.Ahead(bearing, nm, time.Hour)
}

func plain() *meshed {
	return &meshed{height: func(geo.Point) float64 { return fieldFt }}
}

// ridge is flat ground with a hill across it, over this many miles south of
// the threshold.
func ridge(nearNM, farNM, topFt float64) *meshed {
	return &meshed{height: func(p geo.Point) float64 {
		if south := (45 - p.LatitudeDeg) * 60; south >= nearNM && south <= farNM {
			return topFt
		}
		return fieldFt
	}}
}

func flown(at geo.Point, altitudeFt, trackDeg, kts, fpm float64) contract.AircraftState {
	return contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
		AltitudeFtMSL: altitudeFt, HeadingDeg: trackDeg, GroundspeedKts: kts, VerticalSpeedFpm: fpm}
}

// onFinalAt is an aircraft this far south of the threshold on a path of so many
// feet a mile, going down it.
func onFinalAt(nm, ftPerNM float64) contract.AircraftState {
	const kts = 140
	return flown(milesFrom(threshold, 180, nm), fieldFt+50+nm*ftPerNM, 0, kts, -ftPerNM*kts/60)
}

func TestWhatIsTooCloseToTheGround(t *testing.T) {
	south := func(nm float64) geo.Point { return milesFrom(threshold, 180, nm) }
	abeam := func(nm, along float64) geo.Point {
		return milesFrom(milesFrom(threshold, 90, nm), 180, along)
	}
	for name, test := range map[string]struct {
		watch  contract.TerrainWatch
		ground *meshed
		want   contract.TerrainVerdict
	}{
		"descending into a ridge": {
			contract.TerrainWatch{Aircraft: flown(south(22), 4500, 0, 210, -1500)}, ridge(19, 21, 3800), contract.TerrainUnsafe},
		"level toward a hill as high as it is": {
			contract.TerrainWatch{Aircraft: flown(south(22), 4000, 0, 210, 0)}, ridge(19, 20.5, 4000), contract.TerrainUnsafe},
		"level over the same hill by a thousand feet": {
			contract.TerrainWatch{Aircraft: flown(south(22), 5000, 0, 210, 0)}, ridge(19, 20.5, 4000), contract.TerrainClear},
		"level with the hill two minutes away": {
			contract.TerrainWatch{Aircraft: flown(south(28), 4000, 0, 210, 0)}, ridge(19, 20.5, 4000), contract.TerrainClear},
		"climbing away from the hill it is beside": {
			contract.TerrainWatch{Aircraft: flown(south(21), 3900, 0, 210, 1500)}, ridge(19, 22, 3800), contract.TerrainClose},
		"descending to a level above the ground": {
			contract.TerrainWatch{Aircraft: flown(south(22), 3000, 0, 210, -2000), LevelFt: 2800}, plain(), contract.TerrainClear},
		"the same with no level to stop at": {
			contract.TerrainWatch{Aircraft: flown(south(22), 2500, 0, 210, -2000)}, plain(), contract.TerrainUnsafe},
		"through the level it was cleared to": {
			contract.TerrainWatch{Aircraft: flown(south(22), 2500, 0, 210, -2000), LevelFt: 2800}, plain(), contract.TerrainUnsafe},
		"circuit, downwind at a thousand feet": {
			contract.TerrainWatch{Aircraft: flown(abeam(1.25, 0), fieldFt+1000, 180, 110, 0), Runway: &northward, Landing: true}, plain(), contract.TerrainClear},
		"circuit, turning base": {
			contract.TerrainWatch{Aircraft: flown(abeam(1.25, 1.25), fieldFt+700, 270, 100, -500), Runway: &northward, Landing: true}, plain(), contract.TerrainClear},
		"circling over a hill beside the field": {
			contract.TerrainWatch{Aircraft: flown(abeam(2, 0.5), fieldFt+800, 180, 110, 0), Runway: &northward, Landing: true},
			&meshed{height: func(geo.Point) float64 { return fieldFt + 750 }}, contract.TerrainClear},
		"climbing out": {
			contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 0, 1.4), fieldFt+60, 0, 150, 1800), Runway: &northward}, plain(), contract.TerrainClear},
		"lifting off, the rate not up yet": {
			contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 0, 1), fieldFt+10, 0, 60, 50), Runway: &northward}, plain(), contract.TerrainClear},
		// Each is how ANZ115 left Christchurch's 02 on 16 December, and was told
		// to check its altitude.
		"a jet lifting off, the rate not up yet": {
			contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 0, 1), fieldFt+2, 0, 146, -25), Runway: &northward}, plain(), contract.TerrainClose},
		"the same a second later": {
			contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 0, 1.05), fieldFt+7, 0, 150, 150), Runway: &northward}, plain(), contract.TerrainClose},
		"settling back after lifting off": {
			contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 0, 1), fieldFt+150, 0, 150, -400), Runway: &northward}, plain(), contract.TerrainUnsafe},
		"still low a mile past the runway": {
			contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 0, 2.6), fieldFt+150, 0, 150, 100), Runway: &northward}, plain(), contract.TerrainUnsafe},
		"level over the runway toward a hill": {
			contract.TerrainWatch{Aircraft: flown(threshold, fieldFt+500, 180, 150, 0), Runway: &northward}, ridge(1.2, 1.5, 1400), contract.TerrainUnsafe},
		"going around": {
			contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 0, 0.5), fieldFt+250, 0, 140, 1500), Runway: &northward, Landing: true}, plain(), contract.TerrainClear},
		"going around, still level over the runway": {
			contract.TerrainWatch{Aircraft: flown(south(0.3), fieldFt+150, 0, 100, 0), Runway: &northward, Landing: true}, plain(), contract.TerrainClear},
		"down three degrees short of the runway": {
			contract.TerrainWatch{Aircraft: flown(south(2.3), fieldFt+200, 0, 140, -740), Runway: &northward, Landing: true}, plain(), contract.TerrainUnsafe},
		"no mesh under it": {
			contract.TerrainWatch{Aircraft: flown(south(22), 1100, 0, 210, -1500)}, &meshed{missing: true}, contract.TerrainUnwatched},
		"the ground cannot be read": {
			contract.TerrainWatch{Aircraft: flown(south(22), 1100, 0, 210, -1500)}, &meshed{err: errors.New("unreadable")}, contract.TerrainUnwatched},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, test.watch.Look(t.Context(), test.ground).Verdict)
		})
	}
	parked := flown(threshold, fieldFt, 0, 0, 0)
	parked.OnGround = true
	assert.Equal(t, contract.TerrainClear, (&contract.TerrainWatch{Aircraft: parked}).Look(t.Context(), plain()).Verdict)
	assert.Equal(t, contract.TerrainUnwatched, (&contract.TerrainWatch{Aircraft: onFinalAt(5, 318)}).Look(t.Context(), nil).Verdict)
}

// Lined up is on the final or over the runway, to its far end, and not off its
// side, past it or the other way.
func TestAnAircraftIsLinedUpUntilTheFarEnd(t *testing.T) {
	for name, test := range map[string]struct {
		aircraft contract.AircraftState
		beside   float64
		lined    bool
	}{
		"on final":            {flown(milesFrom(threshold, 180, 4), 2300, 0, 140, -700), 0, true},
		"beside it":           {flown(milesFrom(milesFrom(threshold, 180, 4), 90, 0.8), 2300, 0, 140, -700), 0.8, true},
		"over it":             {flown(milesFrom(threshold, 0, 1), 1010, 20, 120, -100), 0, true},
		"past it":             {flown(milesFrom(threshold, 0, 1.6), 1200, 0, 140, 900), 0, false},
		"too far beside it":   {flown(milesFrom(milesFrom(threshold, 180, 4), 90, 1.2), 2300, 0, 140, -700), 1.2, false},
		"going the other way": {flown(milesFrom(threshold, 180, 4), 2300, 180, 140, 700), 0, false},
	} {
		beside, lined := northward.Lined(test.aircraft)
		assert.Equal(t, test.lined, lined, name)
		assert.InDelta(t, test.beside, beside, 0.02, name)
	}
	_, lined := (&contract.TerrainRunway{Threshold: threshold, End: threshold}).Lined(flown(threshold, 1000, 0, 140, 0))
	assert.False(t, lined, "a field with no diagram has no runway to be lined up with")
}

// An approach flown as published is never an alert, at any point of it: three
// degrees over a plain, and one of six and a half down a valley whose walls put
// the top of the half-mile cell above the aircraft.
func TestAnApproachFlownCorrectlyIsNeverAnAlert(t *testing.T) {
	for name, test := range map[string]struct {
		ftPerNM float64
		ground  *meshed
	}{
		"three degrees":         {318, plain()},
		"a little low on it":    {240, plain()},
		"steep, in a valley":    {692, ridge(1.2, 9, 5000)},
		"Queenstown's last two": {318, ridge(1.05, 2.8, 2400)},
	} {
		t.Run(name, func(t *testing.T) {
			for nm := 9.0; nm > 0.1; nm -= 0.1 {
				watch := contract.TerrainWatch{Aircraft: onFinalAt(nm, test.ftPerNM), Runway: &northward, Landing: true}
				assert.NotEqual(t, contract.TerrainUnsafe, watch.Look(t.Context(), test.ground).Verdict, "%.1f miles out", nm)
			}
		})
	}
	// The same hill to an aircraft nobody has cleared to land is a hill.
	watch := contract.TerrainWatch{Aircraft: onFinalAt(3, 318), Runway: &northward}
	assert.Equal(t, contract.TerrainUnsafe, watch.Look(t.Context(), ridge(1.05, 2.8, 2400)).Verdict)
	// And one landing but pointed at high ground four miles out is not on
	// the final.
	across := flown(milesFrom(threshold, 180, 4), fieldFt+1300, 90, 140, 0)
	watch = contract.TerrainWatch{Aircraft: across, Runway: &northward, Landing: true}
	assert.Equal(t, contract.TerrainUnsafe, watch.Look(t.Context(), ridge(3, 5, 2300)).Verdict)
}

// The numbers are of the first moment too close: 750 feet above the ground and
// going down 900 a minute, 300 is thirty seconds away.
func TestTheAlertSaysWhenAndHowHigh(t *testing.T) {
	watch := contract.TerrainWatch{Aircraft: flown(milesFrom(threshold, 180, 22), fieldFt+755, 0, 210, -900)}
	found := watch.Look(t.Context(), plain())
	assert.Equal(t, contract.TerrainUnsafe, found.Verdict)
	assert.InDelta(t, 32, found.After.Seconds(), 1)
	assert.InDelta(t, 275, found.AboveFt, 1)
	assert.InDelta(t, fieldFt, found.GroundFt, 1)
	aircraftPosition := watch.Aircraft.Position()
	assert.InDelta(t, 210.0*32/3600, aircraftPosition.DistanceNM(found.At), 0.05)
}

// Along the way it is going to fly, not the way it is pointed: the track where
// the radar has one, and a turn the position knows is coming.
func TestTheAlertFollowsTheWayTheAircraftGoes(t *testing.T) {
	hill := ridge(19, 20.5, 4000)
	drifting := flown(milesFrom(threshold, 180, 22), 4000, 90, 210, 0)
	assert.Equal(t, contract.TerrainClear, (&contract.TerrainWatch{Aircraft: drifting}).Look(t.Context(), hill).Verdict)
	drifting.GroundTrackDeg, drifting.GroundTrackKnown = 0.1, true
	assert.Equal(t, contract.TerrainUnsafe, (&contract.TerrainWatch{Aircraft: drifting}).Look(t.Context(), hill).Verdict)

	turning := flown(milesFrom(threshold, 180, 22.7), 4000, 0, 210, 0)
	assert.Equal(t, contract.TerrainUnsafe, (&contract.TerrainWatch{Aircraft: turning}).Look(t.Context(), hill).Verdict)
	watch := contract.TerrainWatch{Aircraft: turning, Path: turning.Vectored(180)}
	assert.NotEqual(t, contract.TerrainUnsafe, watch.Look(t.Context(), hill).Verdict)
}
