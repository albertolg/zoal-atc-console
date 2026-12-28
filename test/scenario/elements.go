package scenario

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// ElementsSaid is whether a transmission's English says every value its
// elements carry, and whether each element is valid. Elements and words are
// built by the role from the same values; this is the check that they did not
// drift, run on every transmission a scenario or an exploration produces, so
// an AI pilot never flies a number nobody said.
//
// Values are compared in the transcriber's form (readback.Numerals): digits
// as numbers, everything upper case with spaces and punctuation removed. A
// name the words say differently from how it is written — a station, a
// clearance limit said as the airport's name, a stand, a taxiway said in
// phonetics — is not compared.
func ElementsSaid(text string, elements []contract.Element) error {
	if err := contract.ValidateElements(elements); err != nil {
		return err
	}
	said := compact(readback.Numerals(text))
	var missing []string
	has := func(what, value string) {
		if value != "" && !strings.Contains(said, compact(value)) {
			missing = append(missing, what+" "+value)
		}
	}
	runway := func(designator string) string {
		return strings.TrimRightFunc(strings.TrimSpace(designator), unicode.IsLetter)
	}
	turned := len(elements) == 0
	for _, e := range elements {
		if e.Altitude != nil {
			if e.Altitude.FlightLevel {
				// Below a hundred it is said with the nought or without it.
				level := "flight level " + strconv.Itoa(e.Altitude.Feet/100)
				if said := fmt.Sprintf("flight level %03d", e.Altitude.Feet/100); strings.Contains(compact(readback.Numerals(text)), compact(said)) {
					level = said
				}
				has(string(e.Kind), level)
			} else {
				has(string(e.Kind)+" altitude", strconv.Itoa(e.Altitude.Feet))
			}
		}
		if e.Heading != nil {
			heading := fmt.Sprintf("heading %03d", *e.Heading)
			if e.Turn != contract.TurnEither {
				heading = "turn " + string(e.Turn) + " " + heading
			}
			has("instruction", heading)
			for _, way := range []contract.TurnDirection{contract.TurnLeft, contract.TurnRight} {
				if e.Turn == contract.TurnEither && strings.Contains(said, compact("turn "+string(way)+" "+heading)) {
					missing = append(missing, "no way to turn, and it was told "+string(way)+" to "+heading)
				}
			}
			turned = true
		}
		if e.SpeedKts != nil {
			has("speed", strconv.Itoa(*e.SpeedKts))
		}
		if e.Squawk != "" {
			has("squawk", e.Squawk)
		}
		if e.Frequency > 0 && !strings.Contains(said, compact(megahertz(e.Frequency, 3))) &&
			!strings.Contains(said, compact(megahertz(e.Frequency, 2))) {
			missing = append(missing, fmt.Sprintf("%s frequency %s", e.Kind, megahertz(e.Frequency, 3)))
		}
		switch {
		case e.Runway == "":
		case (e.Kind == contract.ElementClearedArrival || e.Kind == contract.ElementDescendVia) &&
			strings.Contains(said, "LANDING"):
			// A STAR's runway is the transition it is flown by, and that is
			// said as the runway or as the way the field is landing: "descend
			// via the CANUC seven arrival, landing west" is the 26L transition.
		default:
			has(string(e.Kind)+" runway", runway(e.Runway))
		}
		for _, r := range e.HoldShort {
			has("hold short", runway(r))
		}
		// A SID or a STAR is said by its name; an approach is named by its CIFP ident
		// ("I25") and said as its kind and runway ("ILS runway two five"),
		// whose runway is checked above.
		if e.Procedure != "" && e.Kind != contract.ElementClearedApproach {
			has("procedure", e.Procedure)
		}
		switch e.Kind {
		case contract.ElementDirectTo, contract.ElementHold, contract.ElementResumeNavigation:
			has(string(e.Kind)+" fix", e.Fix)
		}
	}
	if !turned && headingSaid.MatchString(said) {
		missing = append(missing, "no heading")
	}
	if len(missing) > 0 {
		return fmt.Errorf("transmission does not say what its elements carry (%s): %q",
			strings.Join(missing, ", "), text)
	}
	return nil
}

// headingSaid is an aircraft told a heading, in the form values are compared in.
var headingSaid = regexp.MustCompile(`(TURN(LEFT|RIGHT)|FLY)HEADING\d{3}`)

// megahertz is a channel written with at most the given decimals and no
// trailing zeros: 132800000 is "132.8", 118025000 is "118.025".
func megahertz(f contract.FrequencyHz, decimals int) string {
	whole := uint64(f) / 1_000_000
	fraction := fmt.Sprintf("%06d", uint64(f)%1_000_000)[:decimals]
	fraction = strings.TrimRight(fraction, "0")
	if fraction == "" {
		return strconv.FormatUint(whole, 10)
	}
	return strconv.FormatUint(whole, 10) + "." + fraction
}

func compact(text string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
