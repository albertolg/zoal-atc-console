package navdata

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// OceanicVersion changes when the table below changes. It is part of the
// dataset identity because this data is not in any file the console hashes, so
// nothing else would notice an edit.
const OceanicVersion = "oceanic-v2"

// Oceanic control is not in X-Plane. It has no apt.dat rows and no atc.dat
// records, because there is no airport and no radar. There are only a handful
// of these areas in the world and they change rarely, so they are written down
// here rather than invented per flight.
//
// The frequencies are the datalink and voice channels these areas publish. An
// oceanic clearance is not a thing to guess at, so a controller that cannot
// place an aircraft in one of these areas works no oceanic position at all.
func oceanicFacilities() []Facility {
	return []Facility{
		oceanic("Gander Oceanic", "CZQX", "CAN", 60, -50, 30, 45, -30, 8831000, 8891000),
		oceanic("Shanwick Oceanic", "EGGX", "GBR", 61, -30, 45, 61, -10, 8879000, 8942000),
		oceanic("Santa Maria Oceanic", "LPPO", "PRT", 45, -40, 20, 45, -15, 8906000, 6628000),
		oceanic("New York Oceanic", "KZWY", "USA", 44, -60, 20, 40, -40, 8846000, 6577000),
		oceanic("Reykjavik Oceanic", "BIRD", "ISL", 90, -75, 61, 73, 0, 8891000, 5616000),
		oceanic("Bodo Oceanic", "ENOB", "NOR", 90, -10, 65, 82, 30, 8891000, 5616000),
		oceanic("Anchorage Oceanic", "PAZA", "USA", 70, -180, 45, 60, -140, 8915000, 6655000),
		oceanic("Auckland Oceanic", "NZZO", "NZL", -5, 155, -60, -30, -175, 8867000, 5643000),
	}
}

// oceanic builds one area as a rectangle of airspace from the surface up. The
// real boundaries are more intricate than four corners; what this has to answer
// is which oceanic controller an aircraft over open water is talking to, and a
// rectangle answers that without pretending to a precision nobody published
// here.
//
// The country is the state that provides the service — Shanwick is the UK's,
// worked from Prestwick, and New York's is the FAA's — and it decides whose
// order the controller works to.
func oceanic(name, id, country string, northLat, westLon, southLat, midLat, eastLon float64, frequencies ...contract.FrequencyHz) Facility {
	_ = midLat
	return Facility{
		Name: name, FacilityID: id, ICAO: id, Country: country,
		Role: contract.RoleOceanic, Published: "oceanic",
		Frequencies: frequencies,
		Airspace: []Volume{{
			FloorFt: 0, CeilingFt: 60000,
			Points: []Point{
				{LatitudeDeg: northLat, LongitudeDeg: westLon},
				{LatitudeDeg: northLat, LongitudeDeg: eastLon},
				{LatitudeDeg: southLat, LongitudeDeg: eastLon},
				{LatitudeDeg: southLat, LongitudeDeg: westLon},
			},
		}},
	}
}

// oceanicFingerprint identifies the embedded table so a change to it produces a
// different dataset, exactly as a changed source file does.
func oceanicFingerprint() Fingerprint {
	digest := sha256.New()
	_, _ = fmt.Fprintf(digest, "%s\n", OceanicVersion)
	for _, facility := range oceanicFacilities() {
		_, _ = fmt.Fprintf(digest, "%s|%s|%s|%v\n", facility.FacilityID, facility.Name, facility.Country, facility.Frequencies)
	}
	return Fingerprint{
		Kind: KindOceanic, Origin: OriginBuiltIn, Label: OceanicVersion,
		Path: "(built in)", SHA256: hex.EncodeToString(digest.Sum(nil)),
	}
}
