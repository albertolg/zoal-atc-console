package contract

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
)

// LevelAssignment is the altitude a controller has assigned one aircraft.
//
// It is shared for the same reason a runway hold is: the level one position
// gives an aircraft is what another position has to keep its own aircraft clear
// of, and the radar picture cannot show it. An aircraft cleared to FL400 and
// climbing through FL360 shows FL360; the controller working the aircraft four
// miles behind it needs to know that FL400 is taken. At CYYZ on 7 October Toronto
// Centre cleared AC21 and then DAL114, four miles in trail, both to FL400, and
// they levelled off together.
//
// FAA JO 7110.65 4-5-1 and 5-5-4 are the rules it serves: separation is applied
// between what aircraft are cleared to do, not only where they happen to be.
type LevelAssignment struct {
	FlightID   string `json:"flight_id"`
	AltitudeFt int    `json:"altitude_ft"`
	// Role and Station are who assigned it, so a controller refusing a level can
	// say whose traffic it is and an operator can see where it came from.
	Role    Role   `json:"role,omitempty"`
	Station string `json:"station,omitempty"`
	// At is when it was assigned. A later assignment replaces an earlier one and
	// never the other way round, so a console that was overtaken cannot put back
	// a level the aircraft has since been given a new one in place of.
	At time.Time `json:"at"`
	// Until is when the record lapses if nobody assigns again. The store measures
	// it from At rather than from its own clock, so a replay of a past flight
	// keeps the same lifetimes as the flight did.
	Until time.Time `json:"until"`
}

func (a *LevelAssignment) Validate() error {
	if strings.TrimSpace(a.FlightID) == "" {
		return fmt.Errorf("atc contract: level assignment needs a flight")
	}
	if a.AltitudeFt <= 0 {
		return fmt.Errorf("atc contract: level assignment needs an altitude, got %d", a.AltitudeFt)
	}
	if a.At.IsZero() || !a.Until.After(a.At) {
		// A record with no expiry is a level nothing can ever give back. The
		// console that wrote it may be killed before the flight ends.
		return fmt.Errorf("atc contract: level assignment needs a time and an expiry after it")
	}
	return nil
}

// Levels is the level-authority port: what every aircraft has been assigned,
// readable by any position. It is not part of any controller's private state,
// because the question it answers is about an aircraft somebody else is
// working.
type Levels interface {
	// Assign records a level for a flight. An assignment older than the one
	// standing is ignored.
	Assign(ctx context.Context, assignment LevelAssignment) error
	// Assigned is the level standing for a flight, if any.
	Assigned(ctx context.Context, flightID string) (LevelAssignment, bool, error)
}

// HundredsOfFeet is an altitude to the nearest hundred feet, and zero for one
// that is no altitude.
func HundredsOfFeet(feet float64) int {
	if feet <= 0 || math.IsNaN(feet) || math.IsInf(feet, 0) {
		return 0
	}
	return int(math.Round(feet/100)) * 100
}

// SaidFeet is the altitude in feet a judge wrote down for what a pilot said.
//
// It is bounded and never rounded: one that is not a whole hundred feet inside
// the band given is a transcription rather than a request.
func SaidFeet(said string, floorFt, ceilingFt int) (int, bool) {
	feet, digits := 0, false
	for _, char := range said {
		if char < '0' || char > '9' {
			continue
		}
		digits = true
		if feet = feet*10 + int(char-'0'); feet > ceilingFt {
			return 0, false
		}
	}
	if !digits || feet < floorFt || feet%100 != 0 {
		return 0, false
	}
	return feet, true
}

// RecordLevel writes a level a position assigned into the shared record every
// other position separates from. No level, or nowhere to record it, is nothing.
func RecordLevel(ctx context.Context, levels Levels, input Input, role Role, feet int, lifetime time.Duration) {
	if levels == nil || feet <= 0 {
		return
	}
	at := input.Since()
	_ = levels.Assign(ctx, LevelAssignment{
		FlightID: input.Flight.ID, AltitudeFt: feet,
		Role: role, Station: input.Station.ID,
		At: at, Until: at.Add(lifetime),
	})
}
