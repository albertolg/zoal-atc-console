package ground

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// The judge is told a hold position is outstanding, so a damaged readback of
// it is read as one (G67).
func TestTheJudgeIsToldAHoldPositionIsOutstanding(t *testing.T) {
	assert.True(t, languageState(State{SpacingHeld: "ac23"}, time.Now()).HoldPositionIssued)
	assert.True(t, languageState(State{HeldForTraffic: "V"}, time.Now()).HoldPositionIssued)
	assert.False(t, languageState(State{}, time.Now()).HoldPositionIssued)
}
