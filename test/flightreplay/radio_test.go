package flightreplay

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContactFrequencyReadsTheConsolesOwnPhraseology(t *testing.T) {
	for text, want := range map[string]float64{
		"AC21, contact Toronto Center one two four point zero two.":                           124.02,
		"AC21, readback correct. Contact Ground one two one point niner when ready to taxi.":  121.9,
		"AC21, contact Departure one two eight point eight.":                                  128.8,
		"AC21, contact Tower one one eight point three five.":                                 118.35,
		"Netlink twenty-seven forty-one, contact Tower one two four decimal seven, good day.": 124.7,
		"AC21, contact Merida Center one two three decimal seven five, good day.":             123.75,
	} {
		hz, ok := contactFrequency(text)
		assert.True(t, ok, text)
		assert.Equal(t, hzOf(want), hz, text)
	}
	_, ok := contactFrequency("AC21, climb and maintain flight level three three zero.")
	assert.False(t, ok, "no contact, no frequency")
}

// The flight in this repository: told 124.02, the recorded pilot tuned 119.7
// because the day's console never handed them off. The retune lands on 124.02,
// holds while they stay there, and the next retune ends it.
func TestARecordedRetuneLandsWhereTheReplaySentThePilot(t *testing.T) {
	var r radio
	assert.Equal(t, hzOf(128.8), r.observe(hzOf(128.8)))

	r.told("AC21, contact Toronto Center one two four point zero two.")
	assert.Equal(t, hzOf(124.02), r.observe(hzOf(119.7)), "sent, so they go there")
	assert.Equal(t, hzOf(124.02), r.observe(hzOf(119.7)), "and stay there")
	assert.Equal(t, hzOf(124.02), r.substitute(hzOf(119.7)), "their transmissions go there too")

	assert.Equal(t, hzOf(118.475), r.observe(hzOf(118.475)),
		"a retune nobody asked for is left as flown")
	assert.Equal(t, hzOf(119.7), r.substitute(hzOf(119.7)))
}

// Told the same frequency the pilot tuned: nothing to move.
func TestARetuneToWhatTheyWereToldIsLeftAlone(t *testing.T) {
	var r radio
	r.observe(hzOf(121.3))
	r.told("AC21, contact Ground one two one point niner.")
	assert.Equal(t, hzOf(121.9), r.observe(hzOf(121.9)))
	assert.Empty(t, r.retunes())
}
