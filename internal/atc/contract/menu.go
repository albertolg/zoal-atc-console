package contract

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Menu is what a pilot can say to this position by pressing a button, in the
// order the role would expect to hear it (docs/architecture/pilot-menu.md).
//
// It is a projection of the role's state, the way its private state is a
// projection of its events: the runtime asks for it after every turn and
// whenever the pilot tunes the position's channel, and nothing commits it.
// Speaking and typing are unaffected by it. A pilot may press one call and
// speak the next.
type Menu struct {
	Items []MenuItem `json:"items"`
	// NextFrequencyHz is the channel this position has told the pilot to
	// contact, where it has. The cockpit offers it as one press to tune.
	NextFrequencyHz FrequencyHz `json:"next_frequency_hz,omitempty"`
}

// MenuItem is one call a pilot can make by pressing it.
//
// The key is the role's own and means nothing outside it; it comes back as
// the transcript's Selection, and the role decides what it meant. The sentence
// is what the pilot is heard to say, written in the role's phraseology for a
// pilot, and it is what every other aircraft on the frequency reads.
type MenuItem struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Sentence string `json:"sentence"`
	// Said is Sentence in the pilot's language, where they chose another: what
	// the cockpit says in the pilot's voice and shows in the chat window. The
	// Sentence is still what is sent, because the pilot's words reach every
	// controller in English; a press is recognised by its key either way.
	// Empty where there is no translation, and the Sentence is said.
	Said string `json:"said,omitempty"`
	// Readback marks the item that reads back the instruction outstanding.
	// The cockpit draws it first and may press it itself when the pilot has
	// asked it to.
	Readback bool `json:"readback,omitempty"`
	// Expected marks the call a pilot flying a normal flight would make now
	// (docs/architecture/traffic.md, "The AI pilot"): the one the console's
	// own pilots press. The role decides it from its own state, as it decides
	// what to offer; at most one item is expected, never an option inside a
	// choice (a pilot presses the choice's first, likeliest option), and a
	// role with nothing to expect marks nothing, which leaves a pilot with
	// nothing to say silent.
	Expected bool `json:"expected,omitempty"`
	// Datalink marks a call made by datalink rather than on the air: a
	// pre-departure clearance asked for and acknowledged in text
	// (docs/architecture/traffic-flow.md, 1). It holds no airtime and no
	// other aircraft hears it, and the role answers it the same way.
	Datalink bool `json:"datalink,omitempty"`
	// Options make the item a choice rather than a call: pressing it shows
	// them, and the pilot presses the one they want — the level, the runway,
	// the procedure. Each option is a whole item, with its own key and the
	// sentence it says, so a press of one is a call like any other. An item
	// with options says nothing itself. One level deep, at most MaxOptions,
	// ranked by the role with the likeliest first.
	Options []MenuItem `json:"options,omitempty"`
}

// MaxOptions is the most choices one item offers: enough for the levels or
// runways a pilot would actually ask for, few enough to read at a glance.
const MaxOptions = 8

// Selection is the menu item a pilot pressed. A transcript carrying one is a
// call the role offered, word for word; a key the role no longer offers is
// the words alone, judged as any typed turn is.
type Selection struct {
	Key string `json:"key"`
}

// MenuWanted asks a role for its menu without anything having been said: the
// pilot has tuned the channel, or the cockpit has just connected.
type MenuWanted struct{}

// Menus is a module that offers calls by button. It is optional: a role that
// does not implement it offers none, and is spoken and typed to as before.
//
// Menu reads the role's state and the input and may read its ports. It must
// not decide anything: no events, no transmission, no reservation. The same
// state and input give the same menu.
type Menus interface {
	Menu(ctx context.Context, turn Turn) (Menu, error)
}

// Validate refuses a menu the cockpit could not draw or a role could not
// recognise when it came back.
func (m *Menu) Validate() error {
	seen := map[string]bool{}
	expected := 0
	for _, item := range m.Items {
		if err := item.validate(seen, true); err != nil {
			return err
		}
		if item.Expected {
			expected++
		}
		for _, option := range item.Options {
			if option.Expected {
				return fmt.Errorf("atc contract: option %q is expected; expect its choice", option.Key)
			}
		}
	}
	if expected > 1 {
		return fmt.Errorf("atc contract: a menu expects %d calls, at most one", expected)
	}
	return nil
}

