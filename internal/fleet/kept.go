package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// kept is what the fleet keeps of one aircraft: enough for another console
// to fly it on.
type kept struct {
	Aircraft aipilot.Aircraft      `json:"aircraft"`
	Flown    flownState            `json:"flown"`
	Radio    aipilot.Radio         `json:"radio"`
	Mind     *aipilot.MindSnapshot `json:"mind,omitempty"`
	Spawned  *spawnedAs            `json:"spawned,omitempty"`
}

var (
	// errNotKept is an aircraft that left between being listed and adopted.
	errNotKept = errors.New("fleet: the aircraft is no longer kept")
	// errCannotFlyOn is a saved aircraft this build cannot fly.
	errCannotFlyOn = errors.New("fleet: the kept aircraft cannot fly on")
)

// giveUpOn drops what was kept of an aircraft that cannot be flown on, so the
// sweep finds a flight nobody flies and ends it.
func (s *holder) giveUpOn(ctx context.Context, flightID string, epoch uint64, cause error) {
	s.log.Warn("kept ai aircraft cannot fly on", "flight_id", flightID, "error", cause)
	_ = s.store.Drop(ctx, flightID, epoch)
}

// adopt flies on every saved aircraft nobody flies. One whose lease another
// console still holds is tried again next tick: the console that let it go
// releases it, and one that died lets it lapse.
//
// Boarding a whole fleet takes seconds, so first every one of them is put in the
// sky, all together, and flown on from its save. The ones boarded first then
// have the others around them, and so does an aircraft whose neighbour another
// console is still flying: that one is where its newest save has it.
func (s *holder) adopt(ctx context.Context, now time.Time) {
	saved, err := s.store.Load(ctx)
	if err != nil {
		s.log.Warn("kept ai aircraft not read", "error", err)
		return
	}
	aboard := map[string]bool{}
	for _, id := range s.cockpit.Aboard() {
		aboard[id] = true
	}
	lease, held := s.held()
	if !held {
		return
	}
	epoch := lease.Epoch
	var boarding []redisstore.KeptAircraft
	who, expected := map[string]kept{}, map[string]keptFlight{}
	for _, record := range saved {
		if aboard[record.FlightID] {
			continue
		}
		if now.Sub(record.SavedAt) > keptFor {
			// Too long unflown to resume. Without the record the sweep finds
			// a flight nobody flies, and ends it.
			s.log.Info("kept ai aircraft too old to fly on", "flight_id", record.FlightID, "saved_at", record.SavedAt)
			_ = s.store.Drop(ctx, record.FlightID, epoch)
			continue
		}
		var k kept
		if err := json.Unmarshal(record.Body, &k); err != nil {
			s.giveUpOn(ctx, record.FlightID, epoch, err)
			continue
		}
		if s.spawner != nil && k.Spawned != nil {
			s.spawner.expectCall(record.FlightID, *k.Spawned)
		}
		boarding = append(boarding, record)
		who[record.FlightID], expected[record.FlightID] = k, keptFlight{flown: k.Flown, saved: record.Body}
	}
	var pilots []motion.Neighbour
	if len(boarding) > 0 && s.look != nil {
		if pilots, err = s.look(ctx); err != nil {
			s.log.Warn("kept ai aircraft wait: real pilots not read", "error", err)
			return
		}
	}
	s.fleet.expect(expected, pilots)
	// The earliest to call first, so those whose time passed while nobody flew
	// them are given new calls in that order (callsResumed).
	calls := func(record redisstore.KeptAircraft) time.Time {
		if mind := who[record.FlightID].Mind; mind != nil {
			return mind.ReadyAt
		}
		return time.Time{}
	}
	slices.SortStableFunc(boarding, func(a, b redisstore.KeptAircraft) int { return calls(a).Compare(calls(b)) })
	s.elsewhere = 0
	for _, record := range boarding {
		k := who[record.FlightID]
		// What is flown on is read again once the lease is held (Resume): the
		// console letting the aircraft go saves it just before.
		err := s.cockpit.Resume(ctx, k.Aircraft, s.fleet.position(record.FlightID), func(ctx context.Context) (aipilot.Radio, error) {
			newest, found, err := s.store.Get(ctx, record.FlightID)
			if err != nil {
				return aipilot.Radio{}, err
			}
			if !found {
				return aipilot.Radio{}, errNotKept
			}
			record, k = newest, kept{}
			if err := json.Unmarshal(newest.Body, &k); err != nil {
				return aipilot.Radio{}, errors.Join(errCannotFlyOn, err)
			}
			if err := s.fleet.resume(newest.FlightID, &k.Flown, newest.Body); err != nil {
				return aipilot.Radio{}, errors.Join(errCannotFlyOn, err)
			}
			if s.spawner != nil {
				s.spawner.callsResumed(newest.FlightID, &k, newest.SavedAt, now)
			}
			if k.Mind != nil {
				// Before the radio is on, or a menu that arrives first is lost.
				s.pilots.Resume(newest.FlightID, *k.Mind)
			}
			return k.Radio, nil
		})
		if err != nil {
			s.pilots.Forget(record.FlightID)
			// Whoever flies it, it is still there, unless nobody ever will.
			s.fleet.unclaim(record.FlightID)
			switch {
			case errors.Is(err, errCannotFlyOn):
				s.fleet.remove(record.FlightID)
				s.giveUpOn(ctx, record.FlightID, epoch, err)
			case errors.Is(err, errNotKept):
				s.fleet.remove(record.FlightID)
			case !errors.Is(err, gateway.ErrFlightOwned):
				s.log.Warn("kept ai aircraft not boarded", "flight_id", record.FlightID, "error", err)
			case now.Sub(record.SavedAt) < leaseLifetimes*s.renewEvery:
				// Saved within a lease's lifetime and its own lease held: the
				// console that had the fleet is flying it still.
				s.elsewhere++
			}
			continue
		}
		if as, found := spawnedRecord(record.FlightID, k.Spawned); found {
			if s.spawner != nil {
				s.spawner.adopt(record.FlightID, as)
			} else {
				s.carry(record.FlightID, as)
			}
		}
		s.boarded(k.Aircraft)
		s.log.Info("ai aircraft flown on", "flight_id", record.FlightID, "callsign", k.Aircraft.Callsign,
			"saved_at", record.SavedAt, "saved_by_epoch", record.Epoch)
	}
}

