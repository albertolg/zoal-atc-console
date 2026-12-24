package contract_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The letters of an identifier said one at a time are the pilot's own words,
// not a judge's reading of them. Over Pueblo "K P U B" came out of the
// recogniser as "K-U-P-U-B" and then as "Kilo, Bravo, Uniform, Bravo", which
// is Broken Bow, Nebraska; given the hyphens the model wrote KUPU (Center
// C101). So the run of letters is read here and handed over, not inferred.
func TestTheLettersAircraftSpellsOutAreItsIdentifier(t *testing.T) {
	for _, tt := range []struct {
		said string
		want string
	}{
		{"Kilo, Bravo, Uniform, Bravo", "KBUB"},
		{"kilo bravo uniform bravo", "KBUB"},
		{"K-U-P-U-B", "KUPUB"},
		{"K P U B", "KPUB"},
		{"Xray Romeo Alfa Mike", "XRAM"},
		{"X-RAY, ROMEO, ALFA, MIKE", "XRAM"},
		// A run of four or five is an identifier. Two is a word, six is a
		// sentence, and neither is a field.
		{"Kilo Bravo", ""},
		{"Kilo, Bravo, Uniform, Bravo, Zulu, Alfa", ""},
		// A word the alphabet does not hold breaks the run rather than being
		// read as letters, so a name inside a sentence is still a name.
		{"Kilo Bravo, then, Alfa Bravo Charlie Delta", "ABCD"},
		{"Kilo Bravo 7", ""},
		// The longest run is the identifier; a shorter one said after it does
		// not replace it.
		{"Alpha Bravo Charlie Delta Echo, and, Kilo Bravo Charlie Delta", "ABCDE"},
	} {
		assert.Equal(t, tt.want, contract.SpelledIdentifier(tt.said), "%q", tt.said)
	}
}

// fields is the airport port over a table of positions, so a test says where
// each field is and the distances are the ones the package measures.
func fields(table map[string]geo.Point) contract.Airports {
	return contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		at, found := table[icao]
		if !found {
			return contract.Airport{}, false, nil
		}
		return contract.Airport{ICAO: icao, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, true, nil
	})
}

// Pueblo, Colorado, and Broken Bow, Nebraska, six hundred miles apart: the two
// fields the Pueblo transcript was read as.
var (
	pueblo    = geo.At(38.29, -104.49)
	brokenBow = geo.At(45.00, -95.00)
)

// Once the field is known, one a letter away from it is the same field. That
// is what saved the aircraft over Pueblo, and it is why the field already
// known to be where the aircraft is going wins over a different field the
// words spell out exactly.
func TestTheFieldAlreadyBeingFlownToWinsWhenTheNameIsOneLetterOff(t *testing.T) {
	f := contract.LandingFields{Airports: fields(map[string]geo.Point{"KPUB": pueblo, "KBUB": brokenBow})}
	said := contract.SaidField{Transcript: "Kilo, Bravo, Uniform, Bravo", From: pueblo}

	assert.Equal(t, "KPUB", f.Identified(context.Background(), contract.SaidField{
		Transcript: said.Transcript,
		Held:       "KPUB",
		From:       said.From,
	}))
	// The same words with nothing held name the field they spell out.
	assert.Equal(t, "KBUB", f.Identified(context.Background(), said))
}

// One letter apart is only a reason to prefer the field held where the other
// one is far away. A field a few miles off answers to the words as well as the
// held one does, and then the words win: the pilot named a field that is there.
func TestAFieldCloseByIsNamedEvenWhenTheHeldOneIsOneLetterAway(t *testing.T) {
	alongside := geo.At(38.35, -104.55)
	f := contract.LandingFields{Airports: fields(map[string]geo.Point{"KPUB": pueblo, "KBUB": alongside})}
	assert.Equal(t, "KBUB", f.Identified(context.Background(), contract.SaidField{
		Transcript: "Kilo, Bravo, Uniform, Bravo",
		Held:       "KPUB",
		From:       pueblo,
	}))
}

