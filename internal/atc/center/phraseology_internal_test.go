package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A radio check is answered with the readability, addressed to the callsign as
// any transmission is.
func TestARadioCheckIsAnsweredWithTheWordsJustHeard(t *testing.T) {
	assert.Equal(t, "AC21, readability five.", said(radioCheckWords("AC21")))

	// With no callsign the words still go out, capitalised, rather than not at
	// all.
	assert.Equal(t, "Readability five.", said(radioCheckWords("")))
}

// An aircraft that cannot have its level yet is climbed or descended part of
// the way and told to expect the rest.
func TestAPartialAssignmentLeavesTheAircraftShortOfTheLevelWithTheRestExpected(t *testing.T) {
	// Part of the way up to the cruise level.
	assert.Equal(t,
		"AC21, climb and maintain flight level two three zero, expect higher.",
		said(partWayWords("AC21", 23000, true, contract.StandardFAA)))

	// Descending, the rest to expect is lower.
	assert.Equal(t,
		"AC21, descend and maintain flight level three one zero, expect lower.",
		said(partWayWords("AC21", 31000, false, contract.StandardFAA)))

	// Under ICAO an altitude below the transition is said with its unit, and
	// climbed "to" rather than "and maintain". The expectation follows it
	// unchanged.
	assert.Equal(t,
		"AC21, climb to niner thousand feet, expect higher.",
		said(partWayWords("AC21", 9000, true, contract.StandardICAO)))
}
