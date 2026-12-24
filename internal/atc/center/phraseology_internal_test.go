package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot who calls for a radio check is told to read back the words they just
// heard, addressed to them as any transmission is.
func TestARadioCheckIsAnsweredWithTheWordsJustHeard(t *testing.T) {
	assert.Equal(t, "AC21, readability five.", said(radioCheckWords("AC21")))

	// With no callsign the words still go out, capitalised, rather than not at
	// all: an aircraft over a fenced connection is still an aircraft.
	assert.Equal(t, "Readability five.", said(radioCheckWords("")))
}

// A level the aircraft cannot have yet is given a step at a time: it is left
// short of the one it is owed, and told to expect the rest.
func TestAPartialAssignmentLeavesTheAircraftShortOfTheLevelWithTheRestExpected(t *testing.T) {
	// Level off one thousand below the cruise the aircraft is climbing to.
	assert.Equal(t,
		"AC21, climb and maintain flight level two three zero, expect higher.",
		said(partWayWords("AC21", 23000, true, contract.StandardFAA)))

	// Descending, the expectation is the other way down.
	assert.Equal(t,
		"AC21, descend and maintain flight level three one zero, expect lower.",
		said(partWayWords("AC21", 31000, false, contract.StandardFAA)))

	// Under ICAO an altitude below the transition is said with its unit and
	// climbed "to" rather than "and maintain", so the two halves of the
	// sentence still stand together.
	assert.Equal(t,
		"AC21, climb to niner thousand feet, expect higher.",
		said(partWayWords("AC21", 9000, true, contract.StandardICAO)))
}
