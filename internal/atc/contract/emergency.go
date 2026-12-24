package contract

// Emergency is an aircraft in distress or urgency (FAA JO 7110.65 10-2-1), as
// the position working it remembers it. Which of these a position fills in, and
// what it does about any of them, is the role's.
type Emergency struct {
	Distress bool   `json:"distress,omitempty"`
	Problem  string `json:"problem,omitempty"`
	// Squawk is an emergency this position learned from the transponder
	// rather than from the pilot.
	Squawk bool `json:"squawk,omitempty"`
	// Airport is where the aircraft is going to land, once this position knows:
	// from then on it, and not the filed destination, is where it is going.
	Airport string `json:"airport,omitempty"`
	// Offered is the nearest field that can take the aircraft, told to a pilot
	// who had not said where they were going.
	Offered string `json:"offered,omitempty"`
}

// DeclareEmergency is what a pilot has just declared, joined to what they had
// declared before, nil where this is the first of it. Said again, or more said
// about it, it is still the one emergency: distress once declared is not
// downgraded by a later word, and what was known stays known.
func DeclareEmergency(distress bool, problem string, before *Emergency) Emergency {
	declared := Emergency{Distress: distress, Problem: problem}
	if before == nil {
		return declared
	}
	declared.Distress = distress || before.Distress
	if problem == "" {
		declared.Problem = before.Problem
	}
	declared.Airport, declared.Offered = before.Airport, before.Offered
	return declared
}

// Label is how the emergency travels to the next position.
func (e *Emergency) Label() string {
	if e.Distress {
		return "distress"
	}
	return "urgency"
}