// A five-letter name is a waypoint far more often than a field, so it is
// checked against the fixes first and only then read as a field with one of
// its letters dropped — and only where exactly one field close by answers.
func TestFiveLettersWithOneDroppedNameTheOneFieldCloseBy(t *testing.T) {
	spelled := contract.SaidField{
		Transcript: "Kilo, Delta, Echo, November, Zulu",
		From:       geo.At(40.00, -100.00),
	}
	// KDEN is one of the five ways to drop a letter from KDENZ, and the only
	// published field within a hundred miles of it.
	one := contract.LandingFields{Airports: fields(map[string]geo.Point{"KDEN": geo.At(40.10, -100.10)})}
	assert.Equal(t, "KDEN", one.Identified(context.Background(), spelled))
	// Two fields answer to the same dropped letter, and a field is offered
	// rather than guessed between them.
	two := contract.LandingFields{Airports: fields(map[string]geo.Point{
		"KDNZ": geo.At(40.10, -100.10),
		"KDEN": geo.At(40.11, -100.11),
	})}
	assert.Equal(t, "", two.Identified(context.Background(), spelled))
}

// A five-letter name that is a fix is a fix. Reading it as a field with a
// letter dropped would send an aircraft to an airport because it shared four
// letters with a waypoint on its own route.
func TestAFiveLetterNameThatIsAFixNamesNoField(t *testing.T) {
	f := contract.LandingFields{
		Airports: fields(map[string]geo.Point{"KDEN": geo.At(40.10, -100.10)}),
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			if ident != "KDENZ" {
				return contract.Fix{}, false, nil
			}
			return contract.Fix{Ident: ident}, true, nil
		}),
	}
	assert.Equal(t, "", f.Identified(context.Background(), contract.SaidField{
		Transcript: "Kilo, Delta, Echo, November, Zulu",
		From:       geo.At(40.00, -100.00),
	}))
}

// One letter apart is measured, not guessed: a letter added or dropped, or one
// letter changed in place, is the field already held. Two changes is a
// different field, and offering the held one for it would send the aircraft to
// somewhere it never asked for.
func TestOneLetterApartIsOneLetter(t *testing.T) {
	nothing := contract.LandingFields{Airports: fields(map[string]geo.Point{})}
	for _, tt := range []struct {
		held  string
		slots []string
		want  string
	}{
		{"KPUB", []string{"KPUBX"}, "KPUB"},
		{"KPUB", []string{"KPTC"}, ""},
		{"KPU", []string{"KPUBW"}, ""},
		{"KPUB", []string{"KPUB"}, "KPUB"},
	} {
		got := nothing.Identified(context.Background(), contract.SaidField{
			Held:  tt.held,
			Slots: tt.slots,
			From:  geo.At(40, -100),
		})
		assert.Equal(t, tt.want, got, "held %q, said %q", tt.held, tt.slots)
	}
}

// What the judge wrote down is a candidate too, and it arrives however the
// source wrote it: hyphens, dots, spaces and lower case are none of them a
// different identifier.
func TestASlotTheJudgeWroteIsTheFieldItNamed(t *testing.T) {
	f := contract.LandingFields{Airports: fields(map[string]geo.Point{"CYYZ": pueblo})}
	for _, slots := range [][]string{{"cyyz"}, {"  cyyz  "}, {"cy-yz"}, {"c.yy.z"}} {
		assert.Equal(t, "CYYZ", f.Identified(context.Background(), contract.SaidField{Slots: slots}), "%q", slots)
	}
}

// The pilot's own letters come before the judge's: the transcript is what was
// said, and the slot is a reading of it.
func TestTheLettersSaidBeatTheSlot(t *testing.T) {
	f := contract.LandingFields{Airports: fields(map[string]geo.Point{
		"KBUB": brokenBow,
		"KPUB": pueblo,
	})}
	assert.Equal(t, "KPUB", f.Identified(context.Background(), contract.SaidField{
		Transcript: "Kilo, Papa, Uniform, Bravo",
		Slots:      []string{"KBUB"},
	}))
}

