package delivery

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// What a clearance has to come back with, where that is a facility rule rather
// than a reading of the words.
//
// This is the half of the readback decision the shared check cannot make. It
// compares two texts and decides whether the pilot repeated the instruction;
// what a pilot is *allowed to leave out* is the order the field works to, and
// only Delivery knows which order that is. So it is tested here, directly,
// rather than through a scenario that would be asserting a stub's verdict.
func TestWhatMustComeBackFollowsTheOrderAndTheClearance(t *testing.T) {
	faa := Profile{AltitudeMustBeReadBack: true}
	canada := Profile{AltitudeMustBeReadBack: false}
	assigned := Clearance{Squawk: "4776", AltitudeFt: 5000}

	tests := []struct {
		name      string
		clearance Clearance
		profile   Profile
		want      []string
		why       string
	}{
		{
			name: "the code is always required", clearance: assigned, profile: canada,
			want: []string{"squawk"},
			why: "a clearance issued to a code nobody is squawking belongs to no " +
				"aircraft on any radar, and it is the one element the console " +
				"can check against the transponder afterwards",
		},
		{
			name: "the FAA order wants every item", clearance: assigned, profile: faa,
			want: []string{"squawk", "altitude"},
			why:  "7110.65BB 2-4-3: an item never read back is not one read back correctly",
		},
		{
			name:      "an amended clearance wants its level under either order",
			clearance: Clearance{Squawk: "4776", AltitudeFt: 5000, Amended: true},
			profile:   canada,
			want:      []string{"squawk", "altitude"},
			why:       "TC AIM 2026-1 RAC 6.1 wants the level back when ATC has amended it",
		},
		{
			name:      "climb via assigns no altitude to read back",
			clearance: Clearance{Squawk: "4776", AltitudeFt: 5000, ClimbVia: true, Amended: true},
			profile:   faa,
			want:      []string{"squawk"},
			why:       "the level in a climb-via clearance is one to expect, not one assigned",
		},
		{
			name:      "a published climb is the procedure's, not this clearance's",
			clearance: Clearance{Squawk: "4776", AltitudeFt: 5000, PublishedClimb: true},
			profile:   faa,
			want:      []string{"squawk"},
			why:       "the SID supplies the climb, so Delivery did not assign one",
		},
		{
			name:      "a clearance with no level asks for none",
			clearance: Clearance{Squawk: "4776"},
			profile:   faa,
			want:      []string{"squawk"},
			why:       "nothing was said about a level, so nothing about one can come back",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, mustComeBack(test.clearance, test.profile), test.why)
		})
	}
}

// The model's word for what went wrong, resolved to one Delivery can answer.
//
// It matters because an element Delivery cannot place is not a licence to guess
// which part of the clearance the pilot got wrong: the readback is refused and
// the pilot is asked, rather than corrected against something invented.
func TestTheModelsElementIsResolvedOrRefused(t *testing.T) {
	for name, want := range map[string]element{
		"squawk": elementSquawk, "squawk_code": elementSquawk, "transponder": elementSquawk,
		"beacon code": elementSquawk, "code": elementSquawk, "SQUAWK": elementSquawk,
		"altitude": elementAltitude, "altitude_ft": elementAltitude, "level": elementAltitude,
		"flight_level": elementAltitude, "climb": elementAltitude,
		"destination": elementDestination, "destination_icao": elementDestination,
		"clearance limit": elementDestination,
	} {
		t.Run(name, func(t *testing.T) {
			got, known := elementNamed(name)
			assert.True(t, known)
			assert.Equal(t, want, got)
		})
	}

	for _, unknown := range []string{"", "wind", "altimeter", "the whole thing", "vibes"} {
		t.Run("unresolved "+unknown, func(t *testing.T) {
			_, known := elementNamed(unknown)
			assert.False(t, known, "an element Delivery cannot say is not one it may guess at")
		})
	}
}

// Every element Delivery will accept from the model has words to say about it
// and a value to record, or the correction would go out empty.
func TestEveryResolvableElementCanBeSaidAndRecorded(t *testing.T) {
	clearance := Clearance{
		Squawk: "4776", AltitudeFt: 5000, DestinationICAO: "CYYZ",
	}
	for _, said := range []element{elementSquawk, elementAltitude, elementDestination} {
		t.Run(string(said), func(t *testing.T) {
			assert.NotEmpty(t, correctionFor(clearance, said), "the correction is spoken")
			assert.NotEmpty(t, expectedValue(clearance, said), "the rejection is recorded")
		})
	}
}
