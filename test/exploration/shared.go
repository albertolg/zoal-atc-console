package exploration

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Shared is the console's shared authorities held in memory: the runway, the
// stands, the surface, beacon codes, strips and levels. They are what the
// Redis stores answer in production, with the same holder rules and none of
// the expiries — an exploration is one flight, and nothing it holds lapses
// before it is given back.
//
// An exploration snapshots them with every state, because a clearance that
// takes the runway changes what the next state is as much as the role's own
// memory does.
type Shared struct {
	mu   sync.Mutex
	data sharedData
}

type sharedData struct {
	Runways map[string]contract.RunwayHold      `json:"runways,omitempty"`
	Stands  map[string]contract.StandHold       `json:"stands,omitempty"`
	Zones   map[string]contract.SurfaceZone     `json:"zones,omitempty"`
	Codes   map[string]string                   `json:"codes,omitempty"`
	Strips  map[string]contract.Strip           `json:"strips,omitempty"`
	Levels  map[string]contract.LevelAssignment `json:"levels,omitempty"`
	// Exchanges is the conversation record, the last few turns, for the one
	// flight an exploration flies.
	Exchanges []contract.Exchange `json:"exchanges,omitempty"`
}

// recentExchanges is how much of the conversation is kept: what any role
// reads of it.
const recentExchanges = 6

func (s *Shared) said(_ string, exchange contract.Exchange) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Exchanges = append(s.data.Exchanges, exchange)
	if len(s.data.Exchanges) > recentExchanges {
		s.data.Exchanges = s.data.Exchanges[len(s.data.Exchanges)-recentExchanges:]
	}
}

// Exchanges is the conversation record.
func (s *Shared) Exchanges() contract.Exchanges {
	return contract.ExchangesFunc(func(_ context.Context, _ string, count int) ([]contract.Exchange, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		recent := s.data.Exchanges
		if count > 0 && len(recent) > count {
			recent = recent[len(recent)-count:]
		}
		return append([]contract.Exchange(nil), recent...), nil
	})
}

func NewShared() *Shared {
	s := &Shared{}
	s.reset()
	return s
}

func (s *Shared) reset() {
	s.data = sharedData{
		Runways: map[string]contract.RunwayHold{}, Stands: map[string]contract.StandHold{},
		Zones: map[string]contract.SurfaceZone{}, Codes: map[string]string{},
		Strips: map[string]contract.Strip{}, Levels: map[string]contract.LevelAssignment{},
	}
}

func (s *Shared) snapshot() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, err := json.Marshal(s.data)
	if err != nil {
		panic(fmt.Sprintf("exploration: snapshot shared state: %v", err))
	}
	return body
}

func (s *Shared) restore(body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reset()
	if err := json.Unmarshal(body, &s.data); err != nil {
		panic(fmt.Sprintf("exploration: restore shared state: %v", err))
	}
	if s.data.Runways == nil {
		s.data.Runways = map[string]contract.RunwayHold{}
	}
	if s.data.Stands == nil {
		s.data.Stands = map[string]contract.StandHold{}
	}
	if s.data.Zones == nil {
		s.data.Zones = map[string]contract.SurfaceZone{}
	}
	if s.data.Codes == nil {
		s.data.Codes = map[string]string{}
	}
	if s.data.Strips == nil {
		s.data.Strips = map[string]contract.Strip{}
	}
	if s.data.Levels == nil {
		s.data.Levels = map[string]contract.LevelAssignment{}
	}
}

// Runways is the runway authority.
func (s *Shared) Runways() contract.Runways { return &sharedRunways{s} }

// Stands is the stand authority.
func (s *Shared) Stands() contract.Stands { return &sharedStands{s} }

// Zones is the surface movement authority.
func (s *Shared) Zones() contract.SurfaceZones { return &sharedZones{s} }

// Codes is the beacon code pool.
func (s *Shared) Codes() contract.BeaconCodes { return &sharedCodes{s} }

// Strips is the public clearance record.
func (s *Shared) Strips() contract.Strips { return &sharedStrips{s} }

// Levels is the level authority.
func (s *Shared) Levels() contract.Levels { return &sharedLevels{s} }

type sharedRunways struct{ s *Shared }

