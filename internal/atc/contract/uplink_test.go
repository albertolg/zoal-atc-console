package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An element is what a transmission instructed, as data, for a pilot that has
// to act on it rather than hear it. A kind with a value missing is an
// instruction a machine cannot fly, so Validate is the last place it can be
// caught before it reaches one.

// Every kind the package declares, so a kind added to the list of constants
// and forgotten in ElementKinds fails here rather than being refused by
// Validate on the radio.
var everyKind = []contract.ElementKind{
	contract.ElementClearedAsFiled,
	contract.ElementPushback, contract.ElementTaxi, contract.ElementHoldShort, contract.ElementCrossRunway,
	contract.ElementHoldPosition, contract.ElementContinueTaxi, contract.ElementLineUpAndWait,
	contract.ElementClearedTakeoff, contract.ElementVacate,
	contract.ElementClimb, contract.ElementDescend, contract.ElementMaintain, contract.ElementExpectAltitude,
	contract.ElementFlyHeading, contract.ElementSpeed,
	contract.ElementResumeSpeed, contract.ElementDirectTo, contract.ElementResumeNavigation,
	contract.ElementClearedArrival, contract.ElementDescendVia, contract.ElementClearedApproach,
	contract.ElementClearedVisual, contract.ElementCancelApproach, contract.ElementClearedLand,
	contract.ElementGoAround, contract.ElementHold,
	contract.ElementContact, contract.ElementMonitor, contract.ElementSquawk,
	contract.ElementIdentified, contract.ElementTrafficInformation, contract.ElementStandby,
	contract.ElementSayAgain, contract.ElementUnable,
}

func TestEveryKindIsOneThisConsoleSays(t *testing.T) {
	// The list is closed on purpose: a kind is added here, in the role that
	// says it, and in every pilot that flies it. One missing from ElementKinds
	// is a transmission a machine refuses to read.
	assert.ElementsMatch(t, everyKind, contract.ElementKinds)
	// Every listed kind is one this console recognises. A kind the list does
	// not hold is refused as unknown rather than as missing a value, which is
	// how a role that invented one finds out.
	for _, kind := range everyKind {
		element := contract.Element{Kind: kind}
		err := element.Validate()
		assert.NotContains(t, errString(err), "unknown element kind", kind)
	}
	unknown := contract.Element{Kind: "clmb"}
	assert.EqualError(t, unknown.Validate(), `uplink: unknown element kind "clmb"`)
	empty := contract.Element{}
	assert.EqualError(t, empty.Validate(), `uplink: unknown element kind ""`)
}

func TestAFlightLevelAndAnAltitudeAreDifferentInstructionsAtTheSameHeight(t *testing.T) {
	// FL110 is flown on standard pressure and 11,000 feet on the local
	// altimeter. They are the same number and a different instruction, so the
	// element says which it is rather than letting a pilot guess.
	flightLevel, altitude := contract.FlightLevelOf(110), contract.FeetOf(11_000)
	assert.Equal(t, "FL110", flightLevel.String())
	assert.Equal(t, "11000 ft", altitude.String())
	assert.True(t, flightLevel.FlightLevel)
	assert.False(t, altitude.FlightLevel)

	// A flight level below one hundred keeps its three digits, and a hundred
	// thousand is not truncated.
	low, high := contract.FlightLevelOf(70), contract.FlightLevelOf(1100)
	assert.Equal(t, "FL070", low.String())
	assert.Equal(t, "FL1100", high.String())
}

