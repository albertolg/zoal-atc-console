package center

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What the aircraft's instruments are set to, read off the radar display
// (docs/architecture/lookups.md). Every value said here is what the aircraft
// reported; none of it is what it was told.

func cockpit(what contract.Cockpit) contract.AircraftState {
	return contract.AircraftState{Cockpit: &what}
}

// A reading the aircraft did not report says nothing rather than a zero, and
// the lookup offers only the items behind it: an older client sends no selected
// altitude, and an item with nothing behind it is never offered.
func TestAReadingTheAircraftDidNotReportSaysNothing(t *testing.T) {
	bare := contract.AircraftState{}
	for _, item := range []string{"selected_altitude", "baro_setting", "selected_heading",
		"transponder_mode", "transponder_code", "indicated_airspeed"} {
		assert.Empty(t, said(readingWords(bare, item, contract.StandardFAA)), item)
	}
	assert.Empty(t, said(readingWords(bare, "nonsense", contract.StandardFAA)), "an item nothing offered")

	lookup, offered := readingLookup(bare)
	assert.False(t, offered)
	assert.Empty(t, lookup.Key)

	// A cockpit with nothing in it is the same as no cockpit at all.
	assert.Empty(t, said(readingWords(contract.AircraftState{Cockpit: &contract.Cockpit{}},
		"selected_altitude", contract.StandardFAA)))
}

// The selected altitude is said to the hundred the autopilot window is set to,
// as a flight level where it is one.
func TestTheSelectedAltitudeIsReadAsTheWindowIsSet(t *testing.T) {
	own := cockpit(contract.Cockpit{SelectedAltitudeFt: new(37950.0)})
	assert.Equal(t, "I show flight level three eight zero selected",
		said(readingWords(own, "selected_altitude", contract.StandardFAA)))

	low := cockpit(contract.Cockpit{SelectedAltitudeFt: new(7500.0)})
	assert.Equal(t, "I show seven thousand five hundred selected",
		said(readingWords(low, "selected_altitude", contract.StandardFAA)))
}

// The altimeter is said in the convention the field is in, and a heading is
// said three digits with north as three six zero rather than zero zero zero.
func TestTheBarometerAndHeadingAreReadAsTheDisplayShowsThem(t *testing.T) {
	own := cockpit(contract.Cockpit{BaroSettingInHg: new(29.92)})
	assert.Equal(t, "I show your altimeter set to two niner niner two",
		said(readingWords(own, "baro_setting", contract.StandardFAA)))
	assert.Equal(t, "I show your altimeter set to one zero one three",
		said(readingWords(own, "baro_setting", contract.StandardICAO)),
		"an ICAO field is set in hectopascals")

	for degrees, want := range map[float64]string{
		0: "three six zero", 360: "three six zero", 90: "zero niner zero", 5: "zero zero five",
	} {
		own := cockpit(contract.Cockpit{SelectedHeadingDeg: new(degrees)})
		assert.Equal(t, "I show heading "+want+" selected",
			said(readingWords(own, "selected_heading", contract.StandardFAA)), "%v degrees", degrees)
	}
}

// The transponder's mode is the simulator's number, and every one of them has
// a sentence; one the simulator has never sent says nothing.
func TestTheTransponderModeIsSaidForEveryModeItHas(t *testing.T) {
	for mode, want := range map[int]string{
		0: "I show your transponder off",
		1: "I show your transponder on standby",
		2: "I show your transponder on, with no altitude",
		3: "I show your transponder on, with altitude",
		5: "I show your transponder on, with altitude",
		4: "I show your transponder in test",
	} {
		own := cockpit(contract.Cockpit{TransponderMode: new(mode)})
		assert.Equal(t, want, said(readingWords(own, "transponder_mode", contract.StandardFAA)), "mode %d", mode)
	}
	own := cockpit(contract.Cockpit{TransponderMode: new(9)})
	assert.Empty(t, said(readingWords(own, "transponder_mode", contract.StandardFAA)), "a mode with no sentence")
}

// The code and the airspeed are read straight off the display and said as
// published: four digits for a code, knots for a speed.
func TestTheSquawkAndTheAirspeedAreReadAsPublished(t *testing.T) {
	assert.Equal(t, "I show you squawking seven seven zero zero",
		said(readingWords(contract.AircraftState{SquawkCode: 7700}, "transponder_code", contract.StandardFAA)))
	assert.Equal(t, "I show you squawking zero zero one two",
		said(readingWords(contract.AircraftState{SquawkCode: 12}, "transponder_code", contract.StandardFAA)),
		"a code is always four digits")

	assert.Equal(t, "I show you at two niner zero knots indicated",
		said(readingWords(contract.AircraftState{IndicatedAirspeedKts: 290.4}, "indicated_airspeed", contract.StandardFAA)))
}

// The lookup offers what this aircraft reported and nothing else, and says
// what each item means so the model can choose between them.
func TestTheLookupOffersOnlyWhatThisAircraftReported(t *testing.T) {
	lookup, offered := readingLookup(contract.AircraftState{
		SquawkCode: 1200, IndicatedAirspeedKts: 280,
		Cockpit: &contract.Cockpit{SelectedAltitudeFt: new(38000.0)},
	})
	assert.True(t, offered)
	assert.Equal(t, lookupReading, lookup.Key)
	assert.Equal(t, []string{"selected_altitude", "transponder_code", "indicated_airspeed"}, lookup.Args[0].Values)
	assert.Contains(t, lookup.Detail, "selected_altitude is the altitude set in the autopilot window")
	assert.Contains(t, lookup.Detail, "not what it was told",
		"the display is what the aircraft reports, not its clearance")
}

// The direction-of-flight rule is written on magnetic course (FAA JO 7110.65
// 4-5-2; CAR 602.34). With no variation installed the course stays true and
// the rule only applies well clear of north and south.
func TestACourseIsMadeMagneticWhereTheVariationIsKnown(t *testing.T) {
	withoutVariation := &Module{}
	own := contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: -74}

	true18 := withoutVariation.magneticCourse(context.Background(), own, 18)
	assert.Equal(t, 18.0, true18.deg)
	assert.False(t, true18.magnetic, "true, so near north and south the rule decides nothing")

	// Thirteen degrees west of true: a true course of 005 is magnetic 018.
	west := &Module{magnetic: contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
		return -13, true, nil
	})}
	magnetic := west.magneticCourse(context.Background(), own, 5)
	assert.Equal(t, 18.0, magnetic.deg)
	assert.True(t, magnetic.magnetic)

	// East variation is subtracted, and a course that would go negative wraps.
	east := &Module{magnetic: contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
		return 20, true, nil
	})}
	assert.Equal(t, 350.0, east.magneticCourse(context.Background(), own, 10).deg)

	// Where the variation is not found, or the lookup fails, the course stays
	// true rather than being guessed at.
	for name, declination := range map[string]contract.Declination{
		"not found": contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
			return 0, false, nil
		}),
		"failed": contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
			return 0, false, assert.AnError
		}),
	} {
		unknown := &Module{magnetic: declination}
		got := unknown.magneticCourse(context.Background(), own, 5)
		assert.Equal(t, 5.0, got.deg, name)
		assert.False(t, got.magnetic, name)
	}
}