// A name too short or too long to be an identifier is passed over rather than
// guessed at, and a four-letter name no field answers to names nothing.
func TestANameNoFieldAnswersToNamesNothing(t *testing.T) {
	f := contract.LandingFields{Airports: fields(map[string]geo.Point{"CYYZ": pueblo})}
	for _, slots := range [][]string{
		{"AB"},
		{"CYYZZZZ"},
		{"KDEN"},
		{"AB", "KDEN"},
	} {
		assert.Equal(t, "", f.Identified(context.Background(), contract.SaidField{Slots: slots}), "%q", slots)
	}
}

// Every port is optional and a missing one finds less, never something else.
func TestWithoutThePortsThereIsNoFieldToName(t *testing.T) {
	ctx := context.Background()
	spelled := contract.SaidField{Transcript: "Kilo, Bravo, Uniform, Bravo", Slots: []string{"CYYZ"}, Held: "CYYZ"}

	assert.Equal(t, "", (&contract.LandingFields{}).Identified(ctx, spelled))
	assert.Equal(t, "", (&contract.LandingFields{
		Airports: fields(map[string]geo.Point{"CYYZ": pueblo}),
	}).Named(ctx, "landing Pueblo", contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100}))
	_, found := (&contract.LandingFields{}).Nearest(ctx, contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100})
	assert.False(t, found)
}

// A position of nothing is not a position. An aircraft whose feed has not
// reported yet is offered the nearest field to null island, which is nowhere.
func TestAnAircraftWithNoPositionIsOfferedNoField(t *testing.T) {
	f := contract.LandingFields{
		Airports: fields(map[string]geo.Point{"CYYZ": pueblo}),
		Nearby:   nearbyOf(),
		Surfaces: surfacesOf(map[string]float64{"CYYZ": 9000}),
	}
	_, found := f.Nearest(context.Background(), contract.AircraftState{})
	assert.False(t, found)
}

// nearbyOf answers the same list of fields to every question, in order.
func nearbyOf(list ...contract.NearbyAirport) contract.NearbyAirports {
	return contract.NearbyAirportsFunc(func(context.Context, geo.Point, float64) ([]contract.NearbyAirport, error) {
		return list, nil
	})
}

// A field is offered where it publishes pavement long enough, and — for
// anything but a light propeller aircraft — an instrument approach, which is
// the dataset's only evidence of a paved runway somebody maintains.
//
// The lengths are this console's rather than a published table, and the table
// below is that decision written down: a light propeller aircraft is offered a
// two-and-a-half-thousand-foot strip and nothing else has to be there, a jet
// needs five thousand and a paved approach, a heavy seven thousand.
func TestTheRunwayAFieldNeedsToTakeAType(t *testing.T) {
	here := contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100}
	for _, tt := range []struct {
		name     string
		wake     contract.WakeCategory
		engine   string
		lengthFt float64
		approach bool
		want     bool
	}{
		{"a light propeller takes a short strip with nothing published for it",
			contract.WakeLight, "piston", 3000, false, true},
		{"a strip too short even for that", contract.WakeLight, "piston", 2000, false, false},
		{"light is not the same as propeller", contract.WakeLight, "jet", 3000, false, false},
		{"a jet needs five thousand feet and an approach", contract.WakeMedium, "jet", 6000, false, false},
		{"and takes the field once one is published", contract.WakeMedium, "jet", 6000, true, true},
		{"a turboprop is not offered the short strip either", contract.WakeMedium, "turboprop", 3000, false, false},
		{"a heavy needs seven thousand", contract.WakeHeavy, "jet", 6000, true, false},
		{"and is offered a field with it", contract.WakeHeavy, "jet", 8000, true, true},
		{"a super is a heavy as far as the runway goes", contract.WakeSuper, "jet", 8000, true, true},
		{"a type nothing is published about is treated as a jet", "", "", 3000, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ownship := here
			ownship.AircraftType = "TTTT"
			f := contract.LandingFields{
				Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
					airport := contract.Airport{ICAO: icao, LatitudeDeg: 40.1, LongitudeDeg: -100.1}
					if tt.approach {
						airport.Procedures = []contract.Procedure{{Kind: contract.ProcedureApproach, Ident: "I07"}}
					}
					return airport, true, nil
				}),
				Nearby:   nearbyOf(contract.NearbyAirport{ICAO: "KTEST", DistanceNM: 5}),
				Surfaces: surfacesOf(map[string]float64{"KTEST": tt.lengthFt}),
				Wake: contract.WakeCategoriesFunc(func(context.Context, string) (contract.WakeCategory, bool) {
					return tt.wake, tt.wake != ""
				}),
				Sizes: contract.AircraftSizesFunc(func(context.Context, string) (contract.AircraftSize, bool) {
					return contract.AircraftSize{Engine: tt.engine}, tt.engine != ""
				}),
			}
			_, found := f.Nearest(context.Background(), ownship)
			assert.Equal(t, tt.want, found)
		})
	}
}

