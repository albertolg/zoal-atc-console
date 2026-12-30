package aipilot

import (
	"hash/fnv"
	"strconv"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// The AI pilot's radio procedure (docs/architecture/traffic.md, "The AI
// pilot"): a small deterministic machine, never a model. Decide makes every
// choice; the driver in pilots.go only keeps what it knows and acts on what it
// decides, when it is due.

// ActionKind is what the pilot does.
type ActionKind string

const (
	Press ActionKind = "press"
	Tune  ActionKind = "tune"
)

// Action is one thing to do now.
type Action struct {
	Kind ActionKind
	// Item is the call pressed; Role the position whose menu drew it.
	Item panel.PilotMenuItem
	Role contract.Role
	// Frequency is the channel tuned.
	Frequency contract.FrequencyHz
	// Readback marks a press that reads an instruction back.
	Readback bool
}

const trafficReport = "holding_for_traffic"

// unableApproach is the call of a pilot who cannot fly the approach just cleared.
const unableApproach = "unable_approach"

// Decide is the next thing the pilot does, if anything, in the order a pilot
// does it: say it cannot fly the approach, read back what is owed, go where it was told, then make the call
// the position expects. Nothing on a menu that is not the tuned position's,
// and nothing twice on one menu. A readback already given is not given again
// until the position has said something since.
func Decide(mind Mind) (Action, bool) {
	menu := mind.Menu
	current := menu != nil && menu.FrequencyHz == mind.Tuned
	waiting := current && mind.Pressed && mind.AnsweredOn == menu.FrequencyHz &&
		mind.AnsweredBy == menu.Role && menu.Revision <= mind.Answered
	if current && !waiting && mind.UnableApproach {
		for _, item := range menu.Items {
			if item.Key == unableApproach {
				return Action{Kind: Press, Item: item, Role: menu.Role}, true
			}
		}
	}
	if current && !waiting {
		for _, item := range menu.Items {
			if item.Readback && !mind.readIntoSilence(item) {
				return Action{Kind: Press, Item: item, Role: menu.Role, Readback: true}, true
			}
		}
	}
	if mind.Contact != 0 && mind.Contact != mind.Tuned {
		return Action{Kind: Tune, Frequency: mind.Contact}, true
	}
	if menu == nil || !current || waiting {
		return Action{}, false
	}
	for _, item := range menu.Items {
		if item.Key == trafficReport && menu.Role == contract.RoleGround && mind.StoppedForTraffic &&
			!mind.TrafficReported {
			return Action{Kind: Press, Item: item, Role: menu.Role}, true
		}
		if !item.Expected {
			continue
		}
		if len(item.Options) > 0 {
			item = item.Options[0]
		}
		if mind.echoedOut(item) {
			return Action{}, false
		}
		return Action{Kind: Press, Item: item, Role: menu.Role}, true
	}
	return Action{}, false
}

// MaxEchoes is how often a pilot makes a call again after the position
// answered it and went on offering the same call.
const MaxEchoes = 2

// Echoing is the call the tuned position still expects that the pilot will
// not make again, having made it MaxEchoes times more and been answered each
// time.
func Echoing(mind Mind) (panel.PilotMenuItem, bool) {
	if mind.Menu == nil || mind.Menu.FrequencyHz != mind.Tuned {
		return panel.PilotMenuItem{}, false
	}
	for _, item := range mind.Menu.Items {
		if !item.Expected {
			continue
		}
		if len(item.Options) > 0 {
			item = item.Options[0]
		}
		if mind.echoedOut(item) {
			return item, true
		}
		return panel.PilotMenuItem{}, false
	}
	return panel.PilotMenuItem{}, false
}

// Unanswered is the readback the tuned position still offers that the pilot
// will not give again, having given it and heard nothing since. A position that
// keeps asking for a readback it has taken is a fault in the role.
func Unanswered(mind Mind) (panel.PilotMenuItem, bool) {
	if mind.Menu == nil || mind.Menu.FrequencyHz != mind.Tuned {
		return panel.PilotMenuItem{}, false
	}
	for _, item := range mind.Menu.Items {
		if item.Readback && mind.readIntoSilence(item) {
			return item, true
		}
	}
	return panel.PilotMenuItem{}, false
}

// Repeat is the mind that makes its last call again, and whether it should: a
// call nobody answered, as a crew calls again after a minute or two of silence.
// It holds while the pilot waits on the same position's menu, nothing has been
// said to it since it pressed, RepeatAfter has passed, and it has called again
// fewer than MaxRepeats times; after that it waits and the stall is reported
// (Stalled). A readback is never made again this way (readIntoSilence), and the
// pilot never guesses at a call the position does not expect: it only says
// again what it already said.
func Repeat(mind Mind, now time.Time) (Mind, bool) {
	menu := mind.Menu
	if menu == nil || menu.FrequencyHz != mind.Tuned || !mind.Pressed || mind.PressedKey == "" ||
		mind.AnsweredOn != menu.FrequencyHz || mind.AnsweredBy != menu.Role || menu.Revision > mind.Answered ||
		mind.Heard != mind.PressedHeard || mind.Repeats >= MaxRepeats || mind.PressedAt.IsZero() {
		return mind, false
	}
	offered := false
	for _, item := range menu.Items {
		if item.Key == mind.PressedKey && !item.Readback {
			offered = true
		}
		for _, option := range item.Options {
			if option.Key == mind.PressedKey {
				offered = true
			}
		}
	}
	if !offered {
		return mind, false
	}
	key := mind.PressedKey + ":" + strconv.FormatUint(menu.Revision, 10) + ":" + strconv.Itoa(mind.Repeats)
	if now.Before(mind.PressedAt.Add(RepeatAfter(key))) {
		return mind, false
	}
	mind.Pressed = false
	if mind.PressedKey == trafficReport {
		mind.TrafficReported = false
	}
	mind.Repeats++
	return mind, true
}

// RepeatMin and RepeatMax bound how long a pilot waits for an answer before
// calling again (RepeatAfter), and MaxRepeats how often it does.
var (
	RepeatMin = 60 * time.Second
	RepeatMax = 120 * time.Second
)

const MaxRepeats = 3

// RepeatAfter is how long a pilot waits for an answer before calling again.
func RepeatAfter(id string) time.Duration { return between(id, RepeatMin, RepeatMax) }

// BackoffMin and BackoffMax bound Backoff; variables so a test can shorten
// them.
var (
	BackoffMin = 30 * time.Second
	BackoffMax = 90 * time.Second
)

// Delays, each drawn from an ID so a replay and a test hear the same pilot. The
// reaction is never zero, which lets the console compute the aircraft's next
// seconds ahead.
var (
	ReactionMin = 1500 * time.Millisecond
	ReactionMax = 4 * time.Second
	DwellMin    = 3 * time.Second
	DwellMax    = 12 * time.Second
	TuneMin     = 1 * time.Second
	TuneMax     = 3 * time.Second
)

// Reaction is how long after hearing an instruction the pilot reads it back.
func Reaction(id string) time.Duration { return between(id, ReactionMin, ReactionMax) }

// Dwell is how long after a call becomes expected the pilot makes it.
func Dwell(id string) time.Duration { return between(id, DwellMin, DwellMax) }

// Retune is how long after the readback the pilot is on the new channel.
func Retune(id string) time.Duration { return between(id, TuneMin, TuneMax) }

// Backoff is how long a pilot who could not get a word in waits before
// trying the call again.
func Backoff(id string) time.Duration { return between(id, BackoffMin, BackoffMax) }

// Spread is how long after a busy channel falls quiet the pilot keys up: a
// moment of its own, so the pilots who were waiting do not all transmit at
// once.
func Spread(id string) time.Duration { return between(id, 0, 1500*time.Millisecond) }

func between(id string, low, high time.Duration) time.Duration {
	if high <= low {
		return low
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	return low + time.Duration(h.Sum64()%uint64(high-low))
}

// Stall is why a pilot on its position's menu has had nothing to do: the
// position never marked a call as the one it expects, or never answered the one
// the pilot made. Either is the role's to fix, so the pilot reports it and
// keeps waiting rather than guessing at a call.
type Stall string

const (
	StallNoExpectedCall Stall = "no_expected_call"
	StallNoAnswer       Stall = "no_answer"
	// StallSameAnswer is a call the position answered and asked for again,
	// MaxEchoes times over (Echoing).
	StallSameAnswer Stall = "same_answer"
)

// Stalled is whether this mind has nothing to do for a reason a position should
// hear about: on the tuned position's menu, with no readback owed and no
// channel to go to, either waiting on an answer that has not come or offered
// calls of which none is the one expected. A pilot with something to do, or no
// menu yet, is not stalled. The driver judges whether it has lasted long enough
// to report, and whether the aircraft should be moving.
func Stalled(mind Mind) (Stall, bool) {
	if _, ok := Decide(mind); ok {
		return "", false
	}
	menu := mind.Menu
	if menu == nil || menu.FrequencyHz != mind.Tuned || len(menu.Items) == 0 {
		return "", false
	}
	if mind.Pressed && mind.AnsweredOn == menu.FrequencyHz && mind.AnsweredBy == menu.Role && menu.Revision <= mind.Answered {
		return StallNoAnswer, true
	}
	if _, echoed := Echoing(mind); echoed {
		return StallSameAnswer, true
	}
	for _, item := range menu.Items {
		if item.Expected {
			return "", false
		}
	}
	return StallNoExpectedCall, true
}

// StallAfter is how long a pilot stopped on the ground goes with nothing to do
// before it says so, unless PilotsConfig.StallAfter says otherwise. It is long
// enough for a taxi held behind traffic, which resumes unasked.
const StallAfter = 5 * time.Minute
