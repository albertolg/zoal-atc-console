package approach_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// onVectors is an arrival given its first vector and having read it back by
// button, as DAL584 and DAL1237 did (A83), and where it was when it did.
func onVectors(t *testing.T) (*scenario.Harness, contract.WorldView) {
	t.Helper()
	start := relativeTo(-10, 4, 250, 8000)
	h := vectoring(t, requestingTheILS(), start)
	first, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.Contains(t, first.Transmission.Text, "heading")
	readBack(t, h)
	return h, start
}

func readBack(t *testing.T, h *scenario.Harness) {
	t.Helper()
	require.NoError(t, h.Played(context.Background()))
	key, owed := h.ReadbackKey(context.Background())
	require.True(t, owed)
	_, err := h.Press(context.Background(), key)
	require.NoError(t, err)
	require.True(t, approachState(t, h).Assigned.ReadBack)
}

func reported(t *testing.T, h *scenario.Harness, after time.Duration, world contract.WorldView) *contract.Transmission {
	t.Helper()
	heard, err := h.Advance(after).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return heard.Transmission
}

// Read back by button and flown the other way: told to check the heading, and
// given it again, once (A83). Into Bermuda DAL584 read back its base and flew
// 055 for two and a half minutes with nothing said.
func TestAHeadingReadBackAndNotFlownIsSaidAgain(t *testing.T) {
	h, at := onVectors(t)
	assigned := *approachState(t, h).Assigned
	at.Ownship.AltitudeFtMSL = float64(max(assigned.AltitudeFt, 3000))
	at.Ownship.HeadingDeg = math.Mod(assigned.HeadingTrueDeg+120, 360)

	// Still turning: nothing yet.
	if said := reported(t, h, 30*time.Second, at); said != nil {
		assert.NotContains(t, said.Text, "check heading")
	}

	said := reported(t, h, flown, at)
	require.NotNil(t, said, "an aircraft flying 120 degrees off its heading is told")
	assert.Contains(t, said.Text, "check heading")
	assert.Contains(t, said.Text, spokenHeadingOf(assigned.HeadingDeg))
	state := approachState(t, h)
	require.NotNil(t, state.Assigned)
	assert.True(t, state.Assigned.Check)
	assert.Equal(t, assigned.HeadingDeg, state.Assigned.HeadingDeg)
	readBack(t, h)

	// Once: the check is not checked again.
	if again := reported(t, h, flown, at); again != nil {
		assert.NotContains(t, again.Text, "check heading")
	}
}

// Flying the heading it was given: never told to check it.
func TestAHeadingFlownIsNotChecked(t *testing.T) {
	h, at := onVectors(t)
	assigned := *approachState(t, h).Assigned
	at.Ownship.AltitudeFtMSL = float64(max(assigned.AltitudeFt, 3000))
	at.Ownship.HeadingDeg = math.Mod(assigned.HeadingTrueDeg+10, 360)
	for range 3 {
		if said := reported(t, h, flown, at); said != nil {
			assert.NotContains(t, said.Text, "check")
		}
	}
}

// Levelled a thousand feet above the altitude it was given and held there:
// told to check it, and given it again (A83). Into Bermuda DAL584 held 3,000
// feet, a fix on its flight plan, with 2,000 assigned.
func TestALevelOffAboveTheAssignmentIsSaidAgain(t *testing.T) {
	h, at := onVectors(t)
	assigned := *approachState(t, h).Assigned
	require.Positive(t, assigned.AltitudeFt)
	at.Ownship.HeadingDeg = assigned.HeadingTrueDeg
	at.Ownship.AltitudeFtMSL = float64(assigned.AltitudeFt) + 1000

	var said *contract.Transmission
	for range 3 {
		if said = reported(t, h, 30*time.Second, at); said != nil && approachState(t, h).Assigned.Check {
			break
		}
	}
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "check altitude")
	assert.Contains(t, said.Text, "descend and maintain")
	assert.NotContains(t, said.Text, "check heading")
}

// Still coming down to it: not a level-off.
func TestADescentToTheAssignmentIsNotChecked(t *testing.T) {
	h, at := onVectors(t)
	assigned := *approachState(t, h).Assigned
	require.Positive(t, assigned.AltitudeFt)
	at.Ownship.HeadingDeg = assigned.HeadingTrueDeg
	at.Ownship.AltitudeFtMSL = float64(assigned.AltitudeFt) + 3000
	for range 6 {
		at.Ownship.AltitudeFtMSL -= 500
		if said := reported(t, h, 30*time.Second, at); said != nil {
			assert.NotContains(t, said.Text, "check altitude")
		}
	}
}

var headingDigits = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "niner"}

func spokenHeadingOf(heading int) string {
	return headingDigits[heading/100] + " " + headingDigits[heading/10%10] + " " + headingDigits[heading%10]
}
