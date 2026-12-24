package flightreplay

import (
	"encoding/json"
	"math"
	"strings"
	"sync"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// The pilot's radio follows the replay's controllers, not the day's.
//
// A capture records where the pilot tuned, and that was an answer to what they
// were told on the day. When the replay's controllers say something different,
// the recorded retune is still the right *act* — the pilot changing frequency
// because they were sent — and the wrong *number*. On the flight in this
// repository the day's console named no centre at all, the pilot found 119.7
// for themselves, and a replay that now says "contact Toronto Center one two
// four point zero two" watched the recorded aircraft tune 119.7 anyway and go
// deaf for the rest of the flight.
//
// So a frequency the replay's controllers name is pending until the recorded
// pilot next retunes, and that retune lands on the named frequency instead. It
// holds for as long as the pilot stays on the recorded channel, and the next
// retune ends it. A retune nobody asked for — a pilot hunting for somebody to
// talk to — has nothing pending and is left exactly as flown.
type radio struct {
	mutex sync.Mutex
	// pending is the last frequency a controller told the aircraft to contact
	// that the recorded pilot has not retuned for yet.
	pending contract.FrequencyHz
	// recorded is the channel the capture says the pilot is on, and replayed
	// what it has been substituted with. Zero replayed is no substitution.
	recorded, replayed contract.FrequencyHz
	// Retunes names each substitution, for the report.
	Retunes []Retune
}

// Retune is one recorded frequency change the replay moved.
type Retune struct {
	Recorded, Replayed contract.FrequencyHz
}

// told notes a frequency a controller sent the aircraft to.
func (r *radio) told(text string) {
	hz, ok := contactFrequency(text)
	if !ok {
		return
	}
	r.mutex.Lock()
	r.pending = hz
	r.mutex.Unlock()
}

// observe is the recorded pilot's active frequency on a telemetry tick. It
// reports the channel the replay's aircraft is actually on.
func (r *radio) observe(recorded contract.FrequencyHz) contract.FrequencyHz {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if recorded == 0 {
		return 0
	}
	if recorded != r.recorded {
		// A retune. It lands where the replay last sent the pilot, if the
		// replay sent them anywhere they have not already gone.
		r.recorded, r.replayed = recorded, 0
		if r.pending != 0 && r.pending != recorded {
			r.replayed = r.pending
			r.Retunes = append(r.Retunes, Retune{Recorded: recorded, Replayed: r.pending})
		}
		r.pending = 0
	}
	if r.replayed != 0 {
		return r.replayed
	}
	return recorded
}

// current is the recorded channel the radio last saw.
func (r *radio) current() contract.FrequencyHz {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.recorded
}

// substitute is the replayed channel for a recorded one, while it holds.
func (r *radio) substitute(recorded contract.FrequencyHz) contract.FrequencyHz {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.replayed != 0 && recorded == r.recorded {
		return r.replayed
	}
	return recorded
}

// retunes is a copy of what was moved.
func (r *radio) retunes() []Retune {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return append([]Retune(nil), r.Retunes...)
}

// tuneTelemetry rewrites a telemetry envelope onto the replay's radio.
func (r *radio) tuneTelemetry(envelope event.Envelope) (event.Envelope, bool) {
	var payload map[string]any
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return envelope, false
	}
	state, ok := payload["state"].(map[string]any)
	if !ok {
		return envelope, false
	}
	activeKey := "com1_freq_mhz"
	if com, _ := state["active_com"].(float64); com == 2 {
		activeKey = "com2_freq_mhz"
	}
	mhz, ok := state[activeKey].(float64)
	if !ok {
		return envelope, false
	}
	recorded := hzOf(mhz)
	tuned := r.observe(recorded)
	if tuned == recorded {
		return envelope, false
	}
	state[activeKey] = mhzOf(tuned)
	body, err := json.Marshal(payload)
	if err != nil {
		return envelope, false
	}
	envelope.Payload = body
	return envelope, true
}

// tuneTranscript rewrites the radio fact the gateway stamped at push-to-talk.
func (r *radio) tuneTranscript(envelope event.Envelope) event.Envelope {
	var payload map[string]any
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return envelope
	}
	fact, ok := payload["radio"].(map[string]any)
	if !ok {
		return envelope
	}
	raw, ok := fact["frequency_hz"].(float64)
	if !ok {
		return envelope
	}
	recorded := contract.FrequencyHz(raw)
	tuned := r.substitute(recorded)
	if tuned == recorded {
		return envelope
	}
	fact["frequency_hz"] = uint64(tuned)
	body, err := json.Marshal(payload)
	if err != nil {
		return envelope
	}
	envelope.Payload = body
	return envelope
}

// recordedFrequency is the channel a telemetry envelope says the pilot is on.
func recordedFrequency(envelope event.Envelope) contract.FrequencyHz {
	reported, ok := Reported(envelope)
	if !ok {
		return 0
	}
	key := "com1_freq_mhz"
	if com, _ := reported.State["active_com"].(float64); com == 2 {
		key = "com2_freq_mhz"
	}
	mhz, _ := reported.State[key].(float64)
	return hzOf(mhz)
}

func hzOf(mhz float64) contract.FrequencyHz {
	if mhz <= 0 {
		return 0
	}
	return contract.FrequencyHz(math.Round(mhz*1000) * 1000)
}

func mhzOf(hz contract.FrequencyHz) float64 {
	return float64(hz) / 1_000_000
}

// contactFrequency reads the frequency out of "contact Toronto Center one two
// four point zero two". The replay's controllers wrote it, so the phraseology
// is this console's own rather than a pilot's, and nothing else is inferred.
//
// The channel is "point" under the FAA and in Canada and "decimal" everywhere
// else. Reading only the first sent every aircraft handed over at Perth,
// Queenstown and Tuxtla to the whole megahertz, where nobody was listening.
func contactFrequency(text string) (contract.FrequencyHz, bool) {
	at := strings.LastIndex(strings.ToLower(text), "contact ")
	if at < 0 {
		return 0, false
	}
	said := contract.FrequenciesSaid(text[at:])
	if len(said) == 0 {
		return 0, false
	}
	return said[0], true
}
