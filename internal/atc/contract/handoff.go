package contract

import (
	"encoding/json"
	"slices"
	"time"
)

// The handoff protocol between radar positions (docs/architecture/handoffs.md).
//
// A handoff used to be one-sided: the position handing an aircraft on told the
// pilot "contact X" in the same breath as it told X, and X then decided for
// itself, by its own rules, whether the aircraft was its own. Where the two
// rules disagreed the aircraft came straight back, and the pilot was bounced
// between them: Montreal and Toronto, Toronto Center and Billy Bishop Approach,
// Seoul Departure and Osan, Incheon and Shanghai.
//
// So a radar position now offers an aircraft before it moves the pilot. The
// receiving position answers, and only an accepted offer — or one nobody
// answered in time — is followed by "contact X". A refused one leaves the
// aircraft where it is. The kinds and their envelope are shared because every
// radar role has to speak them to every other; what each role offers, and
// when it refuses, stays its own.
const (
	// CoordinationHandoffOffer asks the receiving position whether it takes
	// the aircraft. Nothing is said to the pilot.
	CoordinationHandoffOffer = "handoff.offer"
	// CoordinationHandoffAccepted is the receiving position taking it.
	CoordinationHandoffAccepted = "handoff.accepted"
	// CoordinationHandoffRefused is the receiving position declining it,
	// which a role does only where taking it would mean handing it straight
	// back to the position offering it.
	CoordinationHandoffRefused = "handoff.refused"
)

// HandoffAnswerWindow is how long an offering position waits for an answer
// before transferring the aircraft anyway. Silence is not refusal: a position
// that cannot be reached must not strand an aircraft with one that is about to
// lose it.
const HandoffAnswerWindow = 8 * time.Second

// HandoffRefusalHold is how long a refused offer is not made again to the same
// position. The aircraft keeps moving, and the answer may change.
const HandoffRefusalHold = 2 * time.Minute

// HandoffAnswer is the payload of an accepted or refused offer.
type HandoffAnswer struct {
	// Station is the position answering.
	Station string `json:"station,omitempty"`
	// Reason is why an offer was refused, for the log.
	Reason string `json:"reason,omitempty"`
}

// OfferHandoff is the coordination that offers this aircraft to a position.
// The ID names the offer, so its answer can be told from a stale one.
func OfferHandoff(from Role, to StationView, offer string) CoordinationEffect {
	return CoordinationEffect{
		Kind: CoordinationHandoffOffer, From: from, To: to.Role,
		StationID: to.ID, Offer: offer, ChannelHz: to.FrequencyHz,
	}
}

// AnswerHandoff is a receiving position's answer to an offer, addressed to the
// position that made it.
func AnswerHandoff(offer CoordinationEvent, from Role, station string, accepted bool, reason string) CoordinationEffect {
	kind := CoordinationHandoffAccepted
	if !accepted {
		kind = CoordinationHandoffRefused
	}
	body, _ := json.Marshal(HandoffAnswer{Station: station, Reason: reason})
	return CoordinationEffect{
		Kind: kind, From: from, To: offer.From,
		StationID: offer.FromStation, Offer: offer.Offer, Payload: body,
	}
}

// IsHandoffAnswer reports an accepted or refused offer.
func (e *CoordinationEvent) IsHandoffAnswer() bool {
	return e.Kind == CoordinationHandoffAccepted || e.Kind == CoordinationHandoffRefused
}

// HandoffAnswer decodes an answer's payload.
func (e *CoordinationEvent) HandoffAnswer() HandoffAnswer {
	var answer HandoffAnswer
	_ = json.Unmarshal(e.Payload, &answer)
	return answer
}

// PendingOffer is a handoff a position has offered: everything it needs to
// make the transfer once the offer is accepted, or goes unanswered.
type PendingOffer struct {
	ID          string      `json:"id"`
	Station     string      `json:"station"`
	Role        Role        `json:"role"`
	FrequencyHz FrequencyHz `json:"frequencyHz,omitempty"`
	// Words are the "contact" instruction the transfer will say, in English,
	// and Said the same instruction in every other language.
	Words string              `json:"words,omitempty"`
	Said  map[Language]string `json:"said,omitempty"`
	At    time.Time           `json:"at"`
	// CheckIn is an offer made in answer to the pilot's first call, which a
	// refusal has to answer in its place.
	CheckIn bool `json:"checkIn,omitempty"`
}

