package motion

import "testing"

func TestClassOfReadsThePublishedTables(t *testing.T) {
	cases := map[string]Class{
		"C172": ClassPiston,
		"DH8D": ClassTurboprop,
		"AT76": ClassTurboprop,
		"E75L": ClassRegional,
		"CRJ9": ClassRegional,
		"B738": ClassNarrowbody,
		"A320": ClassNarrowbody,
		"B77W": ClassWidebody,
		"A388": ClassWidebody,
		"ZZZZ": ClassNarrowbody,
	}
	for designator, want := range cases {
		if got := ClassOf(designator); got != want {
			t.Errorf("ClassOf(%s) = %s, want %s", designator, got, want)
		}
	}
}

func TestApproachSpeedsRiseWithClass(t *testing.T) {
	order := []string{"C172", "DH8D", "E75L", "B738", "B77W"}
	previous := 0.0
	for _, designator := range order {
		kts := PerformanceOf(designator).ApproachKts
		if kts <= previous {
			t.Errorf("%s approaches at %.0f kt, not above %.0f", designator, kts, previous)
		}
		previous = kts
	}
}
