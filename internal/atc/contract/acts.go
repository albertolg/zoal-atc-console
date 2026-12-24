package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
)

// Act is one thing a transmission was judged to be: what the pilot meant, how
// sure the model was, and the values they said. I is the seat's own intents.
// It carries meaning and bounded slots and nothing else: no clearance, no
// route and no authority.
type Act[I ~string] struct {
	Intent     I       `json:"intent"`
	Confidence float64 `json:"confidence"`
	Slots      Slots   `json:"slots"`
}

// Slot is the first of several slot names the model may have filled. Which
// slot a value landed in is a detail of how the transmission was worded; what
// a seat needs is the value.
func (a *Act[I]) Slot(names ...string) string { return a.Slots.First(names...) }

// Heard is everything one transmission turned out to be, in the order the
// seat will deal with them. Only Act is answered in this turn; the rest are
// recorded rather than lost.
//
// It exists because the schema used to return exactly one intent, and real
// turns are not one thing: whichever act the model happened to pick made the
// others disappear, and Delivery, Ground and Tower found the one that
// disappeared was as likely to be the emergency as the pleasantry.
type Heard[I ~string] struct {
	Act    Act[I]
	Others []Act[I]
	// Doubted records that the act being answered is a reading the model was
	// not sure enough of, discarded rather than acted on weakly.
	//
	// It is separate from the intent because discarding one turns it into the
	// seat's unknown, and from there it is indistinguishable from the model
	// being certain the pilot said something this seat has no act for. Those
	// are opposite facts: one is a transmission in doubt, which is a say again,
	// and the other is a pilot who was perfectly clear.
	Doubted bool
	// Unsure is what a first act discarded below the gate scored, for the
	// record.
	Unsure float64
}

// Primary is the act to answer: unknown where nothing was heard.
func (h *Heard[I]) Primary(unknown I) Act[I] {
	if h.Act.Intent == "" {
		return Act[I]{Intent: unknown, Slots: Slots{}}
	}
	return h.Act
}

// Also names the acts behind the one answered, for the record.
func (h *Heard[I]) Also() []string {
	if len(h.Others) == 0 {
		return nil
	}
	rest := make([]string, 0, len(h.Others))
	for _, act := range h.Others {
		rest = append(rest, string(act.Intent))
	}
	return rest
}

// ActRules is what a seat reads a judgement by. Every value in it is the
// seat's: which intents it accepts and how it ranks them is its own
// vocabulary, and the confidence it acts on is its own gate.
type ActRules[I ~string] struct {
	// Accepted reports whether an intent is one of the seat's. A judgement
	// naming any other is refused whole.
	Accepted func(I) bool
	// Priority ranks the intents: the highest heard is answered first,
	// whatever order the model listed them in.
	Priority func(I) int
	// Unknown is what a first act discarded below the gate becomes.
	Unknown I
	// MinimumConfidence is the gate. An act below it is discarded, not acted
	// on weakly.
	MinimumConfidence float64
	// MaxActs bounds a compound transmission. More is a failed judgement, not
	// truncated into an arbitrary instruction.
	MaxActs int
	// Answerable reports whether an act may be put ahead of the first. Nil:
	// any act may.
	Answerable func(Act[I]) bool
	// Salvage keeps the first act of a reply whose acts behind it are broken,
	// when the first reads cleanly on its own. The model server cannot hold
	// every model to JSON: into Chicago a taxi request came back with a
	// second act written `"slots:{}`, and the whole turn was answered "say
	// again" (Ground's G61).
	Salvage bool
	// NeverDropped are the intents a broken tail must not lose. With one of
	// them named in it, nothing is salvaged: a mayday is never lost without a
	// word.
	NeverDropped []I
}

