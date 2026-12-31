package fleet

import (
	"context"
	"math"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// An aircraft is put in the air only with clear sky around it. No controller has it
// before it is there, so none can have kept anybody away, and the gap to land in
// (metering.go) is only to arrivals for its own runway. At a simulated Denver (kden/13,
// 31 December 2026) UAL1424 was put 2.2 miles beside UAL631, 218 feet above it and
// established for the other parallel. They came within a mile at one level.

const (
	// entryClearNM and entryClearFt are how near, both at once, another aircraft may
	// not be: radar separation (3 miles and 1,000 feet) and room for the first call to
	// be made and answered.
	entryClearNM = 5.0
	entryClearFt = 1500.0
)

// airborneAt is an aircraft in the air, and the altitude it is at.
type airborneAt struct {
	at         motion.Point
	altitudeFt float64
}

// clearSky reports whether an aircraft put in the air here would have nobody near it:
// none of this fleet, no real pilot and none another console flies.
func (s *spawner) clearSky(ctx context.Context, here motion.State) (bool, error) {
	near := func(other airborneAt) bool {
		return math.Abs(other.altitudeFt-here.AltitudeFt) < entryClearFt &&
			motion.DistanceNM(other.at, here.Position) < entryClearNM
	}
	if slices.ContainsFunc(s.fleet.airborne(), near) {
		return false, nil
	}
	records, err := s.flights.List(ctx)
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(records, func(record flight.Record) bool {
		o := record.Ownship
		// This console's own were looked at above, at a newer position than their
		// records hold.
		return record.Connected && !o.OnGround && (o.LatitudeDeg != 0 || o.LongitudeDeg != 0) &&
			!(flight.Simulated(record.ID) && s.fleet.has(record.ID)) &&
			near(airborneAt{at: o.Position(), altitudeFt: o.AltitudeFtMSL})
	}), nil
}
