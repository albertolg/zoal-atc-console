package fleet

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// roster is what this console holds of the fleet, the whole of it or some of its
// groups (sharing.go), and the aircraft it keeps while it does. The spawner and the
// operator board and let go through it, and the holder saves what is on it, so it is
// built before all three.
type roster struct {
	store *redisstore.AIAircraftStore
	log   *slog.Logger

	// sharing is how the fleet is shared out, nil where one console flies all of it.
	sharing *sharing

	mu sync.Mutex
	// leases is the fleet lease, or the lease of each group held here, by its name.
	leases map[string]gateway.Lease
	// epochs is the epoch each aircraft flown on from another console's save is saved
	// under (epoch).
	epochs map[string]uint64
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
		leases: map[string]gateway.Lease{}, epochs: map[string]uint64{},
		unsaved: map[string]bool{}, records: map[string]spawnedAs{}}
}

// Holding is whether this console flies the fleet now, or any of its groups.
func (r *roster) Holding() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.leases) > 0
}

// held is the fleet lease, false while another console has it.
func (r *roster) held() (gateway.Lease, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease, held := r.leases[fleetLeaseID]
	return lease, held
}

// holds is whether this console has the lease of this name.
func (r *roster) holds(leaseID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, held := r.leases[leaseID]
	return held
}

// all is every lease this console holds of the fleet.
func (r *roster) all() []gateway.Lease {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Collect(maps.Values(r.leases))
}

// take records that this console has the fleet, or a group of it.
func (r *roster) take(lease gateway.Lease) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.leases[lease.FlightID] = lease
}

// giveUp records that it has not, or not any more.
func (r *roster) giveUp(leaseID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.leases, leaseID)
}

// resumed records an aircraft flown on from another console's save, which was written
// under this epoch. What is saved here has to replace it, and a late save of that
// console's must not replace ours.
//
// Where one console flies the whole fleet, its lease's epoch does both, unless consoles
// that shared it counted past that. A group's lease counts its own epochs, and an
// aircraft changes groups, so there each console that flies an aircraft on counts one
// further.
func (r *roster) resumed(aircraft aipilot.Aircraft, epoch uint64) {
	r.boarded(aircraft)
	r.mu.Lock()
	defer r.mu.Unlock()
	whole := r.leases[fleetLeaseID].Epoch
	if r.sharing != nil || epoch > whole {
		epoch++
	}
	r.epochs[aircraft.FlightID] = max(epoch, whole)
}

// epoch is the one an aircraft is saved under, false while this console may save none.
func (r *roster) epoch(flightID string) (uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lease, whole := r.leases[fleetLeaseID]
	if r.sharing == nil && !whole {
		return 0, false
	}
	return max(r.epochs[flightID], lease.Epoch, 1), true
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
	delete(r.epochs, flightID)
}

// left forgets what was kept of an aircraft that left.
func (r *roster) left(ctx context.Context, flightID string) {
	epoch, held := r.epoch(flightID)
	r.drop(flightID)
	if !held {
		return
	}
	if err := r.store.Drop(context.WithoutCancel(ctx), flightID, epoch); err != nil {
		r.log.Warn("ai aircraft not forgotten", "flight_id", flightID, "error", err)
	}
}
