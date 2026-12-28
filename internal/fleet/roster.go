package fleet

import (
	"context"
	"log/slog"
	"maps"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// roster is whether this console holds the fleet, and the aircraft it keeps
// while it does. The spawner and the operator board and let go through it, and
// the holder saves what is on it, so it is built before all three.
type roster struct {
	store *redisstore.AIAircraftStore
	log   *slog.Logger

	mu sync.Mutex
	// lease is the fleet lease, nil while another console has the fleet.
	lease *gateway.Lease
	// who is each aircraft aboard, for saving it.
	who map[string]aipilot.Aircraft
	// unsaved is the ones among them not saved since they came aboard.
	unsaved map[string]bool
	// records is what a spawner knew of each aircraft adopted by a console
	// with no spawner of its own. It is carried through this console's saves
	// unchanged, because the next console needs it to let the aircraft go.
	records map[string]spawnedAs
}

func newRoster(store *redisstore.AIAircraftStore, log *slog.Logger) *roster {
	return &roster{store: store, log: log, who: map[string]aipilot.Aircraft{},
		unsaved: map[string]bool{}, records: map[string]spawnedAs{}}
}

// Holding is whether this console flies the fleet now.
func (r *roster) Holding() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lease != nil
}

// held is the fleet lease, false while another console has it.
func (r *roster) held() (gateway.Lease, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lease == nil {
		return gateway.Lease{}, false
	}
	return *r.lease, true
}

// take records that this console has the fleet.
func (r *roster) take(lease gateway.Lease) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lease = &lease
}

// giveUp records that it has not.
func (r *roster) giveUp() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lease = nil
}

// boarded records an aircraft this console boarded, so it is saved.
func (r *roster) boarded(aircraft aipilot.Aircraft) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.who[aircraft.FlightID], r.unsaved[aircraft.FlightID] = aircraft, true
}

// aircraft is every aircraft this console has boarded, by flight ID.
func (r *roster) aircraft() map[string]aipilot.Aircraft {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.who)
}

// markSaved records that an aircraft has been saved.
func (r *roster) markSaved(flightID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.unsaved, flightID)
}

// isUnsaved is whether an aircraft aboard has not been saved yet.
func (r *roster) isUnsaved(flightID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unsaved[flightID]
}

// carry keeps the spawner record of an aircraft adopted without a spawner.
func (r *roster) carry(flightID string, as spawnedAs) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records[flightID] = as
}

// carried is the record carry kept, false for an aircraft that has none.
func (r *roster) carried(flightID string) (spawnedAs, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	as, found := r.records[flightID]
	return as, found
}

// drop takes an aircraft this console no longer flies off the roster. What
// was saved of it stays, for the console that flies it now.
func (r *roster) drop(flightID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.who, flightID)
	delete(r.unsaved, flightID)
	delete(r.records, flightID)
}

// left forgets what was kept of an aircraft that left.
func (r *roster) left(ctx context.Context, flightID string) {
	r.drop(flightID)
	lease, held := r.held()
	if !held || lease.Epoch == 0 {
		return
	}
	if err := r.store.Drop(context.WithoutCancel(ctx), flightID, lease.Epoch); err != nil {
		r.log.Warn("ai aircraft not forgotten", "flight_id", flightID, "error", err)
	}
}
