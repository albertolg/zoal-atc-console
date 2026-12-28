package fleet

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A stand a resting aircraft is on goes to whoever needs it: an arrival, a departure
// or a pilot who loads in there. A resting aircraft is there to be looked at, and never
// at another's cost.

// standsWithinNM is how near its field an arrival is when a stand is made free for
// it: ten minutes or so before Ground names one.
const standsWithinNM = 30.0

// clearStands makes room at every field where aircraft rest: for each arrival on its
// way in a gate it fits, and for a real pilot standing on a resting aircraft's stand
// that stand.
func (s *spawner) clearStands(ctx context.Context, now time.Time) {
	if len(s.rests) == 0 {
		return
	}
	records, err := s.flights.List(ctx)
	if err != nil {
		s.log.Warn("stands not cleared: flights not read", "error", err)
		return
	}
	var onStands []motion.Point
	arriving := map[string][]string{}
	for _, record := range records {
		if flight.Simulated(record.ID) || !here(record, now) {
			continue
		}
		if field, coming := s.descending[record.ID]; coming {
			arriving[field] = append(arriving[field], record.AircraftType)
		}
		if o := record.Ownship; o.OnGround && o.GroundspeedKts < 1 {
			onStands = append(onStands, motion.At(o.LatitudeDeg, o.LongitudeDeg))
		}
	}
	fields := map[string]bool{}
	for id := range s.rests {
		state, _ := s.fleet.Position(id)
		for _, at := range onStands {
			if motion.DistanceNM(at, state.Position)*motion.MetresPerNM <= standReachM {
				s.sendAway(ctx, id, "stand_needed")
				break
			}
		}
		if at, stillThere := s.standOf[id]; stillThere {
			fields[at[0]] = true
		}
	}
	for field := range fields {
		airport, found, err := s.data.dataset.Airport(ctx, field)
		if err != nil || !found {
			continue
		}
		types := arriving[strings.ToUpper(field)]
		types = append(types, s.fleet.comingIn(field, motion.At(airport.LatitudeDeg, airport.LongitudeDeg))...)
		if len(types) > 0 {
			s.clearFor(ctx, field, airport, s.parkedButResting(ctx, airport), types)
		}
	}
}

// clearFor sends resting aircraft away until there is a free stand for each of the
// arriving aircraft types, or none left whose leaving would make one. staying is
// everybody else on the ground. A stand is free
// here as it is for Ground, which chooses it: nobody on the ground within standClear
// of it.
func (s *spawner) clearFor(ctx context.Context, field string, airport *navdata.Airport, staying []parkedAircraft, types []string) {
	stands := airport.Stands
	place := make([]motion.Point, len(stands))
	for i, stand := range stands {
		place[i] = motion.At(stand.LatitudeDeg, stand.LongitudeDeg)
	}
	blocks := func(at, stand motion.Point) bool {
		return motion.DistanceNM(at, stand)*motion.MetresPerNM <= standClear
	}
	resting := s.restingAt(field)
	at := make([]motion.Point, len(resting))
	for i, id := range resting {
		state, _ := s.fleet.Position(id)
		at[i] = state.Position
	}
	// others is whether somebody staying blocks each stand, and by how many of the
	// resting aircraft block it.
	others, by := make([]bool, len(stands)), make([]int, len(stands))
	for _, a := range staying {
		for i := range stands {
			others[i] = others[i] || blocks(a.at, place[i])
		}
	}
	for _, p := range at {
		for i := range stands {
			if blocks(p, place[i]) {
				by[i]++
			}
		}
	}
	take := func(taken int) {
		for i := range stands {
			others[i] = others[i] || i == taken || blocks(place[taken], place[i])
		}
	}
	for _, icaoType := range types {
		fits := standsFor(stands, s.standNeed(ctx, icaoType))
		free := -1
		for _, i := range fits {
			if !others[i] && by[i] == 0 {
				free = i
				break
			}
		}
		for r := 0; free < 0 && r < len(resting); r++ {
			if resting[r] == "" {
				continue
			}
			for _, i := range fits {
				if others[i] || by[i] != 1 || !blocks(at[r], place[i]) {
					continue
				}
				s.sendAway(ctx, resting[r], "stand_needed")
				resting[r], free = "", i
				for j := range stands {
					if blocks(at[r], place[j]) {
						by[j]--
					}
				}
				break
			}
		}
		if free >= 0 {
			take(free)
		}
	}
}

// standsFor is the stands an aircraft is parked at by choice, by their place in the
// list: the airline gates it fits, or where the field has none, any stand it fits.
func standsFor(stands []navdata.Stand, need standNeed) []int {
	var gates, all []int
	for i, stand := range stands {
		if !fitsStand(stand.Width, need.letter) || !takesClass(stand.Classes, need) {
			continue
		}
		all = append(all, i)
		if rank := rankStand(stand, need, ""); !rank.notGate && !rank.otherUse {
			gates = append(gates, i)
		}
	}
	if len(gates) > 0 {
		return gates
	}
	return all
}

// clearForDeparture sends one resting aircraft away for a departure that found no
// stand, or none but a stand airlines do not use, and answers whether it did. For a
// departure that has somewhere to stand, only an aircraft with no next flight goes.
func (s *spawner) clearForDeparture(ctx context.Context, field string, airport *navdata.Airport, found *navdata.Stand, need standNeed, seed string) bool {
	var rank standRank
	if found != nil {
		if rank = rankStand(*found, need, seed); !rank.notGate && !rank.otherUse {
			return false
		}
	}
	others := s.parkedButResting(ctx, airport)
	resting := s.restingAt(field)
	for _, id := range resting {
		if found != nil && s.rests[id].Next != 0 {
			return false
		}
		state, _ := s.fleet.Position(id)
		if !slices.ContainsFunc(standsFor(airport.Stands, need), func(i int) bool {
			at := motion.At(airport.Stands[i].LatitudeDeg, airport.Stands[i].LongitudeDeg)
			return motion.DistanceNM(at, state.Position)*motion.MetresPerNM <= standClear
		}) {
			continue
		}
		stands, parked := maps.Clone(s.stands[field]), slices.Clone(others)
		delete(stands, s.standOf[id][1])
		for _, other := range resting {
			if other != id {
				state, _ := s.fleet.Position(other)
				parked = append(parked, parkedAircraft{at: state.Position, spanM: s.standNeed(ctx, s.roster.aircraft()[other].ICAOType).spanM})
			}
		}
		opened := freeStand(airport.Stands, stands, parked, need, seed)
		if opened == nil {
			continue
		}
		if better := rankStand(*opened, need, seed); found == nil || !better.notGate && !better.otherUse {
			s.sendAway(ctx, id, "stand_needed")
			return true
		}
	}
	return false
}

// parkedButResting is every aircraft on the ground at a field but the resting ones.
func (s *spawner) parkedButResting(ctx context.Context, airport *navdata.Airport) []parkedAircraft {
	var out []parkedAircraft
	for _, a := range s.parked(ctx, airport) {
		if !a.resting {
			out = append(out, a)
		}
	}
	return out
}
