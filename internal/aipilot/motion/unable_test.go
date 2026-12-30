package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var denver35L = Runway{Ident: "35L", Threshold: At(39.8316, -104.6606), CourseDeg: 0.5, ElevationFt: 5434}

type denver struct{ field }

func (*denver) Runway(_, ident string) (Runway, bool) { return denver35L, ident == "35L" }

func clearedVisual35L(f *Flight) {
	f.Obey([]contract.Element{{Kind: contract.ElementClearedVisual, Runway: "35L"}}, "KDEN", &denver{})
}

// AAL2357 at Denver in kden/8 heard its visual 1.5 miles from the threshold at 9,000
// feet. It turned back to join eight miles out, down the final at the arrivals on it.
func TestAnApproachThatCannotBeFlownIsNotTurnedBackFor(t *testing.T) {
	f := Airborne(State{Position: At(39.808508, -104.671099), AltitudeFt: 9000, HeadingDeg: 358.3, GroundspeedKts: 191}, a320)
	f.Heading(358.3)
	f.Altitude(9000)
	clearedVisual35L(f)
	assert.True(t, f.UnableApproach())
	advance(f, 240, nil)
	assert.InDelta(t, 358.3, f.State.HeadingDeg, 2, "it goes on as it was")
	assert.InDelta(t, 9000, f.State.AltitudeFt, 50)

	// Vectored round, it is unable no more.
	f.Obey([]contract.Element{contract.Actionless(contract.ElementCancelApproach), contract.FlyHeading(180, contract.TurnLeft)}, "KDEN", &denver{})
	assert.False(t, f.UnableApproach())
}

func TestWhatApproachCanBeFlown(t *testing.T) {
	final := func(out, beside float64) Point {
		return Destination(Destination(denver35L.Threshold, 180.5, out), 270.5, beside)
	}
	for name, c := range map[string]struct {
		at        Point
		feet, hdg float64
		unable    bool
	}{
		"eight miles out at 9,000, where it was decided": {final(8.1, 0.3), 9000, 0, false},
		"six miles out at 9,000":                         {final(6, 0.3), 9000, 0, true},
		"on the glide path":                              {final(4, 0), 6700, 0, false},
		"downwind, five miles beside it":                 {final(1, 5), 8000, 180, false},
		"past the runway, a mile beside it":              {final(-2, 1), 7000, 0, true},
		"over the field at 15,000":                       {final(0.5, 4), 15000, 90, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := Airborne(State{Position: c.at, AltitudeFt: c.feet, HeadingDeg: c.hdg, GroundspeedKts: 180}, a320)
			clearedVisual35L(f)
			assert.Equal(t, c.unable, f.UnableApproach())
			assert.Equal(t, c.unable, f.Phase == PhaseAirborne)
		})
	}
}
