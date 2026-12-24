package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What Departure's transmissions instruct, as data (contract/uplink.go). Each
// is built from the record the words were built from, by the same rules: a
// level is a flight level where the field's transition altitude makes it one,
// as assignWords says it.

// levelElement is a level assigned: a climb or a descent from where the
// aircraft is, said the way assignWords says it.
func (m *Module) levelElement(ctx context.Context, input contract.Input, feet int) contract.Element {
	field, _ := m.field(ctx, input)
	altitude := contract.FeetOf(feet)
	if field.FlightLevel(float64(feet)) {
		altitude = contract.FlightLevelOf(feet / 100)
	}
	if observed := input.World.Ownship.AltitudeFtMSL; observed > 0 && float64(feet) < observed {
		return contract.Descend(altitude)
	}
	return contract.Climb(altitude)
}

// elements is a vector: the heading, or the direct to the fix it ended at.
func (v *Vector) elements() []contract.Element {
	if v.Direct {
		if v.Toward == "" {
			return nil
		}
		return []contract.Element{contract.DirectTo(v.Toward)}
	}
	if v.HeadingDeg <= 0 {
		return nil
	}
	return []contract.Element{contract.FlyHeading(v.HeadingDeg, contract.TurnEither)}
}

// elements is a speed restriction, or its end.
func (s *Speed) elements() []contract.Element {
	if s.Kts > 0 {
		return []contract.Element{contract.Speed(s.Kts)}
	}
	return []contract.Element{contract.Actionless(contract.ElementResumeSpeed)}
}

func resumeNavigation() []contract.Element {
	return []contract.Element{contract.Actionless(contract.ElementResumeNavigation)}
}