func TestAnElementCarriesWhatItsKindNeeds(t *testing.T) {
	// The values beside each kind in uplink.go are what it may carry; these
	// are the ones it cannot be read without.
	tests := []struct {
		name    string
		element contract.Element
		want    string
	}{
		{
			name:    "a clearance with no limit",
			element: contract.Element{Kind: contract.ElementClearedAsFiled},
			want:    "cleared_as_filed needs a clearance limit",
		},
		{
			name:    "a clearance with a limit",
			element: contract.Element{Kind: contract.ElementClearedAsFiled, Fix: "TUKIR"},
		},
		{
			// A taxi is to a runway or to a stand, and either will do.
			name:    "a taxi with nowhere to go",
			element: contract.Element{Kind: contract.ElementTaxi},
			want:    "taxi needs a runway or a stand",
		},
		{
			name:    "a taxi to a stand",
			element: contract.Element{Kind: contract.ElementTaxi, Fix: "A5"},
		},
		{
			name:    "a pushback with a one-point route",
			element: contract.Element{Kind: contract.ElementPushback, Route: []geo.Point{geo.At(45, -93)}},
			want:    "pushback needs a way to push and a direction to face",
		},
		{
			name: "a pushback with a route and no direction to face",
			element: contract.Element{Kind: contract.ElementPushback,
				Route: []geo.Point{geo.At(45, -93), geo.At(45, -93.01)}},
			want: "pushback needs a way to push and a direction to face",
		},
		{
			name: "a pushback the aircraft can be flown from",
			element: func() contract.Element {
				facing := 270.0
				return contract.Element{Kind: contract.ElementPushback,
					Route:     []geo.Point{geo.At(45, -93), geo.At(45, -93.01)},
					FacingDeg: &facing}
			}(),
		},
		{
			name:    "a runway instruction with no runway",
			element: contract.Element{Kind: contract.ElementClearedTakeoff},
			want:    "cleared_takeoff needs a runway",
		},
		{
			name:    "a runway instruction whose runway is spaces",
			element: contract.Element{Kind: contract.ElementHoldShort, Runway: "   "},
			want:    "hold_short needs a runway",
		},
		{
			name:    "a climb with no altitude",
			element: contract.Element{Kind: contract.ElementClimb},
			want:    "climb needs an altitude",
		},
		{
			// Sea level is not a level to climb to, and a negative one is a
			// mistake rather than a descent.
			name:    "a climb to nothing",
			element: contract.Element{Kind: contract.ElementClimb, Altitude: &contract.Altitude{}},
			want:    "climb needs an altitude",
		},
		{
			name:    "a descent with a zero altitude",
			element: contract.Element{Kind: contract.ElementDescend, Altitude: &contract.Altitude{Feet: 0}},
			want:    "descend needs an altitude",
		},
		{
			name:    "a heading of nothing",
			element: contract.Element{Kind: contract.ElementFlyHeading},
			want:    "fly_heading needs a heading of 1 to 360",
		},
		{
			// A heading is said 1 to 360, so 0 and 361 are not headings.
			name:    "a heading of zero",
			element: contract.Element{Kind: contract.ElementFlyHeading, Heading: new(0)},
			want:    "fly_heading needs a heading of 1 to 360",
		},
		{
			name:    "a heading past north",
			element: contract.Element{Kind: contract.ElementFlyHeading, Heading: new(361)},
			want:    "fly_heading needs a heading of 1 to 360",
		},
		{
			name:    "a speed of nothing",
			element: contract.Element{Kind: contract.ElementSpeed},
			want:    "speed needs a speed",
		},
		{
			name:    "a speed of zero",
			element: contract.Element{Kind: contract.ElementSpeed, SpeedKts: new(0)},
			want:    "speed needs a speed",
		},
		{
			name:    "a direct with no fix",
			element: contract.Element{Kind: contract.ElementDirectTo},
			want:    "direct_to needs a fix",
		},
		{
			name:    "a hold with no fix",
			element: contract.Element{Kind: contract.ElementHold},
			want:    "hold needs a fix",
		},
		{
			// An approach is cleared by name or by runway; either is enough,
			// because a visual approach has a runway and no procedure.
			name:    "an approach with neither",
			element: contract.Element{Kind: contract.ElementClearedApproach},
			want:    "cleared_approach needs an approach or a runway",
		},
		{
			name:    "an arrival with no procedure",
			element: contract.Element{Kind: contract.ElementClearedArrival},
			want:    "cleared_arrival needs a procedure",
		},
		{
			name:    "a descent by a route with no procedure",
			element: contract.Element{Kind: contract.ElementDescendVia},
			want:    "descend_via needs a procedure",
		},
		{
			name:    "a contact on no channel",
			element: contract.Element{Kind: contract.ElementContact, Station: "Boston Center"},
			want:    "contact needs a frequency",
		},
		{
			name:    "a monitor on no channel",
			element: contract.Element{Kind: contract.ElementMonitor, Station: "Boston Center"},
			want:    "monitor needs a frequency",
		},
		{
			name:    "a squawk of three digits",
			element: contract.Element{Kind: contract.ElementSquawk, Squawk: "215"},
			want:    "squawk needs a four-digit octal code",
		},
		{
			// The code is four octal digits and nothing else; 8 is not one.
			name:    "a squawk that is not octal",
			element: contract.Element{Kind: contract.ElementSquawk, Squawk: "1287"},
			want:    "squawk needs a four-digit octal code",
		},
		{
			name:    "a squawk with a letter in it",
			element: contract.Element{Kind: contract.ElementSquawk, Squawk: "12A4"},
			want:    "squawk needs a four-digit octal code",
		},
		{
			name:    "a squawk of five digits",
			element: contract.Element{Kind: contract.ElementSquawk, Squawk: "12345"},
			want:    "squawk needs a four-digit octal code",
		},
		{
			name:    "a squawk that is four digits",
			element: contract.Element{Kind: contract.ElementSquawk, Squawk: "1200"},
		},
		{
			// Everything else asks nothing: these are the elements that mark
			// a transmission rather than instruct anything.
			name:    "radar contact",
			element: contract.Element{Kind: contract.ElementIdentified},
		},
		{
			name:    "traffic",
			element: contract.Element{Kind: contract.ElementTrafficInformation},
		},
		{
			name:    "stand by",
			element: contract.Element{Kind: contract.ElementStandby},
		},
		{
			name:    "go around",
			element: contract.Element{Kind: contract.ElementGoAround},
		},
		{
			name:    "resume navigation",
			element: contract.Element{Kind: contract.ElementResumeNavigation},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			element := test.element
			err := element.Validate()
			if test.want == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, "uplink: "+test.want, err.Error())
		})
	}
}

