package approach

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A fix is said as a word where it is one, and letter by letter and digit by
// digit where it is a code: UU922 is "Uniform Uniform niner two two".
func TestAFixIsSaidTheWayItIsWritten(t *testing.T) {
	assert.Equal(t, "BEKLA", spokenFix("bekla"))
	assert.Equal(t, "Uniform Uniform niner two two", spokenFix("UU922"))
	assert.Equal(t, "Delta one five four Juliett", spokenFix("D154J"))
}
