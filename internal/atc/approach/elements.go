package approach

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Approach's transmissions instruct, as data (contract/uplink.go). Each
// is built from the record the words were built from, by the same rules: a
// level is a flight level where the field's transition altitude makes it one,
// as levelPhrase says it.

// maintainWithinFt is how close to a level an aircraft already is for the
// level to be one it maintains rather than one it climbs or descends to.
const maintainWithinFt = 300

// assignmentElements is what an assignment says: its level and its heading where it
// does not only carry them on from the assignment before it (LevelKept, HeadingKept),
// and its speed where it changed. What the words say again is sent again.
func (m *Module) assignmentElements(ctx context.Context, input contract.Input, a Assignment, previous *Assignment) []contract.Element {
	var before Assignment
	if previous != nil {
		before = *previous
	}
	var out []contract.Element
	if a.AltitudeFt > 0 && !a.LevelKept {
		out = append(out, m.levelElement(ctx, input, a.AltitudeFt))
	}
	if a.HeadingDeg > 0 && !a.Orbit && !a.HeadingKept {
		out = append(out, contract.FlyHeading(a.HeadingDeg, a.Turn))
	}
	switch {
	case a.SpeedKts > 0 && a.SpeedKts != before.SpeedKts:
		out = append(out, contract.Speed(a.SpeedKts))
	case a.SpeedResumed:
		out = append(out, contract.Actionless(contract.ElementResumeSpeed))
	}
	return out
}

// altitudeAt is a level as this field says it: a flight level or feet.
func (m *Module) altitudeAt(ctx context.Context, input contract.Input, feet int) contract.Altitude {
	airport := m.airportFor(ctx, input)
	if airport.FlightLevel(float64(feet)) {
		return contract.FlightLevelOf(feet / 100)
	}
	return contract.FeetOf(feet)
}

// levelElement is a level from where the aircraft is.
func (m *Module) levelElement(ctx context.Context, input contract.Input, feet int) contract.Element {
	altitude := m.altitudeAt(ctx, input, feet)
	observed := input.World.Ownship.AltitudeFtMSL
	switch {
	case observed <= 0:
		return contract.Descend(altitude)
	case math.Abs(observed-float64(feet)) < maintainWithinFt:
		return contract.Maintain(altitude)
	case float64(feet) > observed:
		return contract.Climb(altitude)
	}
	return contract.Descend(altitude)
}

// elements is an approach clearance, with the turn onto final before it and the
// speed after, as the words have them.
func (c *Clearance) elements() []contract.Element {
	var out []contract.Element
	if c.HeadingDeg > 0 {
		out = append(out, contract.FlyHeading(c.HeadingDeg, c.Turn))
	}
	if c.Kind == "visual" {
		out = append(out, contract.OnRunway(contract.ElementClearedVisual, c.Runway))
	} else {
		element := contract.Element{Kind: contract.ElementClearedApproach, Procedure: c.Ident, Runway: c.Runway, Fix: c.From}
		if c.FromFt > 0 {
			crossing := contract.FeetOf(c.FromFt)
			element.Altitude = &crossing
		} else {
			element.Altitude = c.Until
		}
		out = append(out, element)
	}
	if c.SpeedKts > 0 {
		out = append(out, contract.Speed(c.SpeedKts))
	}
	return out
}
