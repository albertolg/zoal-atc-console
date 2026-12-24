package fleet

import (
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// squawk is the code a flight caught aloft is squawking. It flew from
// somewhere, and an instrument flight is given a discrete code before it
// leaves: nobody in this console cleared it, so nobody here would ever give it
// one, and every airborne capture used to squawk 1200 for its whole flight.
//
// The code comes from the same pool Delivery takes from, under the flight's
// ID, so it is unique among every aircraft on the console's screens and a
// Delivery asking for this flight is handed the same one. The cockpit gives
// it back when the session ends. A pool that cannot be reached falls back to
// a code derived from the flight, as Delivery does, and one with nothing left
// leaves the aircraft on 1200.
func (s *spawner) squawk(ctx context.Context, flightID string) int {
	preferred := derivedSquawk(flightID)
	if s.codes == nil {
		return codeValue(preferred)
	}
	code, assigned, err := s.codes.Assign(ctx, flightID, preferred)
	switch {
	case err != nil:
		s.log.Warn("traffic flight squawks an unreserved code", "flight_id", flightID, "code", preferred, "error", err)
		return codeValue(preferred)
	case !assigned:
		s.log.Warn("traffic flight squawks 1200: no code left to assign", "flight_id", flightID)
		return 1200
	}
	return codeValue(code)
}

// derivedSquawk is where the pool starts looking for a flight, spread across
// the space so two consoles do not contend on one candidate, and the code
// itself where the pool cannot be reached. It is never a reserved code: an
// aircraft squawking 7700 is an emergency to every radar position.
func derivedSquawk(flightID string) string {
	seed := flightID
	for range len(contract.ReservedCodes) + 1 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(seed))
		if code := fmt.Sprintf("%04o", h.Sum32()%4096); contract.DiscreteCode(code) {
			return code
		}
		seed = "again:" + seed
	}
	return "4321"
}

// codeValue is a four-digit code as the number the transponder reports: the
// digits a pilot dials ("4412" is 4412), not their octal value.
func codeValue(code string) int {
	var value int
	_, _ = fmt.Sscanf(code, "%d", &value)
	return value
}

// releaseCode gives back the code a flight that has ended holds, if it holds
// one. Best effort: the code's lease lapses on its own.
func releaseCode(ctx context.Context, codes *redisstore.BeaconStore, flightID string, log *slog.Logger) {
	code, held, err := codes.Held(ctx, flightID)
	if err == nil && held {
		err = codes.Release(ctx, flightID, code)
	}
	if err != nil {
		log.Warn("ai flight's code not given back", "flight_id", flightID, "error", err)
	}
}
