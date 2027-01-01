package fleet

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// whereabouts is the little of an aircraft every console reads of it: enough to say
// whose it is, and for a console flying near it to count it. It is kept beside the
// whole of it (redis.AIAircraftStore), which only the console flying it on reads.
type whereabouts struct {
	FlightID string    `json:"-"`
	SavedAt  time.Time `json:"saved_at"`
	// Group is the group it was last flown in.
	Group string `json:"group,omitempty"`
	// At is where it is, and on the ground the field it is at, which Field names.
	At    motion.Point `json:"at"`
	Field string       `json:"field,omitempty"`
	// Bound is the field one in the air is going to.
	Bound    string               `json:"bound,omitempty"`
	Tuned    contract.FrequencyHz `json:"tuned,omitempty"`
	Callsign string               `json:"callsign,omitempty"`
	Airframe string               `json:"airframe,omitempty"`
	ModeS    uint32               `json:"mode_s,omitempty"`
	Resting  bool                 `json:"resting,omitempty"`
}

// whereIs is where an aircraft is as it is kept. fieldAt is where a field is, nil for
// one nobody knows.
func whereIs(k *kept, savedAt time.Time, fieldAt func(string) *motion.Point) whereabouts {
	w := placed(k.Flown.Flight.State, k.Flown.Origin, k.Flown.Destination, k.Flown.Departed, fieldAt)
	w.FlightID, w.SavedAt = k.Aircraft.FlightID, savedAt
	w.Tuned, w.Callsign, w.ModeS, w.Resting = k.Radio.Tuned, k.Aircraft.Callsign, k.Aircraft.ModeS, k.Flown.Resting
	if k.Spawned != nil {
		w.Airframe = k.Spawned.Airframe
	}
	return w
}

// placed is where an aircraft is: in the air, where it is itself, and on the ground,
// where its field is.
func placed(state motion.State, origin, destination string, departed bool, fieldAt func(string) *motion.Point) whereabouts {
	w := whereabouts{At: state.Position}
	field := strings.ToUpper(strings.TrimSpace(origin))
	if departed || !state.OnGround {
		field = strings.ToUpper(strings.TrimSpace(destination))
	}
	if !state.OnGround {
		w.Bound = field
	} else if at := fieldAt(field); at != nil {
		w.Field, w.At = field, *at
	}
	return w
}

// readWhereabouts reads one as it is listed, false for one listed with nothing.
func readWhereabouts(flightID string, body []byte) (whereabouts, bool) {
	var w whereabouts
	if len(body) == 0 || json.Unmarshal(body, &w) != nil {
		return whereabouts{}, false
	}
	w.FlightID = flightID
	return w, true
}
