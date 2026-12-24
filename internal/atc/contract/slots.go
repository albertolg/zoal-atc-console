package contract

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Slots are the values a role's language judgement pulled out of what the
// pilot said, as the strings the role's own policy reads.
//
// A model asked for strings does not always write them. Montreal Centre was
// handed "altitude_ft": 33000, the strict decoder refused the whole judgement,
// and a pilot saying "Montreal Centre, AC21, with you" was told "say again"
// three times. A number or a true/false is still the value the pilot said, so
// it is kept as its text; anything else — an object, a list — is not a slot
// and is dropped rather than failing the judgement. Nothing here decides what a
// value means: every role still checks each slot against its own rules.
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

// CurrentRunway replaces a runway said by a number it no longer has with the
// one it has now, so everything the role compares it with afterwards is in one
// set of names.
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
