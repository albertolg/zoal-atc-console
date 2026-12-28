package scenario

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestElementsSaid(t *testing.T) {
	ok := []struct {
		text     string
		elements []contract.Element
	}{
		{"ACA451, descend and maintain one one thousand, contact Toronto Center one three two decimal eight.",
			[]contract.Element{contract.Descend(contract.FeetOf(11000)), contract.Contact("CZYZ_CTR", 132_800_000)}},
		{"ACA21, climb and maintain flight level three eight zero.",
			[]contract.Element{contract.Climb(contract.FlightLevelOf(380))}},
		{"AC21, climb flight level eight zero.", []contract.Element{contract.Climb(contract.FlightLevelOf(80))}},
		{"AC21, descend to flight level zero niner two.", []contract.Element{contract.Descend(contract.FlightLevelOf(92))}},
		{"DAL141, turn left heading zero five zero, vectors ILS runway two four right.",
			[]contract.Element{contract.FlyHeading(50, contract.TurnLeft)}},
		{"AC21, runway one four, taxi via charlie alpha, hold short of runway one four.",
			[]contract.Element{{Kind: contract.ElementTaxi, Runway: "14", Taxiways: []string{"C", "A"}, HoldShort: []string{"14"}}}},
		{"AC21, wind zero seven zero at eight, runway two four right, cleared for takeoff.",
			[]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "24R")}},
		{"AC21, squawk four seven seven six.", []contract.Element{contract.Squawk("4776")}},
		{"AC21, contact Clearance one one eight decimal zero two five.", []contract.Element{contract.Contact("X", 118_025_000)}},
		{"AC21, contact Clearance one one eight point zero two.", []contract.Element{contract.Contact("X", 118_025_000)}},
		{"AC21, proceed direct TUKIR.", []contract.Element{contract.DirectTo("TUKIR")}},
		{"AC21, cleared to Toronto airport via the BOMET eight departure, squawk one two three four.",
			[]contract.Element{{Kind: contract.ElementClearedAsFiled, Fix: "CYYZ", Procedure: "BOMET8", Squawk: "1234"}}},
		{"AC21, radar contact.", []contract.Element{contract.Actionless(contract.ElementIdentified)}},
		{"AC21, roger.", nil},
	}
	for _, c := range ok {
		assert.NoError(t, ElementsSaid(c.text, c.elements), c.text)
	}

	bad := []struct {
		text     string
		elements []contract.Element
	}{
		{"ACA451, descend and maintain one one thousand.", []contract.Element{contract.Descend(contract.FeetOf(10000))}},
		{"ACA451, descend and maintain one one thousand.", []contract.Element{contract.Descend(contract.FlightLevelOf(110))}},
		{"AC21, descend to flight level zero niner two.", []contract.Element{contract.Descend(contract.FlightLevelOf(29))}},
		{"AC21, fly heading two four zero.", []contract.Element{contract.FlyHeading(250, contract.TurnEither)}},
		{"AC21, turn left heading two four zero.", []contract.Element{contract.FlyHeading(240, contract.TurnEither)}},
		{"AC21, turn left heading two four zero.", []contract.Element{contract.FlyHeading(240, contract.TurnRight)}},
		{"AC21, fly heading two four zero.", []contract.Element{contract.FlyHeading(240, contract.TurnRight)}},
		{"AC21, turn left heading two four zero, cleared visual approach runway two five.",
			[]contract.Element{contract.OnRunway(contract.ElementClearedVisual, "25")}},
		{"AC21, contact Toronto Center.", []contract.Element{contract.Contact("X", 132_800_000)}},
		{"AC21, runway one four, cleared for takeoff.", []contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "32")}},
		{"AC21, squawk four seven seven six.", []contract.Element{contract.Squawk("4778")}},
		{"AC21, climb.", []contract.Element{{Kind: contract.ElementClimb}}},
		{"AC21, do a barrel roll.", []contract.Element{{Kind: "barrel_roll"}}},
	}
	for _, c := range bad {
		assert.Error(t, ElementsSaid(c.text, c.elements), c.text)
	}
}
