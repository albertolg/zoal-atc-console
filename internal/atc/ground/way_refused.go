package ground

import (
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Who an aircraft waits for.
//
// An aircraft can wait for pavement for an hour with nothing said and nothing recorded, and
// afterwards nobody can tell whose it was. So each time that is somebody else it is recorded.
// Nothing is decided from it.
const eventWayRefused = "ground.way_refused"

// wayRefused is who holds, or stands on, the pavement an aircraft waits for.
type wayRefused struct {
	By []string `json:"by"`
}

// refusedBy names those a reservation was refused by, in an order that stays the same.
func refusedBy(input contract.Input, conflicts []contract.SurfaceZone) []string {
	names := holdersOf(input, conflicts)
	slices.Sort(names)
	return names
}

// waitsFor is who a held taxi waits for: those holding its pavement, or the traffic on it.
func (h *taxiHeldForTraffic) waitsFor() []string {
	if len(h.By) == 0 && h.Traffic != "" {
		return []string{h.Traffic}
	}
	return h.By
}

// noteRefused records who an aircraft waits for now, where that is not who it waited for
// before.
func noteRefused(rec *recorder, state State, by []string) {
	if len(by) > 0 && !slices.Equal(by, state.WaitsFor) {
		rec.Add(eventWayRefused, wayRefused{By: by})
	}
}
