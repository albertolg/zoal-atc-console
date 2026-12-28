package contract

import "slices"

// FieldRunways are the runways a field is using, as they are said to everybody: "landing
// and departure runway(s) in use" (FAA JO 7110.65 2-9-3). Runway alone is a field whose
// data names no more.
type FieldRunways struct {
	Runway    string   `json:"runway,omitempty"`
	Landing   []string `json:"landing,omitempty"`
	Departing []string `json:"departing,omitempty"`
}

// One is the runway of a field that does everything on one, and false for a field with
// more to name, or with nothing.
func (f *FieldRunways) One() (string, bool) {
	if len(f.Landing) == 0 || len(f.Departing) == 0 {
		return f.Runway, f.Runway != ""
	}
	if len(f.Landing) == 1 && len(f.Departing) == 1 && f.Landing[0] == f.Departing[0] {
		return f.Landing[0], true
	}
	return "", false
}

// SaidFieldRunways is the runways of a field with more than one to name: "landing runways
// three five left and three five right, departing runway three four left". runway says one,
// and line is the role's own catalog, which has runways_and, and landing, departing and
// landing_and_departing for one runway and for several.
func SaidFieldRunways(f FieldRunways, runway func(string) Words, line func(key string, values ...any) Words) Words {
	list := func(idents []string) Words {
		said := make([]Words, len(idents))
		for i, ident := range idents {
			said[i] = runway(ident)
		}
		if last := len(said) - 1; last > 0 {
			return line("runways_and", "runways", Joined(", ", said[:last]...), "last", said[last])
		}
		return Joined("", said...)
	}
	use := func(key string, idents []string) Words {
		if len(idents) > 1 {
			key += "_runways"
		} else {
			key += "_runway"
		}
		return line(key, "runways", list(idents))
	}
	landing, departing := slices.Sorted(slices.Values(f.Landing)), slices.Sorted(slices.Values(f.Departing))
	if slices.Equal(landing, departing) {
		return use("landing_and_departing", landing)
	}
	return Joined(", ", use("landing", landing), use("departing", departing))
}
