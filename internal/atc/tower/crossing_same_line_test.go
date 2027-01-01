package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The recorded positions east of the end of 34R at Denver, 52 minutes into a simulated
// flight, in the order they came. Both were to cross at the line where Foxtrot and Bravo
// November meet.
var (
	swa1795 = facingAt(39.860359, -104.684005, 231) // Turning from Golf onto Bravo November.
	ual405  = facingAt(39.860515, -104.685109, 181) // At the line on Foxtrot, 22 metres from it to its middle.
)

// SWA1795 was cleared across with UAL405 standing in its way. It stopped 72 metres short of
// the line, and nobody crossed 34R or departed from it again.
func TestACrossingWaitsForOneStoppedAtTheSameLineOnAnotherTaxiway(t *testing.T) {
	h, said := crossing34ROn(t, eastOf34R(), seenFrom(swa1795, ual405))
	assert.Equal(t, "TEST123, hold short of runway three four right.", said.Text)
	assert.Empty(t, towerState(t, h).HoldsPavement, "the runway is still anybody's")

	_, said = crossing34ROn(t, eastOf34R(), seenFrom(ual405, swa1795))
	assert.Contains(t, said.Text, "cross runway three four right", "the one at the line goes first")

	cleared := reportAfter(t, h.World(seenFrom(swa1795)), time.Minute)
	require.NotNil(t, cleared.Transmission, "the other goes when it has gone, without calling again")
	assert.Contains(t, cleared.Transmission.Text, "cross runway three four right")
}

// One farther from the line than its nose reaches is not in the way.
func TestACrossingDoesNotWaitForOneStoppedBackFromTheSameLine(t *testing.T) {
	_, said := crossing34ROn(t, eastOf34R(), seenFrom(swa1795, facingAt(39.860840, -104.685100, 181)))
	assert.Contains(t, said.Text, "cross runway three four right")
}

// One still taxiing up to the line is there before this one can be.
func TestACrossingWaitsForOneTaxiingUpToTheSameLineOnAnotherTaxiway(t *testing.T) {
	for heading, want := range map[float64]string{181: "hold short of", 1: "cross"} {
		view := seenFrom(swa1795, facingAt(39.860840, -104.685100, heading))
		view.Tracks[0].Motion, view.Tracks[0].GroundspeedKts, view.Tracks[0].GroundTrackDeg = contract.MotionMoving, 15, heading
		_, said := crossing34ROn(t, eastOf34R(), view)
		assert.Contains(t, said.Text, want+" runway three four right", "going %.0f", heading)
	}
}
