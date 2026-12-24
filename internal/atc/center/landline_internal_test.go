package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A landline answer is dropped into the middle of a sentence the position is
// already saying — "roger, Approach will have the rest after your handoff" —
// so it comes in without the full stop it would end on alone.
func TestAnAnswerIsSaidWithoutTheFullStopItEndsOn(t *testing.T) {
	rest := unstopped(line("roger"))
	assert.Equal(t, "roger", said(rest))
	assert.Equal(t,
		"roger, Approach will have the rest after your handoff.",
		said(line("approach_rest_after_handoff", "words", rest)))

	// Words with no stop on them have nothing taken off, and words that say
	// nothing stay nothing rather than becoming a bare separator.
	assert.Equal(t, "one eight left", said(unstopped(literal("one eight left"))))
	assert.Equal(t, "", said(unstopped(literal(""))))
}