// Expecting marks the item with this key as the call expected now, where it
// is offered. Nothing else is marked.
func (m *Menu) Expecting(key string) Menu {
	out := *m
	items := make([]MenuItem, len(out.Items))
	copy(items, out.Items)
	for i := range items {
		items[i].Expected = items[i].Key == key
	}
	out.Items = items
	return out
}

// Expected is the call expected now: the item, or a choice's first option.
func (m *Menu) Expected() (MenuItem, bool) {
	for _, item := range m.Items {
		if !item.Expected {
			continue
		}
		if len(item.Options) > 0 {
			return item.Options[0], true
		}
		return item, true
	}
	return MenuItem{}, false
}

// Readback is the item that reads back the instruction outstanding.
func (m *Menu) Readback() (MenuItem, bool) {
	for _, item := range m.Items {
		if item.Readback {
			return item, true
		}
	}
	return MenuItem{}, false
}

func (item *MenuItem) validate(seen map[string]bool, top bool) error {
	if strings.TrimSpace(item.Key) == "" || strings.TrimSpace(item.Label) == "" {
		return fmt.Errorf("atc contract: menu item needs a key and a label")
	}
	if seen[item.Key] {
		return fmt.Errorf("atc contract: menu item %q is offered twice", item.Key)
	}
	seen[item.Key] = true
	if len(item.Options) == 0 {
		if strings.TrimSpace(item.Sentence) == "" {
			return fmt.Errorf("atc contract: menu item %q says nothing", item.Key)
		}
		return nil
	}
	if !top {
		return fmt.Errorf("atc contract: menu item %q nests options inside an option", item.Key)
	}
	if len(item.Options) > MaxOptions {
		return fmt.Errorf("atc contract: menu item %q offers %d options, at most %d", item.Key, len(item.Options), MaxOptions)
	}
	for _, option := range item.Options {
		if err := option.validate(seen, false); err != nil {
			return err
		}
	}
	return nil
}

// WithoutReadback is the menu without its readback item, for a role whose
// instruction has not yet played in the cockpit. Nobody reads back what they
// have not heard, and a cockpit that is offered the button reads it back:
// out of Ottawa its auto-readback pressed "proceed direct TUKIR" 67 ms after
// Center decided it and 21 seconds before the pilot heard it, queued behind
// two transmissions still playing.
//
// It changes what is offered and nothing else. A press of the key is still
// the readback, because the cockpit reports an instruction played and reads
// it back within milliseconds, and the two take different paths here.
func (m *Menu) WithoutReadback() Menu {
	out := *m
	items := make([]MenuItem, 0, len(out.Items))
	for _, item := range out.Items {
		if !item.Readback {
			items = append(items, item)
		}
	}
	out.Items = items
	return out
}

// Offered returns the item a key names, if the menu still offers it.
// An item with options is never a call, so only an option of it is offered.
func (m *Menu) Offered(key string) (MenuItem, bool) {
	for _, item := range m.Items {
		if item.Key == key && len(item.Options) == 0 {
			return item, true
		}
		for _, option := range item.Options {
			if option.Key == key {
				return option, true
			}
		}
	}
	return MenuItem{}, false
}

// Pressed is the item a transcript's selection names in this menu: the pilot
// pressed something this role is still offering.
func (m *Menu) Pressed(transcript *Transcript) (MenuItem, bool) {
	if transcript == nil || transcript.Selection == nil {
		return MenuItem{}, false
	}
	return m.Offered(transcript.Selection.Key)
}

// A question by button (docs/architecture/pilot-menu.md). A role offers the
// facts on its own answer sheet as items keyed AskPrefix plus the fact's key,
// and "say again" as SayAgainKey. A press of one is answered at once from the
// role's own lookup, with no model and no stand-by: the pilot named the fact,
// so there is nothing to work out. The keys mean nothing here; which facts are
// offered, how each is asked and how each is said stay the role's.
const (
	AskPrefix   = "ask:"
	SayAgainKey = "say_again"
)

