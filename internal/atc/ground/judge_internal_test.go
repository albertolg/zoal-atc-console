package ground

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSurfaceSlotNumbersAreGroundedIntoChartForm(t *testing.T) {
	tests := map[string]string{
		"zero seven":        "07",
		"Runway one four":   "14",
		"one four left":     "14L",
		"runway thirty six": "36",
	}
	for spoken, want := range tests {
		t.Run(spoken, func(t *testing.T) {
			if got := normalizeRunwaySlot(spoken); got != want {
				t.Fatalf("normalizeRunwaySlot(%q) = %q, want %q", spoken, got, want)
			}
		})
	}

	if got := normalizeSurfaceNumbers("Gate twelve"); got != "gate 12" {
		t.Fatalf("normalizeSurfaceNumbers(Gate twelve) = %q", got)
	}
	if got := normalizeSurfaceNumbers("spot twenty one"); got != "spot 21" {
		t.Fatalf("normalizeSurfaceNumbers(spot twenty one) = %q", got)
	}
}

func TestUncertainOrImpossibleRunwaySlotFailsClosed(t *testing.T) {
	for _, spoken := range []string{
		"zero sever",
		"one sever",
		"runway zero zero",
		"runway three seven",
		"runway one four west",
		"gate twelve",
	} {
		t.Run(spoken, func(t *testing.T) {
			if got := normalizeRunwaySlot(spoken); got != "" {
				t.Fatalf("normalizeRunwaySlot(%q) = %q, want an unknown result", spoken, got)
			}
		})
	}
}

func TestLanguageStateExposesPostureWithoutTheExpectedReadback(t *testing.T) {
	now := time.Now()
	state := State{
		ContactEstablished: true,
		LastIntent:         "crossing_request",
		Taxi: &TaxiInstruction{
			ID: "taxi-secret", Destination: "25", DestinationNode: "H25",
			Route: []string{"C", "A", "B"}, HoldShort: "25",
			Text: "TEST123, taxi to runway two five via Charlie, Alpha, Bravo.",
		},
		AwayAtTower: "14",
		TaxiConversation: &TaxiConversation{
			Destination: "secret destination", Origin: "secret position",
			Requested: true, Needed: "position", UpdatedAt: now,
		},
	}

	context := languageState(state, now)
	if !context.TaxiIssued || !context.TaxiAwaitingReadback || !context.AwayAtTower ||
		!context.TaxiRequestPending || !context.TaxiPositionNeeded {
		t.Fatalf("language posture omitted an outstanding instruction: %#v", context)
	}
	body, err := json.Marshal(context)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"TEST123", "taxi-secret", "crossing-secret", "transmission-secret",
		"Charlie", "secret destination", "secret position",
		`"runway"`, `"route"`, `"holdShort"`,
	} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("language context leaked %q in %s", secret, body)
		}
	}
}
