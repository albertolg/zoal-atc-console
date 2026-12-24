package contract

import "strings"

// A published position's name as it is said on the radio.
//
// Three seats that send aircraft to one another each carried this table and
// the reading of it, word for word. It is a published fact and how it is
// written: whether to append the role, and which roles a seat ever names, stay
// with the seat.

// positionWords are the words a published name uses when it already says what
// kind of position it is, each with the word it is said as. "OTTAWA TERMINAL"
// is called Ottawa Terminal on the radio; appending the role to it would name a
// position nobody works. The abbreviations are how the source data writes the
// same words, and a pilot hears "Montreal Arrival", never "Montreal Arr".
var positionWords = map[string]string{
	"approach": "Approach", "app": "Approach", "apr": "Approach",
	"arrival": "Arrival", "arrivals": "Arrival", "arr": "Arrival",
	"center": "Center", "centre": "Centre", "ctr": "Center", "acc": "Center",
	"control": "Control", "delivery": "Delivery", "del": "Delivery",
	"departure": "Departure", "departures": "Departure", "dep": "Departure",
	"director": "Director", "ground": "Ground", "gnd": "Ground",
	"oceanic": "Oceanic", "radar": "Radar", "terminal": "Terminal",
	"tml": "Terminal", "tower": "Tower", "twr": "Tower",
}

// PositionWord is the word a kind of position is said as, for a word of a
// published name that names one: "Arrival" for "arr".
func PositionWord(word string) (string, bool) {
	spoken, known := positionWords[strings.ToLower(word)]
	return spoken, known
}

// SpokenName is the name a position is called on the radio: the published name,
// with the word given for its role added where the name does not already say
// what it is. No name is the role alone, and an empty role adds nothing.
//
// A centre in the source data is often just a place — "MONTREAL" — and the role
// is what makes it a controller a pilot can call.
func (s *StationView) SpokenName(role string) string {
	if strings.TrimSpace(s.Name) == "" {
		return role
	}
	var spoken []string
	named := false
	for word := range strings.FieldsSeq(strings.ToLower(s.Name)) {
		position, ok := positionWords[word]
		if !ok {
			spoken = append(spoken, strings.ToUpper(word[:1])+word[1:])
			continue
		}
		// An abbreviation after a name that has already said what it is repeats
		// it: "Toronto Terminal APP" is Toronto Terminal.
		if named && strings.ToLower(position) != word {
			continue
		}
		named = true
		spoken = append(spoken, position)
	}
	if role != "" && !named {
		spoken = append(spoken, role)
	}
	return strings.Join(spoken, " ")
}
