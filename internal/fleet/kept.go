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
	aboard := map[string]bool{}
	for _, id := range s.cockpit.Aboard() {
		aboard[id] = true
	}
	lease, held := s.held()
	if !held && s.sharing == nil {
		return
	}
	saved, err := s.keptForUs(ctx, aboard, now)
	if err != nil {
		s.log.Warn("kept ai aircraft not read", "error", err)
		return
	}
	var boarding []redisstore.KeptAircraft
	who, expected := map[string]kept{}, map[string]keptFlight{}
	for _, record := range saved {
		// One nobody flies may be given up by whoever finds it so, but not one saved
		// again since.
		epoch := max(lease.Epoch, record.Epoch)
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
	clear(s.busy)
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
			// Now, not at the sky's next step: it reports as soon as it is boarded.
			s.fleet.flyTo(time.Now().Add(Lead))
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
				s.giveUpOn(ctx, record.FlightID, max(lease.Epoch, record.Epoch), err)
			case errors.Is(err, errNotKept):
				s.fleet.remove(record.FlightID)
			case !errors.Is(err, gateway.ErrFlightOwned):
				s.log.Warn("kept ai aircraft not boarded", "flight_id", record.FlightID, "error", err)
			case now.Sub(record.SavedAt) < leaseLifetimes*s.renewEvery:
				// Saved within a lease's lifetime and its own lease held: the
				// console that had the fleet is flying it still.
				s.elsewhere++
				if s.sharing != nil {
					s.busy[s.adopting[record.FlightID]] = true
				}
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
		s.resumed(k.Aircraft, record.Epoch)
		if s.sharing != nil {
			s.groups[record.FlightID] = s.adopting[record.FlightID]
		}
		s.log.Info("ai aircraft flown on", "flight_id", record.FlightID, "callsign", k.Aircraft.Callsign,
			"saved_at", record.SavedAt, "saved_by_epoch", record.Epoch)
	}
}

// keptForUs is every saved aircraft this console is to fly on and has not aboard: where
// the fleet is shared, those in its own groups. What the others fly is told to the
// spawner, which counts it beside its own.
func (s *holder) keptForUs(ctx context.Context, aboard map[string]bool, now time.Time) ([]redisstore.KeptAircraft, error) {
	listed, err := s.store.Listed(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	var others []whereabouts
	where := map[string][]byte{}
	for id, body := range listed {
		if aboard[id] {
			continue
		}
		w, said := readWhereabouts(id, body)
		// One that says nothing, or nothing new for so long, is read whole: it may be
		// for nobody to fly on.
		if s.sharing != nil && said && now.Sub(w.SavedAt) < keptFor {
			others = append(others, w)
			if !s.sharing.flies(&w) {
				continue
			}
		}
		ids, where[id] = append(ids, id), body
	}
	if s.sharing != nil {
		s.spawner.others = others
	}
	clear(s.adopting)
	saved, err := s.store.GetAll(ctx, ids)
	if err != nil || s.sharing == nil {
		return saved, err
	}
	return slices.DeleteFunc(saved, func(record redisstore.KeptAircraft) bool {
		var k kept
		if now.Sub(record.SavedAt) > keptFor || json.Unmarshal(record.Body, &k) != nil {
			return false // given up below, whosever it was
		}
		w := s.whereKept(ctx, &k, record.SavedAt, where[record.FlightID])
		s.adopting[record.FlightID] = s.sharing.division.belongs(&w)
		return !s.sharing.flies(&w)
	}), nil
}

// whereKept is where a saved aircraft is, in the group its save was listed in.
func (s *holder) whereKept(ctx context.Context, k *kept, savedAt time.Time, listed []byte) whereabouts {
	w := whereIs(k, savedAt, s.fieldAt(ctx))
	if said, found := readWhereabouts(k.Aircraft.FlightID, listed); found {
		w.Group = said.Group
	}
	return w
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

// save writes every aircraft aboard, the resting ones only every saveRestingEvery or
// when they are new, and answers the ones a newer holder has written: this console no
// longer flies those, and where it flew the whole fleet, none of it.
func (s *holder) save(ctx context.Context, now time.Time) []string {
	who := s.aircraft()
	resting := now.Sub(s.savedResting) >= saveRestingEvery
	if resting {
		s.savedResting = now
	}
	var refused []string
	for _, id := range s.cockpit.Aboard() {
		aircraft, known := who[id]
		if !known || aircraft.Unattended && !resting && !s.isUnsaved(id) {
			continue
		}
		if s.saveOne(ctx, aircraft, now) {
			continue
		}
		refused = append(refused, id)
		if s.sharing == nil {
			break
		}
	}
	return refused
}

// saveOne writes one aircraft under its epoch (roster.epoch), and reports false when a
// newer holder has written it. One that could not be written is logged.
func (s *holder) saveOne(ctx context.Context, aircraft aipilot.Aircraft, now time.Time) bool {
	epoch, held := s.epoch(aircraft.FlightID)
	if !held {
		return true
	}
	k, body, ok := s.keep(aircraft)
	if !ok {
		return true
	}
	w := whereIs(k, now, s.fieldAt(ctx))
	w.Group = s.groups[aircraft.FlightID]
	where, err := json.Marshal(w)
	if err != nil {
		s.log.Warn("ai aircraft's place not encoded", "flight_id", aircraft.FlightID, "error", err)
	}
	written, err := s.store.Save(ctx, aircraft.FlightID, epoch, body, where, now)
	if err != nil {
		s.log.Warn("ai aircraft not saved", "flight_id", aircraft.FlightID, "error", err)
		return true
	}
	s.markSaved(aircraft.FlightID)
	return written
}

// keep is one aircraft as it is kept.
func (s *holder) keep(aircraft aipilot.Aircraft) (*kept, []byte, bool) {
	id := aircraft.FlightID
	flown, ok := s.fleet.state(id)
	if !ok {
		return nil, nil, false
	}
	radio, ok := s.cockpit.Radio(id)
	if !ok {
		return nil, nil, false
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
		return nil, nil, false
	}
	return &k, body, true
}
