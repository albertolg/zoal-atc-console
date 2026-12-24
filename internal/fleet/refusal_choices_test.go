package fleet

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A refusal reads as its cause and is found as its cause, and says why beside
// it, however far up it has been wrapped since.
func TestARefusalCarriesWhyBesideItsCause(t *testing.T) {
	for _, why := range []Failure{Unavailable, Unplaceable, Conflict, NotFlown} {
		refused := Refuse(why, ErrBoardIncomplete)
		require.EqualError(t, refused, ErrBoardIncomplete.Error())
		assert.ErrorIs(t, refused, ErrBoardIncomplete)
		assert.Equal(t, why, FailureOf(refused))
		assert.Equal(t, why, FailureOf(fmt.Errorf("board ACA451: %w", refused)))
	}
}

// Nothing went wrong, so nothing is refused: a nil that came back as a
// refusal would fail every aircraft that was boarded.
func TestNothingWrongIsNotARefusal(t *testing.T) {
	require.NoError(t, Refuse(Conflict, nil))
}

// A failure nobody classified is taken for shared state not answering, which
// is worth trying again.
func TestAFailureNobodyClassifiedIsUnavailable(t *testing.T) {
	assert.Equal(t, Unavailable, FailureOf(errors.New("connection reset")))
	assert.Equal(t, Unavailable, FailureOf(nil))
}
