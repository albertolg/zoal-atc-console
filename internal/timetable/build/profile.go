package build

import "math"

const (
	bandFt = 2000 // an altitude band, named by its lower bound
	// climbFPM is the least vertical speed that is a climb or a descent.
	climbFPM = 500
	// minSamples is the fewest a band's figures are drawn from.
	minSamples = 20
)

// band is one aircraft type climbing or descending through one altitude band.
type band struct {
	icaoType, phase string
	ft              int
}

func bandOf(icaoType string, s *sample) (band, bool) {
	if icaoType == "" || !s.altFt.ok || !s.gsKts.ok || !s.vsFPM.ok || math.Abs(s.vsFPM.v) < climbFPM {
		return band{}, false
	}
	phase := "climb"
	if s.vsFPM.v < 0 {
		phase = "descent"
	}
	return band{icaoType, phase, int(max(s.altFt.v, 0)) / bandFt * bandFt}, true
}

// tally counts how often each figure was seen: a day has millions of samples
// and a few thousand figures.
type tally struct {
	samples      int
	gsKts, vsFPM map[int]int
}

// profiles is how fast each type climbs and descends, by band.
type profiles map[band]*tally

func (p profiles) add(rates []rate) {
	for _, r := range rates {
		t := p[r.band]
		if t == nil {
			t = &tally{gsKts: map[int]int{}, vsFPM: map[int]int{}}
			p[r.band] = t
		}
		t.samples++
		t.gsKts[r.gsKts]++
		t.vsFPM[r.vsFPM]++
	}
}
