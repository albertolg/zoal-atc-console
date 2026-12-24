package navdata

// BoundTerminals keeps an atc.dat TRACON to the sky a terminal area can be
// (#1261).
//
// atc.dat files whatever a publisher drew under a field's TRACON, and 269 of
// its 4,360 TRACON volumes reach more than terminalReachNM from their field:
// Gran Canaria's runs from 1,000 feet to FL460 over the whole Canaries centre,
// Hong Kong's to 60,000 feet 339 miles out, and Europe's free-route areas are
// filed as TRACONs named FREE RT ASPC. A TRACON volume is usually the smallest
// over the sky it covers, so Airspace.Controller answered with an approach
// position at FL340 hundreds of miles from its field, and MML101 was never
// handed from Casablanca to Canaries (C95).
//
// Each TRACON volume reaching further than terminalReachNM from its field is
// dropped, the rule TerminalArea keeps for the airspace file and SplitTowers
// for a tower: that far out it is a control area, and the sky is the centre's.
// A TRACON whose field is not in apt.dat is measured from the volume's own
// middle, as a fieldless tower is. A facility listed in terminalReachExempt
// keeps its volumes whole; the list is where a real terminal area drawn past
// the limit is written down, with the evidence for it.
//
// It runs before SplitTowers, which reads a field's terminal ceiling from its
// TRACON and would otherwise lift a tower's sky to a control area's top.
func BoundTerminals(facilities []Facility, airports map[string]*Airport) []Facility {
	out := make([]Facility, 0, len(facilities))
	for _, facility := range facilities {
		if facility.Published != "tracon" || terminalReachExempt[facilityAirport(facility)] != "" {
			out = append(out, facility)
			continue
		}
		airport := airports[facilityAirport(facility)]
		var kept []Volume
		for _, volume := range facility.Airspace {
			from := airport
			if from == nil || !usableAirportPosition(from) {
				latitude, longitude := centroid(volume.Points)
				from = &Airport{LatitudeDeg: latitude, LongitudeDeg: longitude}
			}
			if volumeReachNM(volume, from) <= terminalReachNM {
				kept = append(kept, volume)
			}
		}
		if len(kept) == 0 {
			continue
		}
		facility.Airspace = kept
		out = append(out, facility)
	}
	return out
}

// terminalReachExempt names the TRACONs kept whole however far they reach,
// keyed by the field they are filed under, each with the reason.
//
// The list is what a survey of the live atc.dat found (#1261): the fields that
// the rule would leave with no terminal sky at all, from any source, whose
// dropped volumes are still a terminal area by every other measure — no higher
// than FL245, so they never take an aircraft at cruise from the centre, and no
// further than 125 NM from the field, a quarter past the limit. Every other
// field left with nothing was a control area: Europe's free-route areas,
// volumes to FL450 and above, or volumes reaching 130 to 440 NM.
var terminalReachExempt = map[string]string{
	"FKKR": "Garoua: 3,000 to FL245, 124 NM",
	"FLSW": "Solwezi: 8,500 to FL245, 113 NM",
	"FZWA": "Mbuji-Mayi: 3,500 to FL245, 118 NM",
	"HAMK": "Mekele: 13,000 to FL240, 114 NM",
	"HHAS": "Asmara: 11,500 to FL245, 101 NM",
	"HTGW": "Songwe: 1,500 to FL245, 100 NM",
	"MWCR": "Owen Roberts, Cayman: 1,500 to FL245, 113 NM",
	"SCIP": "Mataveri, Easter Island: 2,000 to FL245, 121 NM",
	"SPST": "Tarapoto: 2,000 to FL245, 120 NM",
	"SUMU": "Montevideo Carrasco: surface to FL245, 110 NM",
	"TBPB": "Grantley Adams, Barbados: 3,000 to FL245, 110 NM",
	"WAWW": "Kendari Haluoleo: 10,000 to FL245, 122 NM",
}