// HandoffAnswered is an offer's answer as the offering position records it.
type HandoffAnswered struct {
	Offer    string    `json:"offer"`
	Station  string    `json:"station,omitempty"`
	Accepted bool      `json:"accepted,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	At       time.Time `json:"at"`
}

// HandoffOffers is a position's side of the protocol for one aircraft: the
// offer outstanding, the one accepted and not yet acted on, and the last
// refusal.
type HandoffOffers struct {
	Pending   *PendingOffer `json:"pending,omitempty"`
	Accepted  *PendingOffer `json:"accepted,omitempty"`
	RefusedBy string        `json:"refusedBy,omitempty"`
	RefusedAt time.Time     `json:"refusedAt"`
}

// HandoffStep is what a position about to hand an aircraft on does now.
type HandoffStep int

const (
	// HandoffTransfer tell the pilot. The receiver accepted, or is not a
	// radar position and is not asked.
	HandoffTransfer HandoffStep = iota
	// HandoffOfferFirst ask the receiver first, and say nothing.
	HandoffOfferFirst
	// HandoffWait an offer to this receiver is already outstanding.
	HandoffWait
	// HandoffKeep this receiver refused it recently; keep the aircraft.
	HandoffKeep
)

// Step is what to do about handing the aircraft to this position now.
func (h *HandoffOffers) Step(to StationView, now time.Time) HandoffStep {
	if !to.Role.Radar() || (h.Accepted != nil && h.Accepted.Station == to.ID) {
		return HandoffTransfer
	}
	if h.RefusedBy == to.ID && now.Sub(h.RefusedAt) < HandoffRefusalHold {
		return HandoffKeep
	}
	if h.Pending != nil && h.Pending.Station == to.ID && now.Sub(h.Pending.At) < 2*HandoffAnswerWindow {
		return HandoffWait
	}
	return HandoffOfferFirst
}

// Offered records an offer made.
func (h *HandoffOffers) Offered(offer PendingOffer) {
	h.Pending, h.Accepted = &offer, nil
}

// Answered records an answer. One that is not about the outstanding offer is
// stale and changes nothing.
func (h *HandoffOffers) Answered(answer HandoffAnswered) {
	if h.Pending == nil || h.Pending.ID != answer.Offer {
		return
	}
	offer := *h.Pending
	h.Pending = nil
	if answer.Accepted {
		h.Accepted = &offer
		return
	}
	h.RefusedBy, h.RefusedAt = offer.Station, answer.At
}

// Transferred records the pilot told: nothing is outstanding any more.
func (h *HandoffOffers) Transferred() { h.Pending, h.Accepted = nil, nil }

// Answers reports whether this answer is about the outstanding offer.
func (h *HandoffOffers) Answers(offer string) bool {
	return h.Pending != nil && h.Pending.ID == offer
}

// Radar reports a role that takes part in the handoff protocol: the positions
// that work aircraft by radar or procedure in the air. Tower and the surface
// positions keep their own coordination.
func (r Role) Radar() bool {
	switch r {
	case RoleDeparture, RoleApproach, RoleCenter, RoleOceanic:
		return true
	}
	return false
}

// HandoffDesk is one role's side of the protocol's bookkeeping: the records it
// keeps and the coordination it addresses, under that role's own event and
// timer names.
//
// It decides nothing and speaks to nobody. When to offer, whether an aircraft
// offered here would only be handed back, what a refusal leaves the pilot
// hearing and what the transfer says are each role's own; what an offer's
// record holds, which answer is stale and what silence means are the protocol,
// and are written once.
type HandoffDesk struct {
	Role Role
	// Offered and Answered are the role's event kinds, and AnswerDue the kind
	// of the timer that bounds the wait for an answer.
	Offered, Answered, AnswerDue string
}

// HandoffVerdict is what a receiver's answer means for the offer it answers.
type HandoffVerdict int

const (
	// HandoffStale not about the outstanding offer. Nothing changes.
	HandoffStale HandoffVerdict = iota
	// HandoffAccepted the receiver has the aircraft; the pilot may be told.
	HandoffAccepted
	// HandoffRefused the receiver declined; the aircraft stays here.
	HandoffRefused
)

// Offer records an offer of this aircraft to the next position and addresses
// it, and returns the deadline after which silence is a transfer. checkIn
// marks an offer made in answer to the pilot's first call.
func (d *HandoffDesk) Offer(rec *Recorder, input Input, next StationView, words Words, checkIn bool) TimerChange {
	offer := PendingOffer{
		ID: input.EventID + ":offer", Station: next.ID, Role: next.Role,
		FrequencyHz: next.FrequencyHz, Words: words.In(LanguageEnglish), Said: EveryOther(words),
		At: input.Since(), CheckIn: checkIn,
	}
	rec.Add(d.Offered, offer)
	rec.Coordination = append(rec.Coordination, OfferHandoff(d.Role, next, offer.ID))
	return TimerChange{ID: offer.ID, Kind: d.AnswerDue, Deadline: input.Since().Add(HandoffAnswerWindow)}
}

// Heard reads the receiver's answer to an offer this position made, and
// records it unless it is stale. The offer comes back so an accepted one can
// be acted on.
func (d *HandoffDesk) Heard(rec *Recorder, offers HandoffOffers, input Input) (PendingOffer, HandoffVerdict) {
	event := *input.Coordination
	if !offers.Answers(event.Offer) {
		return PendingOffer{}, HandoffStale
	}
	offer := *offers.Pending
	answer := event.HandoffAnswer()
	accepted := event.Kind == CoordinationHandoffAccepted
	rec.Add(d.Answered, HandoffAnswered{
		Offer: event.Offer, Station: answer.Station, Accepted: accepted,
		Reason: answer.Reason, At: input.Since(),
	})
	if accepted {
		return offer, HandoffAccepted
	}
	return offer, HandoffRefused
}

// Unanswered is the answer deadline. Silence is not refusal: the offer still
// outstanding is recorded as taken, and comes back to be acted on. False means
// the offer was answered before its deadline fired.
func (d *HandoffDesk) Unanswered(rec *Recorder, offers HandoffOffers, input Input) (PendingOffer, bool) {
	if !offers.Answers(input.Timer.ID) {
		return PendingOffer{}, false
	}
	offer := *offers.Pending
	rec.Add(d.Answered, HandoffAnswered{
		Offer: offer.ID, Station: offer.Station, Accepted: true, Reason: "unanswered", At: input.Since(),
	})
	return offer, true
}

// Reply answers an offer made to this position. The one refusal the protocol
// has is an aircraft this position would hand straight back, and whether this
// is one is the role's to say.
func (d *HandoffDesk) Reply(rec *Recorder, input Input, wouldHandBack bool) {
	reason := ""
	if wouldHandBack {
		reason = "would_hand_back"
	}
	rec.Coordination = append(rec.Coordination,
		AnswerHandoff(*input.Coordination, d.Role, input.Station.ID, !wouldHandBack, reason))
}

// Is reports whether a resolved position is the one named by ID or by
// role and facility. A centre's sectors are the exception: two of them at one
// facility are two people, and only the ID says which.
func (s *StationView) Is(id string, role Role) bool {
	if s.ID == id {
		return true
	}
	if role == RoleCenter && s.Role == RoleCenter {
		return false
	}
	facility := StationFacility(id)
	return facility != "" && s.Role == role && StationFacility(s.ID) == facility
}

// Instruction is the "contact" instruction an offer will say, in whichever
// language it is asked for.
func (o *PendingOffer) Instruction() Words { return Kept(o.Words, o.Said) }

// ElsewhereThan reports a position on none of these channels.
func (s *StationView) ElsewhereThan(channels ...FrequencyHz) bool {
	return !slices.Contains(channels, s.FrequencyHz)
}
