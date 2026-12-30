package runwayinuse

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A departure with no published SID, that planned no runway its field now departs from, is
// given one by its flight ID, and not the one nearest to where it is.
//
// The nearest changes as the aircraft taxis, and Ground sends it to the new one each time.
// At O'Hare, which publishes no SID, 27L is the nearest from most gates and 28R from the
// taxiway to it: in three hours 30 departures were told "runway change" with the field
// unchanged. They are shared out so that the runways come out even over the days the
// console's timetable recorded, and evenly where it recorded none.

// shared is the runway of such a departure: one of its flow's it can taxi to without
// crossing a runway, or the one picked where it reaches none like that.
func (d *departures) shared(ctx context.Context, flowName string, query contract.RunwayQuery, class string,
	picked navdata.FlowRule) navdata.FlowRule {
	if query.FlightID == "" {
		return picked
	}
	var uses []navdata.FlowRule
	for _, use := range usesFor(d.airport, flowName, query, class, nil) {
		same := func(other navdata.FlowRule) bool { return sameEnd(other.Runway, use.Runway) }
		if !slices.ContainsFunc(uses, same) && d.reaches(*query.Position, use.Runway) {
			uses = append(uses, use)
		}
	}
	if len(uses) == 0 {
		return picked
	}
	shares := d.sharesOf(ctx, flowName)
	part := func(use navdata.FlowRule) float64 { return shares[contract.NormalizeRunway(use.Runway)] }
	whole := 0.0
	for _, use := range uses {
		whole += part(use)
	}
	if whole == 0 {
		part, whole = func(navdata.FlowRule) float64 { return 1 }, float64(len(uses))
	}
	// The first bits decide, and those of a plainer hash differ little between IDs that
	// differ in a few digits.
	hash := sha256.Sum256([]byte(query.FlightID))
	at := float64(binary.BigEndian.Uint32(hash[:])) / (1 << 32) * whole
	for _, use := range uses {
		if at -= part(use); at < 0 {
			return use
		}
	}
	return uses[len(uses)-1]
}

// sharesOf is how many of a flow's recorded departures are left for each runway to take
// once those with a runway of their own have it: as many as bring the runways level.
// Empty where nothing recorded says.
func (d *departures) sharesOf(ctx context.Context, flowName string) map[string]float64 {
	if d.fields.config.Departures == nil {
		return nil
	}
	d.spreading.Lock()
	defer d.spreading.Unlock()
	if shares, known := d.shares[flowName]; known {
		return shares
	}
	recorded, err := d.fields.config.Departures(ctx, d.airport.ICAO)
	if err != nil {
		d.fields.log.Warn("recorded departures not read", "airport", d.airport.ICAO, "error", err)
		return nil
	}
	taken, free := map[string]float64{}, 0.0
	for _, use := range usesFor(d.airport, flowName, contract.RunwayQuery{Operation: contract.RunwayDeparture}, "", nil) {
		taken[contract.NormalizeRunway(use.Runway)] = 0
	}
	for _, departing := range recorded {
		runway := contract.NormalizeRunway(d.airport.Surface.CurrentRunway(departing.Runway))
		if _, used := taken[runway]; used {
			taken[runway] += float64(departing.Flights)
		} else {
			free += float64(departing.Flights)
		}
	}
	shares := levelled(taken, free)
	d.shares[flowName] = shares
	return shares
}

// levelled shares out what is free over the runways so that they come as near level as it
// allows, filling the emptiest first.
func levelled(taken map[string]float64, free float64) map[string]float64 {
	var filled []float64
	for _, flights := range taken {
		filled = append(filled, flights)
	}
	slices.Sort(filled)
	level, below := 0.0, 0.0
	for i, flights := range filled {
		below += flights
		level = (below + free) / float64(i+1)
		if i+1 == len(filled) || level <= filled[i+1] {
			break
		}
	}
	shares := make(map[string]float64, len(taken))
	for runway, flights := range taken {
		shares[runway] = math.Max(0, level-flights)
	}
	return shares
}
