package readback

import "testing"

const deans = "Air Canada twenty-one, descend via the DEANS four arrival, expect runway two five."

// Into Ottawa the pilot spelled the arrival in phonetics and whisper ran
// "Sierra four" together as "SYRIA4". A name the controller said and the pilot
// spelled is given to the model as the name.
func TestASpelledNameIsGivenAsTheName(t *testing.T) {
	for heard, want := range map[string]string{
		"Descent via the Delta Echo Alpha November, SYRIA4 arrival. Expect runway 25, Air Canada 21.": "Descent via the DEANS4 arrival. Expect runway 25, Air Canada 21.",
		"descend via delta echo alpha november sierra four arrival":                                   "descend via DEANS4 arrival",
		"descend via delta echo alpha november sierra arrival":                                        "descend via DEANS arrival",
	} {
		if got := spellNames(heard, deans); got != want {
			t.Errorf("spellNames(%q)\n got %q\nwant %q", heard, got, want)
		}
	}
}

// A taxi route is a list of taxiways, not a name, and is left alone.
func TestATaxiRouteInPhoneticsIsNotANameUnlessTheControllerSaidOne(t *testing.T) {
	said := "Air Canada twenty-one, taxi to runway two four right via Bravo four, Charlie, Echo, Bravo."
	heard := "taxi runway 24R via Bravo 4, Charlie, Echo, Bravo, Air Canada 21"
	if got := spellNames(heard, said); got != heard {
		t.Fatalf("taxi route rewritten: %q", got)
	}
}

// The model's "incorrect" about a name is compared again: the same name bent by
// the recogniser is the name, one further off is asked again, and another name
// or another number is still wrong.
func TestNamesAreComparedTheWayTheyAreHeard(t *testing.T) {
	for _, c := range []struct {
		expected, heard string
		want            nameMatch
	}{
		{"DEANS", "DENDS", sameName},
		{"DEANS four", "DENDS4", sameName},
		{"DEANS four arrival", "DEANS4 arrival", sameName},
		{"DEANS four", "DINGS4", nearName},
		{"DEANS four", "DEANS5", differentName},
		{"DEANS", "SYRIA4", differentName},
		{"DEANS four", "MERIT4", differentName},
		{"12000", "1200", differentName},
		{"25", "07", differentName},
		{"B4", "B5", differentName},
		{"CYYZ", "CYUL", differentName},
		{"YOW", "YOU", differentName},
	} {
		if got := compareNames(c.expected, c.heard); got != c.want {
			t.Errorf("compareNames(%q, %q) = %v, want %v", c.expected, c.heard, got, c.want)
		}
	}
}

// The verdicts the check actually returned on those readbacks.
func TestTheOttawaVerdictsAreReadAgain(t *testing.T) {
	for reply, want := range map[string]Result{
		`{"verdict":"incorrect","confidence":0.95,"element":"arrival","expected":"DEANS","heard":"DENDS"}`:                      Correct,
		`{"verdict":"incorrect","confidence":1.0,"element":"arrival","expected":"DEANS four","heard":"DINGS4","missing":false}`: Unverified,
		`{"verdict":"incorrect","confidence":0.9,"element":"altitude","expected":"12000","heard":"11000","missing":false}`:      Incorrect,
		`{"verdict":"incorrect","confidence":0.9,"element":"arrival","expected":"DEANS four","heard":"","missing":true}`:        Incorrect,
	} {
		if got := parse(reply).Result; got != want {
			t.Errorf("parse(%s) = %v, want %v", reply, got, want)
		}
	}
}
