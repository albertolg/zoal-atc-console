package scenario

import "github.com/x-z7a/zoal-atc-console/internal/atc/contract"

// Airlines is a table of operators by designator, each with its telephony and
// its company, as FAA JO 7340.2 publishes them.
type Airlines map[string][2]string

// Telephony is the word a controller says for the operator.
func (a Airlines) Telephony(designator string) (string, bool) {
	row, found := a[designator]
	return row[0], found
}

// Company is the company the designator is assigned to, where the table has it.
func (a Airlines) Company(designator string) (string, bool) {
	row, found := a[designator]
	return row[1], found && row[1] != ""
}

// Operators is every designator that publishes a name, as either.
func (a Airlines) Operators(name string) []string {
	var named []string
	for designator, row := range a {
		for _, published := range row {
			if published != "" && contract.OperatorKey(published) == contract.OperatorKey(name) {
				named = append(named, designator)
				break
			}
		}
	}
	return named
}

// ClaimedCallsign is what the model read as the pilot's callsign, in a whole
// transmission to an aircraft with a callsign of its own, and whether they are
// the same aircraft.
type ClaimedCallsign struct {
	Name, Callsign, Claimed, Said string
	Theirs                        bool
}

// CallsignOperators is the operators ClaimedCallsigns is read with.
func CallsignOperators() Airlines {
	return Airlines{
		"ANZ": {"NEW ZEALAND", "AIR NEW ZEALAND LTD"},
		"BAW": {"SPEEDBIRD", "BRITISH AIRWAYS"},
		"CCA": {"AIR CHINA", "AIR CHINA LIMITED"},
		"DAL": {"DELTA", "DELTA AIR LINES, INC."},
		"UAL": {"UNITED", "UNITED AIRLINES, INC."},
	}
}

// ClaimedCallsigns is the transmissions every position that identifies a pilot
// by callsign is asked. What only one position answers is in its own test.
func ClaimedCallsigns() []ClaimedCallsign {
	return []ClaimedCallsign{
		{
			Name: "written", Callsign: "DAL114", Claimed: "DAL114",
			Said: "delivery, DAL114, request", Theirs: true,
		},
		{
			Name: "written apart", Callsign: "AC21", Claimed: "ac-21",
			Said: "ac-21, request", Theirs: true,
		},
		{
			Name: "spelled out", Callsign: "AC21", Claimed: "Alpha Charlie two one",
			Said: "Alpha Charlie two one, request", Theirs: true,
		},
		{
			Name: "a registration with an x-ray", Callsign: "N5X", Claimed: "November five x-ray",
			Said: "November five x-ray, request", Theirs: true,
		},
		{
			Name: "an airline's x-ray", Callsign: "DAL2X", Claimed: "Delta two x-ray",
			Said: "Delta two x-ray, request", Theirs: true,
		},
		{
			Name: "telephony and digits", Callsign: "DAL141", Claimed: "Delta 141",
			Said: "Delta 141, request", Theirs: true,
		},
		{
			Name: "telephony and groups", Callsign: "DAL141", Claimed: "Delta one forty-one",
			Said: "Delta one forty-one, request", Theirs: true,
		},
		{
			Name: "telephony of two words", Callsign: "CCA858", Claimed: "Air China eight fifty-eight",
			Said: "Air China eight fifty-eight, request", Theirs: true,
		},
		{
			Name: "the company around the telephony", Callsign: "ANZ1551", Claimed: "Air New Zealand fifteen fifty-one",
			Said: "Air New Zealand fifteen fifty-one, request", Theirs: true,
		},
		{
			Name: "the company instead of the telephony", Callsign: "BAW12", Claimed: "British Airways 12",
			Said: "British Airways 12, request", Theirs: true,
		},
		{
			Name: "telephony run together", Callsign: "CCA858", Claimed: "airchina 858",
			Said: "request/ airchina 858", Theirs: true,
		},
		{
			Name: "cut short, the operator named once", Callsign: "DAL2988", Claimed: "Delta",
			Said: "Delta twenty-nine eighty-eight, request", Theirs: true,
		},
		{
			Name: "cut short, a taxiway Delta first", Callsign: "DAL2988", Claimed: "Delta",
			Said: "at Delta three, request, Delta twenty-nine eighty-eight", Theirs: true,
		},
		{
			Name: "cut short, and never said in full", Callsign: "DAL2988", Claimed: "Delta",
			Said: "at Delta three, Delta, request", Theirs: false,
		},
		{
			Name: "cut short, and every number another's", Callsign: "DAL2988", Claimed: "Delta",
			Said: "at Delta three, request, Delta twenty-nine seventy-seven", Theirs: false,
		},
		{
			Name: "another flight number", Callsign: "DAL114", Claimed: "Delta 141",
			Said: "Delta 141, request", Theirs: false,
		},
		{
			Name: "a longer flight number", Callsign: "DAL114", Claimed: "Delta 1145",
			Said: "Delta 1145, request", Theirs: false,
		},
		{
			// UNITED is UAL's telephony, said cleanly: another aircraft, even
			// with no other 114 in the picture (#1437).
			Name: "another operator", Callsign: "DAL114", Claimed: "United 114",
			Said: "United 114, request", Theirs: false,
		},
		{
			Name: "another aircraft that mentions this one", Callsign: "DAL114", Claimed: "Delta 2988",
			Said: "Delta 2988, behind Delta 114, request", Theirs: false,
		},
		{
			Name: "one word of the company", Callsign: "ANZ1551", Claimed: "Air 1551",
			Said: "Air 1551, request", Theirs: false,
		},
		{
			Name: "nothing claimed", Callsign: "DAL114", Claimed: "",
			Said: "request", Theirs: true,
		},
	}
}
