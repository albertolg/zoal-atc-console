package contract

import "strings"

// ApproachKind is what kind of instrument approach a published procedure is.
//
// It lives here rather than in the navdata package because it is what a
// controller says: an approach clearance names the kind and the runway, and
// "cleared RNAV runway two five approach" is those two facts spoken.
type ApproachKind string

const (
	ApproachILS        ApproachKind = "ils"
	ApproachLocaliser  ApproachKind = "localizer"
	ApproachBackcourse ApproachKind = "localizer_backcourse"
	ApproachLDA        ApproachKind = "lda"
	ApproachRNAV       ApproachKind = "rnav"
	ApproachGPS        ApproachKind = "gps"
	ApproachGLS        ApproachKind = "gls"
	ApproachVOR        ApproachKind = "vor"
	ApproachVORDME     ApproachKind = "vor_dme"
	ApproachNDB        ApproachKind = "ndb"
	ApproachNDBDME     ApproachKind = "ndb_dme"
	ApproachSDF        ApproachKind = "sdf"
	ApproachMLS        ApproachKind = "mls"
	ApproachIGS        ApproachKind = "igs"
	ApproachTACAN      ApproachKind = "tacan"
	// ApproachOther is a published approach whose type letter this console does
	// not recognise. It is still an approach and still named; what it is not is
	// something to guess at.
	ApproachOther ApproachKind = "other"
)

// Spoken is what a controller calls this approach on the radio.
func (k ApproachKind) Spoken() string {
	switch k {
	case ApproachILS:
		return "ILS"
	case ApproachLocaliser:
		return "localizer"
	case ApproachBackcourse:
		return "localizer backcourse"
	case ApproachLDA:
		return "LDA"
	case ApproachRNAV:
		return "RNAV"
	case ApproachGPS:
		return "GPS"
	case ApproachGLS:
		return "GLS"
	case ApproachVOR:
		return "VOR"
	case ApproachVORDME:
		return "VOR DME"
	case ApproachNDB:
		return "NDB"
	case ApproachNDBDME:
		return "NDB DME"
	case ApproachSDF:
		return "SDF"
	case ApproachMLS:
		return "MLS"
	case ApproachIGS:
		return "IGS"
	case ApproachTACAN:
		return "TACAN"
	default:
		return ""
	}
}

// SpokenName is a published approach as it is said: the kind, and the letter
// that tells it apart from another of the same kind to the same runway, in
// the phonetic alphabet. Winnipeg publishes RNAV (GNSS) Y and Z to runway 18,
// starting at different fixes, and "cleared RNAV runway one eight approach"
// from EBLUN named neither; the pilot had to work out it was Zulu from the
// fix (FAA JO 7110.65 4-8-1 names the specific procedure to be flown).
//
// The letter is the CIFP identifier's multiple-approach indicator, the
// character after the runway: R18-Z is Z, R05RE is E, I05R has none. Empty
// where this console does not know the kind.
func (p *Procedure) SpokenName() string {
	kind := p.Approach.Spoken()
	if kind == "" {
		return ""
	}
	if letter := p.approachLetter(); letter != 0 {
		return kind + " " + callsignAlphabet[letter-'A']
	}
	return kind
}

// approachLetter is the identifier's multiple-approach indicator, or zero.
func (p *Procedure) approachLetter() byte {
	ident := strings.ToUpper(strings.TrimSpace(p.Ident))
	if len(ident) < 5 || ident[1] < '0' || ident[1] > '9' || ident[2] < '0' || ident[2] > '9' {
		return 0
	}
	if letter := ident[4]; letter >= 'A' && letter <= 'Z' {
		return letter
	}
	return 0
}
