package departure

import (
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The departure release, Departure's side (FAA JO 7110.65 4-3-4).
//
// A tower with no radar position of its own asks the seat the centre works
// the field's Departure from before it lets an IFR departure go, and this is
// that seat answering. It releases: nothing this position holds about the
// aircraft it has not met yet says otherwise. Holding a departure for traffic
// already airborne is a decision about two aircraft, and Departure's state is
// one flight's, so it is not made here.

const (
	coordinationReleaseRequest = "tower.release_request"
	coordinationReleased       = "departure.released"
)

// releaseAnswer is the request echoed back, so the tower can tell its answer
// from a stale one.
type releaseAnswer struct {
	RequestID string `json:"requestId"`
	Runway    string `json:"runway"`
}

// release answers a tower's release request: released.
func (m *Module) release(input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	var asked releaseAnswer
	if json.Unmarshal(event.Payload, &asked) != nil || asked.RequestID == "" {
		return rec.Silent("departure_release_request_unreadable")
	}
	rec.Tell(contract.CoordinationEffect{
		Kind: coordinationReleased, From: contract.RoleDeparture, To: contract.RoleTower,
		StationID: event.FromStation,
	}, asked)
	return rec.Silent("departure_released")
}
