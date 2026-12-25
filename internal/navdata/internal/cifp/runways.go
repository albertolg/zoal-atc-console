package cifp

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Runways reads the runways the file publishes, each with its two thresholds.
//
// The file lists ends rather than runways:
//
//	RWY:RW33 ,-0061,      ,01508, ,ITGZ,1,   ;N16330799,W093011170,0000;
//
// so each is paired with its reciprocal, and an end published without one is
// left out.
func Runways(text string) []contract.Runway {
	var ends []contract.RunwayEnd
	byIdent := map[string]contract.RunwayEnd{}
	for line := range strings.SplitSeq(text, "\n") {
		body, isRunway := strings.CutPrefix(strings.TrimSpace(line), "RWY:")
		if !isRunway {
			continue
		}
		head, place, _ := strings.Cut(body, ";")
		name, _, _ := strings.Cut(head, ",")
		idents := RunwayEnds(name)
		position := strings.Split(strings.TrimRight(place, ";"), ",")
		if len(idents) != 1 || len(position) < 2 {
			continue
		}
		latitude, okLatitude := coordinate(position[0], 2)
		longitude, okLongitude := coordinate(position[1], 3)
		if !okLatitude || !okLongitude {
			continue
		}
		end := contract.RunwayEnd{Ident: idents[0], LatitudeDeg: latitude, LongitudeDeg: longitude}
		if _, listed := byIdent[end.Ident]; listed {
			continue
		}
		byIdent[end.Ident] = end
		ends = append(ends, end)
	}
	var out []contract.Runway
	paired := map[string]bool{}
	for _, end := range ends {
		other, published := byIdent[reciprocal(end.Ident)]
		if !published || paired[end.Ident] {
			continue
		}
		paired[end.Ident], paired[other.Ident] = true, true
		out = append(out, contract.Runway{Ends: []contract.RunwayEnd{end, other}})
	}
	return out
}

// Threshold is one runway end as the file publishes it, with the elevation the
// pavement dataset does not carry.
type Threshold struct {
	Ident        string
	LatitudeDeg  float64
	LongitudeDeg float64
	ElevationFt  float64
}

// Thresholds reads every runway end the file publishes, paired or not.
func Thresholds(text string) []Threshold {
	var out []Threshold
	for line := range strings.SplitSeq(text, "\n") {
		body, isRunway := strings.CutPrefix(strings.TrimSpace(line), "RWY:")
		if !isRunway {
			continue
		}
		head, place, _ := strings.Cut(body, ";")
		fields := strings.Split(head, ",")
		idents := RunwayEnds(fields[0])
		position := strings.Split(strings.TrimRight(place, ";"), ",")
		if len(idents) != 1 || len(position) < 2 {
			continue
		}
		latitude, okLatitude := coordinate(position[0], 2)
		longitude, okLongitude := coordinate(position[1], 3)
		if !okLatitude || !okLongitude {
			continue
		}
		end := Threshold{Ident: idents[0], LatitudeDeg: latitude, LongitudeDeg: longitude}
		if len(fields) > 3 {
			// Blank where the file publishes none, which is sea level.
			end.ElevationFt, _ = strconv.ParseFloat(strings.TrimSpace(fields[3]), 64)
		}
		out = append(out, end)
	}
	return out
}

// reciprocal is the other end's name: 15L's is 33R.
func reciprocal(ident string) string {
	number, err := strconv.Atoi(ident[:2])
	if err != nil {
		return ""
	}
	side := map[string]string{"L": "R", "R": "L"}
	letter := ident[2:]
	if other, swapped := side[letter]; swapped {
		letter = other
	}
	return fmt.Sprintf("%02d%s", (number+17)%36+1, letter)
}

// coordinate reads ARINC 424's degrees, minutes, seconds and hundredths run
// together behind a hemisphere letter: "N16341718" is 16°34'17.18" north.
func coordinate(value string, degreeDigits int) (float64, bool) {
	value = strings.TrimSpace(value)
	if len(value) != 1+degreeDigits+6 {
		return 0, false
	}
	number, err := strconv.Atoi(value[1:])
	if err != nil || number < 0 {
		return 0, false
	}
	hundredths := number % 10000
	minutes := number / 10000 % 100
	degrees := float64(number/1000000) + float64(minutes)/60 + float64(hundredths)/360000
	switch value[0] {
	case 'N', 'E':
	case 'S', 'W':
		degrees = -degrees
	default:
		return 0, false
	}
	return degrees, math.Abs(degrees) <= 180
}
