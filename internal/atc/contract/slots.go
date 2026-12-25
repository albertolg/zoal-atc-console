package contract

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Slots are the values a role's language judgement pulled out of what the
// pilot said, as the strings the role's own policy reads.
//
// A model asked for strings may write "altitude_ft": 33000. A number or a
// true/false is still the value the pilot said, so it is kept as its text. An
// object or a list is not a slot, and is dropped rather than failing the whole
// judgement. Nothing here decides what a value means: every role checks each
// slot against its own rules.
type Slots map[string]string

// First is the first of several slots the model filled, trimmed, or nothing.
// Which slot a value landed in is a detail of how the transmission was worded,
// so a role asks for every name it may have gone under.
func (s *Slots) First(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace((*s)[name]); value != "" {
			return value
		}
	}
	return ""
}

// CurrentRunway replaces a runway said by its former number with its current
// one, so that everything the role compares it with afterwards uses the same
// names.
func (s *Slots) CurrentRunway(surface Surface, name string) {
	if said := s.First(name); said != "" {
		(*s)[name] = surface.CurrentRunway(said)
	}
}

func (s *Slots) UnmarshalJSON(body []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return err
	}
	out := Slots{}
	for key, value := range raw {
		trimmed := strings.TrimSpace(string(value))
		switch {
		case trimmed == "null":
			continue
		case strings.HasPrefix(trimmed, `"`):
			var text string
			if err := json.Unmarshal(value, &text); err != nil {
				return err
			}
			out[key] = text
		case trimmed == "true" || trimmed == "false":
			out[key] = trimmed
		default:
			if _, err := strconv.ParseFloat(trimmed, 64); err == nil {
				out[key] = trimmed
			}
		}
	}
	*s = out
	return nil
}