func TestAConstructsElementIsOneItsKindWillAccept(t *testing.T) {
	// The constructors exist so a role writes what it said rather than a
	// struct. One that builds an element its own Validate refuses would be a
	// role that cannot transmit.
	elements := []contract.Element{
		contract.Climb(contract.FlightLevelOf(110)),
		contract.Descend(contract.FeetOf(4000)),
		contract.Maintain(contract.FeetOf(6000)),
		contract.FlyHeading(270, contract.TurnRight),
		contract.Speed(250),
		contract.DirectTo("TUKIR"),
		contract.Contact("Boston Center", 124_650_000),
		contract.Squawk("1200"),
		contract.OnRunway(contract.ElementClearedTakeoff, "24R"),
		contract.Actionless(contract.ElementIdentified),
		contract.Actionless(contract.ElementSayAgain),
	}
	for _, element := range elements {
		assert.NoError(t, element.Validate(), element.Kind)
	}

	// The heading is magnetic and the turn says which way; either direction
	// or none is a heading the pilot may turn however they like.
	heading := contract.FlyHeading(90, contract.TurnEither)
	require.NotNil(t, heading.Heading)
	assert.Equal(t, 90, *heading.Heading)
	assert.Equal(t, contract.TurnEither, heading.Turn)
}

func TestTheFirstElementThatCannotBeFlownStopsTheTransmission(t *testing.T) {
	// A transmission carries its whole list or none of it: a machine that
	// flies the first four elements of a five and cannot read the fifth is
	// worse off than one given nothing.
	good := []contract.Element{contract.Climb(contract.FlightLevelOf(110)), contract.DirectTo("TUKIR")}
	assert.NoError(t, contract.ValidateElements(good))
	assert.NoError(t, contract.ValidateElements(nil))

	bad := append(good, contract.Element{Kind: contract.ElementSpeed})
	err := contract.ValidateElements(bad)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "speed needs a speed")
}

func TestInstructingAddsToTheTransmissionItIsGiven(t *testing.T) {
	transmission := contract.Transmission{Text: "AC21, climb and maintain one one zero"}

	returned := contract.Instructing(&transmission, contract.Climb(contract.FlightLevelOf(110)))
	require.NotNil(t, returned)
	// It returns the transmission so a role can write it inline, and it adds
	// rather than replaces: a transmission may say several things.
	assert.Same(t, &transmission, returned)
	require.Len(t, transmission.Elements, 1)

	// Instructing with nothing adds nothing, and a role with no transmission
	// to instruct is not a panic.
	assert.Same(t, &transmission, contract.Instructing(&transmission))
	assert.Len(t, transmission.Elements, 1)
	assert.Nil(t, contract.Instructing(nil, contract.Climb(contract.FlightLevelOf(110))))

	// A second call adds to the first.
	contract.Instructing(&transmission, contract.DirectTo("TUKIR"))
	require.Len(t, transmission.Elements, 2)
	assert.Equal(t, contract.ElementDirectTo, transmission.Elements[1].Kind)
}

func TestAContactIsOnlySaidWhereThereIsAnotherChannel(t *testing.T) {
	// There is nothing to tune where the pilot is already on the channel
	// they are being handed, or where no channel is published.
	assert.Nil(t, contract.ContactElements("Boston Center", 0, 124_650_000))
	assert.Nil(t, contract.ContactElements("Boston Center", 124_650_000, 124_650_000))

	elements := contract.ContactElements("Boston Center", 128_250_000, 124_650_000)
	require.Len(t, elements, 1)
	assert.Equal(t, contract.ElementContact, elements[0].Kind)
	assert.Equal(t, "Boston Center", elements[0].Station)
	assert.Equal(t, contract.FrequencyHz(128_250_000), elements[0].Frequency)
	assert.NoError(t, elements[0].Validate())
}

func TestRadarContactOpensTheTransmissionThatSaysIt(t *testing.T) {
	// Radar contact is the first thing a pilot is told and the rest follows
	// it, so the element leads whether or not the role wrote it that way.
	elements := contract.Identified(contract.Climb(contract.FlightLevelOf(110)))
	require.Len(t, elements, 2)
	assert.Equal(t, contract.ElementIdentified, elements[0].Kind)
	assert.Equal(t, contract.ElementClimb, elements[1].Kind)

	// Nothing else to say is a transmission that only identifies.
	assert.Len(t, contract.Identified(), 1)

	// The role's own list is not the one handed back, or a caller reusing a
	// slice would find the previous transmission's elements in it.
	also := []contract.Element{contract.DirectTo("TUKIR")}
	contract.Identified(also...)
	assert.Len(t, also, 1)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