// AskKey is the menu key that asks for one fact.
func AskKey(fact string) string { return AskPrefix + fact }

// Asked is the fact a pressed question names, if the transcript is one.
func (t *Transcript) Asked() (string, bool) {
	if t == nil || t.Selection == nil || !strings.HasPrefix(t.Selection.Key, AskPrefix) {
		return "", false
	}
	fact := strings.TrimPrefix(t.Selection.Key, AskPrefix)
	return fact, fact != ""
}

// SayAgain reports a press of "say again".
func (t *Transcript) SayAgain() bool {
	return t != nil && t.Selection != nil && t.Selection.Key == SayAgainKey
}

// LastSaid is the last thing a role said to a flight, from the conversation
// record: what "say again" repeats. False when the record cannot be read or the
// role has said nothing in its last few exchanges.
func LastSaid(ctx context.Context, exchanges Exchanges, flightID string, role Role) (string, bool) {
	said, found := LastSaidWords(ctx, exchanges, flightID, role)
	return said.In(LanguageEnglish), found
}

// LastSaidWords is LastSaid in every language it was said in, so "say again"
// is said again in the language the pilot heard it in.
func LastSaidWords(ctx context.Context, exchanges Exchanges, flightID string, role Role) (Words, bool) {
	if exchanges == nil {
		return nil, false
	}
	recent, err := exchanges.Recent(ctx, flightID, 6)
	if err != nil {
		return nil, false
	}
	for _, r := range slices.Backward(recent) {
		if r.By == role && strings.TrimSpace(r.Controller) != "" {
			english := strings.TrimSpace(r.Controller)
			if spoken := strings.TrimSpace(r.Spoken); spoken != "" {
				return Kept(english, map[Language]string{r.Language: spoken}), true
			}
			return Literal(english), true
		}
	}
	return nil, false
}

// Offer puts one call on the menu and records in acts, against its key, the act
// a press of it is, read with full confidence.
func Offer[I ~string](menu *Menu, acts map[string]Act[I], item MenuItem, act I, slots Slots) {
	if slots == nil {
		slots = Slots{}
	}
	menu.Items = append(menu.Items, item)
	acts[item.Key] = Act[I]{Intent: act, Confidence: 1, Slots: slots}
}

// Offering is Offer for a call made of a key, a label and a sentence, on one
// menu.
func Offering[I ~string](menu *Menu, acts map[string]Act[I]) func(key, label, sentence string, act I, slots Slots) {
	return func(key, label, sentence string, act I, slots Slots) {
		Offer(menu, acts, MenuItem{Key: key, Label: label, Sentence: sentence}, act, slots)
	}
}

// Choice is one value an item that opens a list offers, and the call it makes:
// the act it is, in the seat's own intents, with the values it carries.
type Choice[I ~string] struct {
	Key, Label, Sentence string
	Act                  I
	Slots                Slots
}

// Choose is an item that opens a list of options, each a call of its own: the
// pilot picks the value rather than saying it. Each option's act is recorded
// in acts against its key, as any call's is, read with full confidence. It is
// false when there is nothing to choose; past MaxOptions the rest are left
// off.
func Choose[I ~string](key, label string, options []Choice[I], acts map[string]Act[I]) (MenuItem, bool) {
	if len(options) > MaxOptions {
		options = options[:MaxOptions]
	}
	if len(options) == 0 {
		return MenuItem{}, false
	}
	item := MenuItem{Key: key, Label: label}
	for _, option := range options {
		slots := option.Slots
		if slots == nil {
			slots = Slots{}
		}
		item.Options = append(item.Options, MenuItem{Key: option.Key, Label: option.Label, Sentence: option.Sentence})
		acts[option.Key] = Act[I]{Intent: option.Act, Confidence: 1, Slots: slots}
	}
	return item, true
}

// Lists reports an item of its own on the menu, not one inside a choice.
func (m *Menu) Lists(key string) bool {
	return slices.ContainsFunc(m.Items, func(item MenuItem) bool { return item.Key == key })
}