// surfacesOf gives every field one runway of the stated length, both ends on
// one meridian so the distance between them is exact.
func surfacesOf(lengthFt map[string]float64) contract.Surfaces {
	return contract.SurfacesFunc(func(_ context.Context, icao string) (contract.Surface, bool, error) {
		feet, found := lengthFt[icao]
		if !found {
			return contract.Surface{}, false, nil
		}
		return contract.Surface{AirportID: icao, Runways: []contract.Runway{pavement(feet)}}, true, nil
	})
}

// nauticalMileFt is the foot a nautical mile is made of, the same figure the
// package measures runway length with.
const nauticalMileFt = 1852.0 / 0.3048

func pavement(feet float64) contract.Runway {
	// Both ends on one meridian: with no difference in longitude the great
	// circle between them is the meridian itself, so the distance is exact.
	dLat := feet / nauticalMileFt / (math.Pi * 3440.065) * 180
	return contract.Runway{Ends: []contract.RunwayEnd{
		{Ident: "07", LatitudeDeg: 40 - dLat/2, LongitudeDeg: -100},
		{Ident: "25", LatitudeDeg: 40 + dLat/2, LongitudeDeg: -100},
	}}
}

// The nearest field is not always the one offered: a strip a few miles away
// too short for the aircraft is passed over for one further off that can take
// it, and the question asked of the index is the hundred miles an aircraft in
// trouble may be offered.
func TestTheNearestFieldThatCanTakeTheAircraft(t *testing.T) {
	here := contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100, AircraftType: "B757"}
	var askedFor float64
	f := contract.LandingFields{
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{
				ICAO:         icao,
				LatitudeDeg:  40.1,
				LongitudeDeg: -100.1,
				Procedures:   []contract.Procedure{{Kind: contract.ProcedureApproach, Ident: "I22"}},
			}, true, nil
		}),
		Nearby: contract.NearbyAirportsFunc(func(_ context.Context, _ geo.Point, withinNM float64) ([]contract.NearbyAirport, error) {
			askedFor = withinNM
			return []contract.NearbyAirport{
				{ICAO: "KSHORT", DistanceNM: 4},
				{ICAO: "KLONG", DistanceNM: 22},
			}, nil
		}),
		Surfaces: surfacesOf(map[string]float64{"KSHORT": 3000, "KLONG": 9000}),
		Wake: contract.WakeCategoriesFunc(func(context.Context, string) (contract.WakeCategory, bool) {
			return contract.WakeMedium, true
		}),
		Sizes: contract.AircraftSizesFunc(func(context.Context, string) (contract.AircraftSize, bool) {
			return contract.AircraftSize{Engine: "jet"}, true
		}),
	}
	airport, found := f.Nearest(context.Background(), here)
	require.True(t, found)
	assert.Equal(t, "KLONG", airport.ICAO)
	assert.InDelta(t, 100.0, askedFor, 0.001)
}

// A field is only offered where the diagram says it has pavement, so a field
// the dataset lists but holds no diagram for is passed over.
func TestAFieldWithNoDiagramIsNotOffered(t *testing.T) {
	f := contract.LandingFields{
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: icao}, true, nil
		}),
		Nearby:   nearbyOf(contract.NearbyAirport{ICAO: "KNODIAGRAM", DistanceNM: 3}),
		Surfaces: surfacesOf(nil),
	}
	_, found := f.Nearest(context.Background(), contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100})
	assert.False(t, found)
}

