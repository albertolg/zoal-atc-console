package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// turned is how far round an aircraft went, signed to the right.
func turned(f *Flight, seconds int) float64 {
	total := 0.0
	for range seconds * 2 {
		from := f.State.HeadingDeg
		f.Advance(0.5)
		total += AngleDiff(from, f.State.HeadingDeg)
	}
	return total
}

func onHeading(headingDeg float64) *Flight {
	f := Airborne(State{Position: At(43.2, -79.4), AltitudeFt: 8000, HeadingDeg: headingDeg, GroundspeedKts: 250}, PerformanceOf("DH8D"))
	f.Heading(headingDeg)
	return f
}

// "Make right three-sixty" was words alone, and the aircraft flew straight on.
func TestAThreeSixtyIsFlownOnceTheWayItWasSaid(t *testing.T) {
	for turn, want := range map[contract.TurnDirection]float64{contract.TurnRight: 360, contract.TurnLeft: -360} {
		f := onHeading(140)
		from := f.State.Position
		f.Obey([]contract.Element{contract.ThreeSixty(turn)}, "CYHM", &field{})
		assert.InDelta(t, want, turned(f, 240), 1, turn)
		assert.InDelta(t, 140, f.State.HeadingDeg, 1, "on the heading it had, turning %s", turn)
		assert.Less(t, DistanceNM(from, f.State.Position), 6.0, "a circle, and the minute after it")
	}
}

func TestAHeadingEndsAThreeSixty(t *testing.T) {
	f := onHeading(140)
	f.ThreeSixty(false)
	turned(f, 30)
	f.Heading(100)
	turned(f, 120)
	assert.InDelta(t, 100, f.State.HeadingDeg, 0.5)
	assert.Zero(t, f.now.CircleDeg)
}
