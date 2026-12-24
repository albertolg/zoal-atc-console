package motion

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMeasureTrafficTruth writes what an AI aircraft actually does, at a
// fine step, for the plugin's traffic harness to sample at the rates a
// cockpit could be sent and compare what it draws against (#1128). It is a
// measurement, not a check: run it with ZOAL_ATC_MEASURE_TRAFFIC=<dir>, or
// `make measure-traffic`.
//
// Each scenario is a CSV of the columns the plugin's Sample holds, and the
// phase the flight was in.
func TestMeasureTrafficTruth(t *testing.T) {
	dir := os.Getenv("ZOAL_ATC_MEASURE_TRAFFIC")
	if dir == "" {
		t.Skip("ZOAL_ATC_MEASURE_TRAFFIC=<dir> writes the AI truth for the traffic harness")
	}
	require.NoError(t, os.MkdirAll(dir, 0o755))

	stand := Destination(runway25.Threshold, 340, 0.4)
	hold := Destination(runway25.Threshold, 340, 0.1)

	measureScenario(t, dir, "taxi-out", Parked(stand, 160, 374, a320), func(fly flyFunc, f *Flight) {
		f.Pushback([]Point{stand, Destination(stand, 340, 0.03)}, 70)
		fly(300, func(f *Flight) bool { return f.Phase != PhasePushback })
		fly(5, nil)
		f.Taxi([]Point{Destination(stand, 340, 0.03), Destination(hold, 70, 0.1), hold, runway25.Threshold}, []Point{hold})
		fly(900, func(f *Flight) bool { return f.Holding() })
		fly(5, nil)
	})

	measureScenario(t, dir, "departure", Parked(hold, 160, 374, a320), func(fly flyFunc, f *Flight) {
		f.Taxi([]Point{hold, runway25.Threshold}, nil)
		fly(600, func(f *Flight) bool { return f.Phase == PhaseStopped })
		f.LineUp(runway25)
		fly(600, func(f *Flight) bool { return f.Phase == PhaseLinedUp })
		f.TakeOff(runway25, 6000)
		fly(900, func(f *Flight) bool { return f.State.AltitudeFt == 6000 && f.State.VerticalSpeedFPM == 0 })
		fly(20, nil)
	})

	measureScenario(t, dir, "turns", Airborne(State{Position: Destination(runway25.Threshold, 70, 25), AltitudeFt: 8000,
		HeadingDeg: 250, GroundspeedKts: 250}, a320), func(fly flyFunc, f *Flight) {
		fly(10, nil)
		f.Heading(340)
		fly(90, nil)
		f.Heading(160)
		fly(150, nil)
		f.Altitude(11000)
		fly(150, nil)
		f.Altitude(5000)
		fly(300, nil)
	})

	measureScenario(t, dir, "arrival", Airborne(State{Position: Destination(runway25.Threshold, 70, 14), AltitudeFt: 3500,
		HeadingDeg: 250, GroundspeedKts: 180}, a320), func(fly flyFunc, f *Flight) {
		f.Approach(runway25)
		f.now.LandingCleared = true
		fly(1200, func(f *Flight) bool { return f.Phase != PhaseFinal })
		fly(120, func(f *Flight) bool { return f.Phase != PhaseRollout })
		fly(5, nil)
	})
}

// flyFunc advances the flight being measured, a truth step at a time, for at
// most seconds or until until says so.
type flyFunc func(seconds float64, until func(*Flight) bool)

// measureTruthStep is the truth's step: five times finer than the fleet's.
const measureTruthStep = 0.05

func measureScenario(t *testing.T, dir, name string, f *Flight, script func(fly flyFunc, f *Flight)) {
	t.Helper()
	out, err := os.Create(filepath.Join(dir, "ai-"+name+".csv"))
	require.NoError(t, err)
	w := bufio.NewWriter(out)
	_, err = fmt.Fprintln(w, "t,lat,lon,alt,hdg,pitch,roll,gs,vs,trk,ground,gear,flaps,sb,thrust,phase")
	require.NoError(t, err)
	clock := 0.0
	row := func() {
		s := f.State
		trk := s.HeadingDeg
		if s.Backward {
			trk = Wrap360(trk + 180)
		}
		ground := 0
		if s.OnGround {
			ground = 1
		}
		_, err := fmt.Fprintf(w, "%.3f,%.8f,%.8f,%.2f,%.3f,%.3f,%.3f,%.3f,%.1f,%.3f,%d,%.4f,%.4f,%.4f,%.4f,%s\n",
			clock, s.Position.LatitudeDeg, s.Position.LongitudeDeg, s.AltitudeFt, s.HeadingDeg, s.PitchDeg, s.RollDeg,
			s.GroundspeedKts, s.VerticalSpeedFPM, trk, ground, s.Gear, s.Flaps, s.Speedbrake, s.Thrust, f.Phase)
		require.NoError(t, err)
	}
	row()
	script(func(seconds float64, until func(*Flight) bool) {
		for i := 0; i < int(seconds/measureTruthStep) && (until == nil || !until(f)); i++ {
			f.Advance(measureTruthStep)
			clock += measureTruthStep
			row()
		}
	}, f)
	require.NoError(t, w.Flush())
	require.NoError(t, out.Close())
	t.Logf("%s: %.0f s", name, clock)
}
