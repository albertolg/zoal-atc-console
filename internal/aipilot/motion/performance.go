package motion

import (
	"context"
	"strings"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const metresPerFoot = 0.3048

// Performance is how one class of aircraft flies (PerformanceOf). Speeds are
// knots (groundspeed: there is no wind in this model), rates feet per minute.
type Performance struct {
	RotateKts float64
	ClimbKts  float64 // below 10,000 ft the model caps at 250
	CruiseKts float64
	// ApproachKts is the final approach speed, flown from about a thousand
	// feet above the runway to the flare; the final slows to it on the way
	// down rather than at the approach clearance.
	ApproachKts float64
	ClimbFPM    float64
	DescentFPM  float64
	// LandingDecelKtsPerSec is how hard the rollout brakes and ExitKts the
	// speed it turns off a runway onto a high-speed exit at; zero is the
	// rollout constants' (rollout.go).
	LandingDecelKtsPerSec float64 `json:",omitempty"`
	ExitKts               float64 `json:",omitempty"`
	Size                  Size    `json:",omitzero"`
}

// Size is a type's own published dimensions, 0 where they are not known.
type Size struct {
	LengthM   float64 `json:",omitempty"`
	WingspanM float64 `json:",omitempty"`
	// NoseGearAheadM is how far ahead of the aircraft's position its nose gear
	// is (nose.go).
	NoseGearAheadM float64 `json:",omitempty"`
}

// Class is a kind of aircraft that flies alike: what its engines are, how
// heavy it is and how big.
type Class string

const (
	ClassPiston     Class = "piston"
	ClassTurboprop  Class = "turboprop"
	ClassLightJet   Class = "light_jet"
	ClassRegional   Class = "regional_jet"
	ClassNarrowbody Class = "narrowbody"
	ClassWidebody   Class = "widebody"
)

// regionalSpanFt is the wingspan below which a medium jet is a regional jet:
// the E195's 94 feet and the CRJ900's 81 are under it, the A320's 117 and
// the 737-800's 117 over it.
const regionalSpanFt = 105.0

// performances is each class's figures. The final approach speeds are the
// middle of each class's reference speeds at a typical landing weight, plus
// the five knots a crew adds: a Cessna 172's 65 to 70, a Dash 8 Q400's and an
// ATR 72's 110 to 125, a business jet's 115 to 125, an E175's and a CRJ900's
// 125 to 140, an A320's and a 737-800's 135 to 150, a 777's, an A330's and a
// 747's 140 to 160.
//
// The rollout brakes as a crew with reversers and a low autobrake does, and
// turns off at the first high-speed exit it reaches at the class's exit
// speed: a Cessna stops in about 300 metres, a turboprop turns off at about
// 1,000, a narrowbody about 1,650 past touchdown and a widebody about 2,000,
// each in some 35 to 45 seconds, which is what a runway's occupancy time is
// designed around.
var performances = map[Class]Performance{
	ClassPiston: {
		RotateKts: 55, ClimbKts: 80, CruiseKts: 120, ApproachKts: 70,
		ClimbFPM: 700, DescentFPM: 500, LandingDecelKtsPerSec: 4.0, ExitKts: 12,
	},
	ClassTurboprop: {
		RotateKts: 110, ClimbKts: 210, CruiseKts: 280, ApproachKts: 120,
		ClimbFPM: 1500, DescentFPM: 1500, LandingDecelKtsPerSec: 3.5, ExitKts: 25,
	},
	ClassLightJet: {
		RotateKts: 115, ClimbKts: 250, CruiseKts: 430, ApproachKts: 120,
		ClimbFPM: 3000, DescentFPM: 2000, LandingDecelKtsPerSec: 3.2, ExitKts: 25,
	},
	ClassRegional: {
		RotateKts: 140, ClimbKts: 250, CruiseKts: 420, ApproachKts: 132,
		ClimbFPM: 2200, DescentFPM: 1800, LandingDecelKtsPerSec: 3.2, ExitKts: 30,
	},
	ClassNarrowbody: {
		RotateKts: 150, ClimbKts: 250, CruiseKts: 450, ApproachKts: 142,
		ClimbFPM: 2000, DescentFPM: 1800, LandingDecelKtsPerSec: 3.0, ExitKts: 30,
	},
	ClassWidebody: {
		RotateKts: 160, ClimbKts: 250, CruiseKts: 480, ApproachKts: 150,
		ClimbFPM: 1800, DescentFPM: 2000, LandingDecelKtsPerSec: 2.8, ExitKts: 30,
	},
}

var (
	tablesOnce sync.Once
	wakes      *aircraft.Types
	sizes      *aircraft.Sizes
)

// ClassOf is the class an ICAO type designator flies as, from what is
// published about it: its engines and wingspan in the FAA Aircraft
// Characteristics Database and its wake category in ICAO Doc 8643. A type
// neither publishes flies as a narrowbody, the airline fleet's commonest.
func ClassOf(icaoType string) Class {
	tablesOnce.Do(func() {
		wakes, sizes = aircraft.Doc8643(), aircraft.FAACharacteristics()
	})
	designator := strings.ToUpper(strings.TrimSpace(icaoType))
	size, sized := sizes.AircraftSize(context.Background(), designator)
	wake, waked := wakes.WakeCategory(context.Background(), designator)
	switch {
	case sized && size.Engine == "piston":
		return ClassPiston
	case sized && size.Engine == "turboprop":
		return ClassTurboprop
	case waked && (wake == contract.WakeHeavy || wake == contract.WakeSuper):
		return ClassWidebody
	case waked && wake == contract.WakeLight:
		return ClassLightJet
	case sized && size.WingspanFt > 0 && size.WingspanFt < regionalSpanFt:
		return ClassRegional
	}
	return ClassNarrowbody
}

// PerformanceOf is the performance of an ICAO type designator: its class's, and its
// own size.
func PerformanceOf(icaoType string) Performance {
	perf := performances[ClassOf(icaoType)]
	if size, sized := sizes.AircraftSize(context.Background(), strings.ToUpper(strings.TrimSpace(icaoType))); sized {
		perf.Size = Size{LengthM: size.LengthFt * metresPerFoot, WingspanM: size.WingspanFt * metresPerFoot,
			NoseGearAheadM: size.NoseGearAheadMeters()}
	}
	return perf
}