// A failure from the index is no field, not the nearest one it happened to
// return before failing.
func TestAFailureFindingFieldsFindsNone(t *testing.T) {
	f := contract.LandingFields{
		Airports: fields(map[string]geo.Point{"CYYZ": pueblo}),
		Nearby: contract.NearbyAirportsFunc(func(context.Context, geo.Point, float64) ([]contract.NearbyAirport, error) {
			return nil, context.DeadlineExceeded
		}),
		Surfaces: surfacesOf(map[string]float64{"CYYZ": 9000}),
	}
	_, found := f.Nearest(context.Background(), contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100})
	assert.False(t, found)
	assert.Equal(t, "", f.Named(context.Background(), "landing Pueblo",
		contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100}))
}

// "Landing Pueblo" is a name, not an identifier, and the words that say which
// airport it is are the ones scored: "the", "nearest", "airport" and
// "international" say nothing about which one.
func TestTheFieldCalledByNameIsTheNearestThatCanTakeIt(t *testing.T) {
	here := contract.AircraftState{LatitudeDeg: 40, LongitudeDeg: -100, AircraftType: "B738"}
	airports := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		return contract.Airport{
			ICAO:         icao,
			LatitudeDeg:  40.1,
			LongitudeDeg: -100.1,
			Procedures:   []contract.Procedure{{Kind: contract.ProcedureApproach, Ident: "I07"}},
		}, true, nil
	})
	named := func(list []contract.NearbyAirport, lengths map[string]float64) string {
		f := contract.LandingFields{
			Airports: airports,
			Nearby:   nearbyOf(list...),
			Surfaces: surfacesOf(lengths),
			Wake: contract.WakeCategoriesFunc(func(context.Context, string) (contract.WakeCategory, bool) {
				return contract.WakeMedium, true
			}),
			Sizes: contract.AircraftSizesFunc(func(context.Context, string) (contract.AircraftSize, bool) {
				return contract.AircraftSize{Engine: "jet"}, true
			}),
		}
		return f.Named(context.Background(), "landing Pueblo", here)
	}
	both := []contract.NearbyAirport{
		{ICAO: "KA", Name: "Pueblo Memorial Airport", DistanceNM: 8},
		{ICAO: "KB", Name: "Pueblo Cheyenne County", DistanceNM: 40},
	}
	long := map[string]float64{"KA": 9000, "KB": 9000}

	// Both can take it, so the nearer one is the answer.
	assert.Equal(t, "KA", named(both, long))
	// Only the further one can, and being further does not matter: an aircraft
	// sent to a strip it cannot land on has not been helped.
	assert.Equal(t, "KB", named(both, map[string]float64{"KA": 3000, "KB": 9000}))
	// A field sharing no word with what was said is not a candidate however
	// near it is.
	assert.Equal(t, "", named([]contract.NearbyAirport{
		{ICAO: "KC", Name: "Lambton Shores", DistanceNM: 1},
	}, long))

	// And words that name no airport at all ask nothing.
	quiet := contract.LandingFields{Airports: airports, Nearby: nearbyOf(both...), Surfaces: surfacesOf(long)}
	assert.Equal(t, "", quiet.Named(context.Background(), "landing the nearest field", here))
}

func TestWordsThatNameAnAirport(t *testing.T) {
	for _, tt := range []struct {
		said string
		want bool
	}{
		{"landing Pueblo", true},
		{"diverting to Toronto Pearson Intl", true},
		{"the nearest airport", false},
		{"a", false},
		{"", false},
	} {
		assert.Equal(t, tt.want, contract.NamesAirport(tt.said), "%q", tt.said)
	}
}

func TestTwoNamesForTheSameAirport(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"Toronto International Airport", "Toronto Pearson Intl", true},
		{"Toronto Pearson International Airport", "Lester B. Pearson Toronto", true},
		{"Los Angeles International", "San Francisco International", false},
		{"", "Toronto", false},
	} {
		assert.Equal(t, tt.want, contract.SharesAirportName(tt.a, tt.b), "%q, %q", tt.a, tt.b)
	}
}
