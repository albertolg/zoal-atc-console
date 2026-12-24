package answer

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// unplaced records a transmission a seat heard and could not place. Standby
// says whether the pilot was stood by while an answer was looked for, or
// answered on the spot.
type unplaced struct {
	Standby bool      `json:"standby"`
	Reason  string    `json:"reason,omitempty"`
	Said    string    `json:"said,omitempty"`
	Ordinal uint64    `json:"ordinal,omitempty"`
	TurnID  string    `json:"turnId,omitempty"`
	At      time.Time `json:"at"`
}

// reported names the facts that were said: the keys and not the values,
// because what was said is the transmission.
type reported struct {
	Facts []string `json:"facts,omitempty"`
}

// notAnswered is a request the seat holds no fact for, or every way of not
// knowing which fact was wanted, with the reason. For a request placed
// elsewhere the reason is the model's own words, kept for the record and never
// spoken.
type notAnswered struct {
	Reason string `json:"reason,omitempty"`
	// Option is what the pilot was told to do instead, by key, when the
	// explanation chose one.
	Option string `json:"option,omitempty"`
}

// retired takes the outstanding question off the state, whatever happened to
// it, so no path can answer a pilot and leave it standing. deferred is the
// answer waiting once for a transmission the pilot has made since.
type (
	retired  struct{}
	deferred struct{}
)

// lookedUp is a question that went to the open tier: what was asked, what the
// tools returned, and what was said or why nothing was.
type lookedUp struct {
	Said   string     `json:"said"`
	Wanted string     `json:"wanted,omitempty"`
	Open   OpenAnswer `json:"open"`
}

// Apply reduces an event this desk recorded onto the outstanding question.
// It reports false for any other event, which is the role's own to reduce.
func (d *Desk) Apply(asked **Question, event contract.DomainEvent) (bool, error) {
	switch event.Kind {
	case d.Unplaced:
		payload, err := contract.DecodeEvent[unplaced](d.Role, event)
		if err != nil {
			return true, err
		}
		if !payload.Standby {
			*asked = nil
			break
		}
		*asked = &Question{Said: payload.Said, Ordinal: payload.Ordinal,
			TurnID: payload.TurnID, AskedAt: payload.At}

	case d.Retired:
		if _, err := contract.DecodeEvent[retired](d.Role, event); err != nil {
			return true, err
		}
		*asked = nil

	case d.Prepared:
		payload, err := contract.DecodeEvent[Reply](d.Role, event)
		if err != nil {
			return true, err
		}
		if *asked != nil {
			(*asked).Prepared = &payload
		}

	case d.Waiting:
		if d.Waiting == "" {
			return false, nil
		}
		payload, err := contract.DecodeEvent[OpenState](d.Role, event)
		if err != nil {
			return true, err
		}
		if *asked != nil {
			(*asked).Open = &payload
		}

	case d.Inquired:
		if d.Inquired == "" {
			return false, nil
		}
		payload, err := contract.DecodeEvent[Inquiring](d.Role, event)
		if err != nil {
			return true, err
		}
		if *asked != nil {
			(*asked).Inquiry = &payload
		}

	case d.Deferred:
		if _, err := contract.DecodeEvent[deferred](d.Role, event); err != nil {
			return true, err
		}
		if *asked != nil {
			(*asked).Deferred = true
		}

	case d.Answered:
		if _, err := contract.DecodeEvent[reported](d.Role, event); err != nil {
			return true, err
		}

	case d.LookedUp:
		if d.LookedUp == "" {
			return false, nil
		}
		if _, err := contract.DecodeEvent[lookedUp](d.Role, event); err != nil {
			return true, err
		}

	case d.Elsewhere, d.Unanswered:
		if _, err := contract.DecodeEvent[notAnswered](d.Role, event); err != nil {
			return true, err
		}

	default:
		return false, nil
	}
	return true, nil
}
