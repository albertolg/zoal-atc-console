package contract

import "testing"

func TestAFieldWorksToItsOwnStatesOrder(t *testing.T) {
	cases := map[string]Standard{
		"USA United States":  StandardFAA,
		"PRI Puerto Rico":    StandardFAA,
		"CAN Canada":         StandardCanada,
		"GBR United Kingdom": StandardUK,
		"JEY Jersey":         StandardUK,
		"DEU Germany":        StandardICAO,
		"fra France":         StandardICAO,
		"JPN":                StandardICAO,
		"":                   StandardUnknown,
		"U.S.":               StandardUnknown,
		"UnitedStates":       StandardUnknown,
	}
	for country, want := range cases {
		if got := StandardOf(country); got != want {
			t.Errorf("StandardOf(%q) = %q, want %q", country, got, want)
		}
	}
}

func TestAChannelIsSaidTheWayTheStateSaysIt(t *testing.T) {
	channel := FrequencyHz(124_650_000)
	cases := map[Standard]string{
		StandardFAA:     "one two four point six five",
		StandardCanada:  "one two four point six five",
		StandardUnknown: "one two four point six five",
		StandardICAO:    "one two four decimal six five",
		StandardUK:      "one two four decimal six five",
	}
	for standard, want := range cases {
		if got := channel.SpokenUnder(standard); got != want {
			t.Errorf("%q: %q, want %q", standard, got, want)
		}
	}
	if got := FrequencyHz(0).SpokenUnder(StandardICAO); got != "" {
		t.Errorf("no channel is no words, got %q", got)
	}
}
