package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A landline answer is placed in the middle of a sentence, as in "roger,
// Approach will have the rest after your handoff", so its closing full stop is
// removed.
func TestAnAnswerIsSaidWithoutTheFullStopItEndsOn(t *testing.T) {
	rest := unstopped(line("roger"))
	assert.Equal(t, "roger", said(rest))
	assert.Equal(t,
		"roger, Approach will have the rest after your handoff.",
		said(line("approach_rest_after_handoff", "words", rest)))

	// Words with no full stop are unchanged, and empty words stay empty rather
	// than becoming a bare separator.
	assert.Equal(t, "one eight left", said(unstopped(literal("one eight left"))))
	assert.Equal(t, "", said(unstopped(literal(""))))
}