// spawnedRecord is what the spawner knew of a saved aircraft. One saved
// without it is a timetable flight still when its flight ID names one: its
// stand and stop time are lost, and the spawner lets it go as it would any
// other it spawned. Only an operator's aircraft has no record.
func spawnedRecord(flightID string, saved *spawnedAs) (spawnedAs, bool) {
	if saved != nil {
		return *saved, true
	}
	id, ok := timetableOf(flightID)
	if !ok {
		return spawnedAs{}, false
	}
	return spawnedAs{Timetable: id}, true
}

// save writes every aircraft aboard under the fleet epoch, the resting ones only
// every saveRestingEvery or when they are new, and reports false
// when a newer holder has written one: this console no longer flies the fleet.
func (s *holder) save(ctx context.Context, now time.Time) bool {
	if !s.Holding() {
		return true
	}
	who := s.aircraft()
	resting := now.Sub(s.savedResting) >= saveRestingEvery
	if resting {
		s.savedResting = now
	}
	for _, id := range s.cockpit.Aboard() {
		aircraft, known := who[id]
		if !known || aircraft.Unattended && !resting && !s.isUnsaved(id) {
			continue
		}
		if !s.saveOne(ctx, aircraft, now) {
			return false
		}
	}
	return true
}

// saveOne writes one aircraft under the fleet epoch, and reports false when a
// newer holder has written it. One that could not be written is logged.
func (s *holder) saveOne(ctx context.Context, aircraft aipilot.Aircraft, now time.Time) bool {
	lease, held := s.held()
	if !held {
		return true
	}
	body, ok := s.keep(aircraft)
	if !ok {
		return true
	}
	written, err := s.store.Save(ctx, aircraft.FlightID, lease.Epoch, body, now)
	if err != nil {
		s.log.Warn("ai aircraft not saved", "flight_id", aircraft.FlightID, "error", err)
		return true
	}
	s.markSaved(aircraft.FlightID)
	return written
}

// keep is one aircraft as it is kept.
func (s *holder) keep(aircraft aipilot.Aircraft) ([]byte, bool) {
	id := aircraft.FlightID
	flown, ok := s.fleet.state(id)
	if !ok {
		return nil, false
	}
	radio, ok := s.cockpit.Radio(id)
	if !ok {
		return nil, false
	}
	k := kept{Aircraft: aircraft, Flown: flown, Radio: radio}
	if mind, found := s.pilots.Snapshot(id); found {
		k.Mind = &mind
	}
	if s.spawner != nil {
		if as, found := s.spawner.record(id); found {
			k.Spawned = &as
		}
	}
	if k.Spawned == nil {
		if as, found := s.carried(id); found {
			k.Spawned = &as
		}
	}
	body, err := json.Marshal(k)
	if err != nil {
		s.log.Warn("ai aircraft not encoded", "flight_id", id, "error", err)
		return nil, false
	}
	return body, true
}