func (r *sharedRunways) Hold(_ context.Context, hold contract.RunwayHold) (contract.RunwayHold, bool, error) {
	if err := hold.Validate(); err != nil {
		return contract.RunwayHold{}, false, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if standing, held := r.s.data.Runways[hold.Key()]; held && standing.FlightID != hold.FlightID {
		return standing, false, nil
	}
	r.s.data.Runways[hold.Key()] = hold
	return hold, true, nil
}

func (r *sharedRunways) Release(_ context.Context, facility, runway, flightID string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	key := (&contract.RunwayHold{Facility: facility, Runway: runway}).Key()
	if standing, held := r.s.data.Runways[key]; held && standing.FlightID == flightID {
		delete(r.s.data.Runways, key)
	}
	return nil
}

type sharedStands struct{ s *Shared }

func (r *sharedStands) Hold(_ context.Context, hold contract.StandHold) (contract.StandHold, bool, error) {
	if err := hold.Validate(); err != nil {
		return contract.StandHold{}, false, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if standing, held := r.s.data.Stands[hold.Key()]; held && standing.FlightID != hold.FlightID {
		return standing, false, nil
	}
	r.s.data.Stands[hold.Key()] = hold
	return hold, true, nil
}

func (r *sharedStands) Release(_ context.Context, facility, stand, flightID string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	key := (&contract.StandHold{Facility: facility, Stand: stand}).Key()
	if standing, held := r.s.data.Stands[key]; held && standing.FlightID == flightID {
		delete(r.s.data.Stands, key)
	}
	return nil
}

type sharedZones struct{ s *Shared }

// zoneKey is one holder's zone on one piece of pavement: a place holds every
// aircraft queued or merging over it, as the Redis store's hash does.
func zoneKey(facility, place, flightID string) string {
	return strings.ToUpper(strings.TrimSpace(facility)) + ":" + strings.TrimSpace(place) + "#" + flightID
}

// Reserve is the Redis store's rule (internal/redis/zone.go) over a map: a
// queue, a merge and a diverge stand together, anything else on the same pavement
// refuses, and a merge onto a join somebody already held reports them.
func (r *sharedZones) Reserve(_ context.Context, zones []contract.SurfaceZone) (contract.SurfaceReservation, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var conflicts, merging []contract.SurfaceZone
	for _, zone := range zones {
		_, mine := r.s.data.Zones[zoneKey(zone.Facility, zone.Place, zone.FlightID)]
		var joined, refused []contract.SurfaceZone
		for _, standing := range r.s.data.Zones {
			if standing.FlightID == zone.FlightID || standing.Key() != zone.Key() {
				continue
			}
			switch {
			case standing.Movement == zone.Movement, zone.Diverges(standing):
			case zone.Merges(standing):
				joined = append(joined, standing)
			default:
				refused = append(refused, standing)
			}
		}
		sortZones(refused)
		conflicts = append(conflicts, refused...)
		if !mine {
			sortZones(joined)
			merging = append(merging, joined...)
		}
	}
	if len(conflicts) > 0 {
		return contract.SurfaceReservation{Conflicts: conflicts}, nil
	}
	for _, zone := range zones {
		r.s.data.Zones[zoneKey(zone.Facility, zone.Place, zone.FlightID)] = zone
	}
	return contract.SurfaceReservation{Granted: true, Merging: merging}, nil
}

// sortZones puts one place's holders, read off a map, in an order a replay
// reproduces.
func sortZones(zones []contract.SurfaceZone) {
	sort.Slice(zones, func(i, j int) bool { return zones[i].FlightID < zones[j].FlightID })
}

func (r *sharedZones) Release(_ context.Context, facility, flightID string, places ...string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for key, zone := range r.s.data.Zones {
		if zone.FlightID != flightID || !strings.EqualFold(zone.Facility, facility) {
			continue
		}
		if len(places) == 0 || contains(places, zone.Place) {
			delete(r.s.data.Zones, key)
		}
	}
	return nil
}

func (r *sharedZones) Held(_ context.Context, facility, flightID string) ([]contract.SurfaceZone, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var held []contract.SurfaceZone
	for _, zone := range r.s.data.Zones {
		if zone.FlightID == flightID && strings.EqualFold(zone.Facility, facility) {
			held = append(held, zone)
		}
	}
	sort.Slice(held, func(i, j int) bool { return held[i].Place < held[j].Place })
	return held, nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

type sharedCodes struct{ s *Shared }

func (r *sharedCodes) Assign(_ context.Context, flightID, preferred string) (string, bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if code, held := r.s.data.Codes[flightID]; held {
		return code, true, nil
	}
	taken := map[string]bool{}
	for _, code := range r.s.data.Codes {
		taken[code] = true
	}
	// The preferred code is derived from the clearance being issued, so a
	// reissued clearance would prefer a different one, and two states that
	// differ only in which four digits the pilot dialled would be counted as
	// two. The lowest free code is as free as any, and the same every time.
	_ = preferred
	code := ""
	{
		for candidate := 0o1001; candidate < 0o7777; candidate++ {
			next := fmt.Sprintf("%04o", candidate)
			if !taken[next] {
				code = next
				break
			}
		}
		if code == "" {
			return "", false, nil
		}
	}
	r.s.data.Codes[flightID] = code
	return code, true, nil
}

func (r *sharedCodes) Release(_ context.Context, flightID, code string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.data.Codes[flightID] == code {
		delete(r.s.data.Codes, flightID)
	}
	return nil
}

type sharedStrips struct{ s *Shared }

func (r *sharedStrips) Post(_ context.Context, strip contract.Strip) (bool, error) {
	if err := strip.Validate(); err != nil {
		return false, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if standing, held := r.s.data.Strips[strip.FlightID]; held && strip.IssuedAt.Before(standing.IssuedAt) {
		return false, nil
	}
	r.s.data.Strips[strip.FlightID] = strip
	return true, nil
}

func (r *sharedStrips) Withdraw(_ context.Context, flightID, clearanceID string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if standing, held := r.s.data.Strips[flightID]; held && standing.ClearanceID == clearanceID {
		delete(r.s.data.Strips, flightID)
	}
	return nil
}

func (r *sharedStrips) Strip(_ context.Context, flightID string) (contract.Strip, bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	strip, held := r.s.data.Strips[flightID]
	return strip, held, nil
}

type sharedLevels struct{ s *Shared }

func (r *sharedLevels) Assign(_ context.Context, assignment contract.LevelAssignment) error {
	if err := assignment.Validate(); err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if standing, held := r.s.data.Levels[assignment.FlightID]; held && assignment.At.Before(standing.At) {
		return nil
	}
	r.s.data.Levels[assignment.FlightID] = assignment
	return nil
}

func (r *sharedLevels) Assigned(_ context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	assignment, held := r.s.data.Levels[flightID]
	return assignment, held, nil
}