// ReadActs reads one JSON object as the acts of one transmission: gated,
// the unsure discarded, and the act the seat ranks highest put first.
func ReadActs[I ~string](object string, rules ActRules[I]) (Heard[I], error) {
	result, err := decodeActs[I](object)
	if err != nil {
		trimmed, salvageable := rules.withoutAlso(object)
		if !salvageable {
			return Heard[I]{}, err
		}
		if result, err = decodeActs[I](trimmed); err != nil {
			return Heard[I]{}, err
		}
	}
	if len(result.Also)+1 > rules.MaxActs {
		return Heard[I]{}, fmt.Errorf("model judgement named %d acts, at most %d are read",
			len(result.Also)+1, rules.MaxActs)
	}
	if err := rules.gate(result.Act); err != nil {
		return Heard[I]{}, err
	}

	heard := Heard[I]{Act: result.Act}
	if heard.Act.Slots == nil {
		heard.Act.Slots = Slots{}
	}
	// Whether the act the model put first was thrown away for being unsure.
	// Not the same as the turn being doubted: something confident behind it
	// may still be promoted over it below, and then the doubt belongs to an
	// act nobody is answering.
	discarded := false
	if result.Confidence < rules.MinimumConfidence {
		// Below the gate the reading is discarded rather than acted on weakly,
		// and its slots go with it: half-heard words are how an aircraft is
		// cleared somewhere nobody asked for.
		heard.Act = Act[I]{Intent: rules.Unknown, Slots: Slots{}}
		heard.Unsure = result.Confidence
		discarded = true
	}
	for _, other := range result.Also {
		if err := rules.gate(other); err != nil {
			return Heard[I]{}, err
		}
		if other.Confidence < rules.MinimumConfidence {
			// Dropped rather than dragging the transmission down with it: a
			// confident mayday behind a mumbled callsign is still a mayday.
			continue
		}
		heard.Others = append(heard.Others, other)
	}

	rules.DealWithFirst(&heard)
	// Only now, because promotion decides which act is being answered. A
	// mumbled readback with a confident mayday behind it is a mayday, and
	// marking the turn doubted before this would answer it "say again".
	heard.Doubted = discarded && heard.Act.Intent == rules.Unknown
	sort.SliceStable(heard.Others, func(left, right int) bool {
		return rules.Priority(heard.Others[left].Intent) > rules.Priority(heard.Others[right].Intent)
	})
	return heard, nil
}

// gate refuses an act the seat does not accept at all. A confidence outside
// [0,1] and an intent nobody defined are both a model answering a different
// question from the one it was asked.
func (r *ActRules[I]) gate(act Act[I]) error {
	if act.Confidence < 0 || act.Confidence > 1 {
		return fmt.Errorf("model confidence %.3f is outside [0,1]", act.Confidence)
	}
	if !r.Accepted(act.Intent) {
		return fmt.Errorf("model returned unknown intent %q", act.Intent)
	}
	return nil
}

// DealWithFirst puts the act the seat ranks highest in front, as ReadActs
// does; a seat that changes the acts afterwards calls it again. Which act comes
// first is not a judgement about language — an aircraft in distress has the
// right of way over all other air traffic (7110.65BB 2-1-4 a) — so it is
// decided here rather than in the prompt.
func (r *ActRules[I]) DealWithFirst(h *Heard[I]) {
	best := -1
	for index, other := range h.Others {
		if r.Priority(other.Intent) <= r.Priority(h.Act.Intent) ||
			(r.Answerable != nil && !r.Answerable(other)) {
			continue
		}
		if best < 0 || r.Priority(other.Intent) > r.Priority(h.Others[best].Intent) {
			best = index
		}
	}
	if best < 0 {
		return
	}
	h.Others[best], h.Act = h.Act, h.Others[best]
	if h.Act.Slots == nil {
		h.Act.Slots = Slots{}
	}
}

// withoutAlso is a judgement with the acts behind the first cut off, where
// the seat salvages, there were some, and none of them names an intent that
// must never be dropped.
func (r *ActRules[I]) withoutAlso(object string) (string, bool) {
	if !r.Salvage {
		return "", false
	}
	cut := strings.Index(object, `,"also"`)
	if cut < 0 {
		return "", false
	}
	tail := strings.ToLower(object[cut:])
	for _, kept := range r.NeverDropped {
		if strings.Contains(tail, strings.ToLower(string(kept))) {
			return "", false
		}
	}
	return object[:cut] + "}", true
}

// acts is a judgement as the model writes it: the first act and any behind it.
type acts[I ~string] struct {
	Act[I]
	Also []Act[I] `json:"also"`
}

func decodeActs[I ~string](object string) (acts[I], error) {
	decoder := json.NewDecoder(bytes.NewBufferString(object))
	decoder.DisallowUnknownFields()
	var result acts[I]
	if err := decoder.Decode(&result); err != nil {
		return acts[I]{}, fmt.Errorf("decode model judgement: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return acts[I]{}, fmt.Errorf("model judgement contains trailing JSON")
	}
	return result, nil
}

// Gather gives the act answered the named values said with other acts of the
// same transmission, for the intents given, where it has none of its own.
//
// Over Pueblo DAL1561 said "Mayday, Mayday, Mayday, requesting direct KPUB,
// engine fire both engines". Center's judge filed the mayday as one act and the
// airport as another, only the first was read, and the pilot was asked their
// intentions (C101).
func (h *Heard[I]) Gather(names []string, from ...I) {
	for _, other := range h.Others {
		if !slices.Contains(from, other.Intent) {
			continue
		}
		for _, name := range names {
			if value := other.Slot(name); value != "" && h.Act.Slot(name) == "" {
				h.Act.Slots[name] = value
			}
		}
	}
}
