package navdata

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The Ground frequencies the FAA publishes for a field, which correct the ones
// the simulator ships (#1848).
//
// apt.dat is not part of a cycle, and a frequency in it can be years old:
// it gives Denver Ground 121.85 and 127.5, and the FAA 121.85 and 121.35. A
// pilot with a current chart is told a frequency that is not on it. Where the
// FAA lists a field's Ground frequencies, those are the field's.
//
// Scenery an operator installed is left as its author wrote it. Only Ground is
// corrected: it is the one service whose every frequency the FAA's file names
// at the field itself.

// faaGroundTSV is written by scripts/fetch-faa-ground.sh.
//
//go:embed faa_ground.tsv
var faaGroundTSV string

// faaGround is the table by airport, read once.
var faaGround = parseGroundTable(faaGroundTSV)

// groundTableHash goes into the dataset's identity, so a new cycle's table
// builds a new dataset.
var groundTableHash = func() string {
	sum := sha256.Sum256([]byte(faaGroundTSV))
	return hex.EncodeToString(sum[:])
}()

// publishedGround is one Ground frequency as the FAA lists it.
type publishedGround struct {
	hz contract.FrequencyHz
	// secondary is a spare the field lists beside its primary frequencies.
	secondary bool
}

// parseGroundTable reads the table: an airport, a frequency in kilohertz, and P
// or S. A line that does not read is left out.
func parseGroundTable(text string) map[string][]publishedGround {
	out := map[string][]publishedGround{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) != 3 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		khz, err := strconv.Atoi(fields[1])
		if err != nil || khz <= 0 {
			continue
		}
		out[fields[0]] = append(out[fields[0]], publishedGround{
			hz: contract.FrequencyHz(khz) * 1000, secondary: fields[2] == "S",
		})
	}
	return out
}

// CorrectGround gives every field the FAA lists its current Ground frequencies,
// and returns how many fields changed.
func CorrectGround(airports map[string]*Airport) int {
	changed := 0
	for icao, airport := range airports {
		if airport.Origin != OriginGlobal {
			continue
		}
		if correctGround(airport, faaGround[icao]) {
			changed++
		}
	}
	return changed
}

// correctGround replaces a field's Ground frequencies with the published ones,
// primaries before secondaries. One the field already has keeps its entry. A
// new one takes the label the field's Ground already goes by, so it is called
// the same on the radio. A frequency the field publishes for another service is
// not made Ground. It reports whether anything changed.
func correctGround(airport *Airport, published []publishedGround) bool {
	if len(published) == 0 {
		return false
	}
	had := map[contract.FrequencyHz]Frequency{}
	order := map[contract.FrequencyHz]int{}
	taken := map[contract.FrequencyHz]bool{}
	label := ""
	for _, frequency := range airport.Frequencies {
		if frequency.Service != ServiceGround {
			taken[frequency.Hz] = true
			continue
		}
		if _, seen := had[frequency.Hz]; !seen {
			had[frequency.Hz], order[frequency.Hz] = frequency, len(had)
		}
		if label == "" {
			label = frequency.Name
		}
	}
	if label == "" {
		label = "GND"
	}
	// Primaries first, and among each kind the ones the field already had, in
	// the order it had them: the first published is the position that is always
	// open, and Atlanta's is not the one that works 10/28.
	ordered := append([]publishedGround{}, published...)
	rank := func(p publishedGround) int {
		score := 0
		if p.secondary {
			score += 2
		}
		if _, kept := had[p.hz]; !kept {
			score++
		}
		return score
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if rank(ordered[i]) != rank(ordered[j]) {
			return rank(ordered[i]) < rank(ordered[j])
		}
		if _, kept := had[ordered[i].hz]; kept {
			return order[ordered[i].hz] < order[ordered[j].hz]
		}
		return ordered[i].hz < ordered[j].hz
	})
	var ground []Frequency
	for _, position := range ordered {
		if taken[position.hz] {
			continue
		}
		frequency, kept := had[position.hz]
		if !kept {
			frequency = Frequency{Service: ServiceGround, Name: label, Hz: position.hz, Code: "faa:GND"}
		}
		ground = append(ground, frequency)
	}
	if len(ground) == 0 || sameGround(ground, airport.Frequencies) {
		return false
	}
	rest := make([]Frequency, 0, len(airport.Frequencies)+len(ground))
	placed := false
	for _, frequency := range airport.Frequencies {
		if frequency.Service != ServiceGround {
			rest = append(rest, frequency)
			continue
		}
		if !placed {
			// Where the field's Ground was, among its other services.
			rest, placed = append(rest, ground...), true
		}
	}
	if !placed {
		rest = append(rest, ground...)
	}
	airport.Frequencies = rest
	return true
}

// sameGround reports the field already publishing exactly these Ground
// frequencies, in this order.
func sameGround(ground []Frequency, all []Frequency) bool {
	i := 0
	for _, frequency := range all {
		if frequency.Service != ServiceGround {
			continue
		}
		if i >= len(ground) || ground[i].Hz != frequency.Hz {
			return false
		}
		i++
	}
	return i == len(ground)
}
