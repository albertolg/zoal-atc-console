package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestASpelledFixIsReadLetterByLetter(t *testing.T) {
	assert.Equal(t, "RINTE", spelledFix("Request direct to Romeo India, November, Tango, ECHO."))
	assert.Equal(t, "RINTE", spelledFix("Direct to Romeo, India, November, Tango, ECHO, Air Canada 21."))
	assert.Equal(t, "", spelledFix("direct to RINTE, air canada 21"), "said as a word, not spelled")
	assert.Equal(t, "", spelledFix("request direct Tango"), "one letter is not a fix")
}
