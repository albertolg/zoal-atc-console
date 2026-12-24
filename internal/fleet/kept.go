package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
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

// adopt flies on every saved aircraft nobody flies. One whose lease another
// console still holds is tried again next tick: the console that let it go
// releases it, and one that died lets it lapse.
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
			s.log.Warn("kept ai aircraft unreadable", "flight_id", record.FlightID, "error", err)
			_ = s.store.Drop(ctx, record.FlightID, epoch)
			continue
		}
		if err := s.fleet.resume(record.FlightID, k.Flown); err != nil {
			s.log.Warn("kept ai aircraft cannot fly on", "flight_id", record.FlightID, "error", err)
			_ = s.store.Drop(ctx, record.FlightID, epoch)
			continue
		}
		if err := s.cockpit.Resume(ctx, k.Aircraft, s.fleet.position(record.FlightID), k.Radio); err != nil {
			s.fleet.remove(record.FlightID)
			if !errors.Is(err, gateway.ErrFlightOwned) {
				s.log.Warn("kept ai aircraft not boarded", "flight_id", record.FlightID, "error", err)
			}
			continue
		}
		if k.Mind != nil {
			s.pilots.Resume(record.FlightID, *k.Mind)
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

// save writes every aircraft aboard under the fleet epoch, and reports false
// when a newer holder has written one: this console no longer flies the fleet.
func (s *holder) save(ctx context.Context, now time.Time) bool {
	lease, held := s.held()
	if !held {
		return true
	}
	who := s.aircraft()
	for _, id := range s.cockpit.Aboard() {
		aircraft, known := who[id]
		if !known {
			continue
		}
		body, ok := s.keep(aircraft)
		if !ok {
			continue
		}
		written, err := s.store.Save(ctx, id, lease.Epoch, body, now)
		if err != nil {
			s.log.Warn("ai aircraft not saved", "flight_id", id, "error", err)
			continue
		}
		if !written {
			return false
		}
	}
	return true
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
