package navdata

// BoundTerminals keeps an atc.dat TRACON to the sky a terminal area can be.
//
// atc.dat files whatever a publisher drew under a field's TRACON, including
// control areas and free-route airspace that reach hundreds of miles and up to
// FL460. A TRACON volume is usually the smallest over the sky it covers, so
// Airspace.Controller would answer with that approach position for aircraft at
// cruise and they would not be handed from centre to centre.
//
// Each TRACON volume reaching further than terminalReachNM from its field is
// dropped, the rule TerminalArea keeps for the airspace file and SplitTowers
// for a tower: that far out it is a control area, and the sky is the centre's.
// A TRACON whose field is not in apt.dat is measured from the volume's own
// middle, as a fieldless tower is. A facility listed in terminalReachExempt
// keeps its volumes whole.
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
// They are the fields the rule would leave with no terminal sky from any
// source, whose volumes are otherwise a terminal area: no higher than FL245, so
// they never take an aircraft at cruise from the centre, and no further than
// 125 NM from the field.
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
