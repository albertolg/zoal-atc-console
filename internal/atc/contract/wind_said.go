package contract

import (
	"fmt"
	"strconv"
)

// WindLines names the sentences of a seat's messages that a wind is said with.
// Which ones, and whether a speed carries its unit, is the seat's choice.
type WindLines struct {
	Calm string
	// Variable is filled with {speed}.
	Variable string
	// Steady is filled with {direction} and {speed}.
	Steady string
	// Gusting is filled with {wind}, the steady wind already said, and {speed}.
	Gusting string
	// Unit is filled with {speed} and said wherever a speed is; empty says the
	// speed bare.
	Unit string
}

// Wind is a reported wind said with the lines given, or nil when the report
// has no wind in it. Calm and variable are reports of their own rather than a
// direction of zero, because they are what the station said.
func (m *Messages) Wind(wind Wind, lines WindLines) Words {
	speed := func(kts int) Words {
		said := SaidDigits(strconv.Itoa(kts))
		if lines.Unit == "" {
			return said
		}
		return m.Line(lines.Unit, "speed", said)
	}
	switch {
	case wind.Calm:
		return m.Line(lines.Calm)
	case wind.SpeedKts <= 0:
		return nil
	case wind.Variable:
		return m.Line(lines.Variable, "speed", speed(wind.SpeedKts))
	}
	said := m.Line(lines.Steady,
		"direction", SaidDigits(fmt.Sprintf("%03d", wind.DirectionDeg)), "speed", speed(wind.SpeedKts))
	if wind.GustKts > wind.SpeedKts {
		said = m.Line(lines.Gusting, "wind", said, "speed", speed(wind.GustKts))
	}
	return said
}
