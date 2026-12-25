package build

import "sort"

// Where one flight ends and the next begins, in a day of one aircraft.
const (
	nearNM   = 5.0
	lowAGLFt = 1500.0
	// maxFlightS is longer than any airliner flies.
	maxFlightS = 18 * 3600
	// gapS is a hole in coverage no flight is read across.
	gapS = 1800
	// Without the ground flag, this low and this slow at a field is on it.
	groundAGLFt = 300.0
	groundGSKts = 80.0
	// turnaroundS unseen between a final and a climb-out at one field is a stay
	// on the ground there.
	turnaroundS = 600
)

// flown is one flight cut out of a trace: from the first sample off the
// ground at origin to the first on it at destination.
type flown struct {
	origin, destination *field
	samples             []sample
}

// stay is an aircraft on the ground at a field, from one sample to another.
type stay struct {
	at       *field
	from, to int
}

// flights is every flight in a trace between two different fields.
func flights(samples []sample, fields *fieldIndex) []flown {
	var out []flown
	for start := 0; start < len(samples); {
		end := start + 1
		for end < len(samples) && samples[end].at-samples[end-1].at <= gapS {
			end++
		}
		out = append(out, unbroken(samples[start:end], fields)...)
		start = end
	}
	return out
}

// unbroken is the flights in a stretch of trace with no hole in it.
func unbroken(samples []sample, fields *fieldIndex) []flown {
	near := make([]*field, len(samples))
	for i := range samples {
		near[i] = fields.at(&samples[i])
	}
	stays := seenStays(samples, near)
	stays = append(stays, unseenStays(samples, near, stays, fields)...)
	sort.SliceStable(stays, func(i, j int) bool { return stays[i].from < stays[j].from })

	var out []flown
	for i := 1; i < len(stays); i++ {
		left, reached := stays[i-1], stays[i]
		if left.at == reached.at || left.to+1 > reached.from {
			continue
		}
		flight := samples[left.to+1 : reached.from+1]
		if flight[len(flight)-1].at-flight[0].at > maxFlightS {
			continue
		}
		airborne := false
		for k := range flight[:len(flight)-1] {
			s := &flight[k]
			if airborne = s.altFt.ok && s.altFt.v-left.at.elevationFt > lowAGLFt; airborne {
				break
			}
		}
		if airborne {
			out = append(out, flown{origin: left.at, destination: reached.at, samples: flight})
		}
	}
	return out
}

// seenStays is each run of samples on the ground at one field.
func seenStays(samples []sample, near []*field) []stay {
	var out []stay
	for i := range samples {
		s, at := &samples[i], near[i]
		if at == nil || !s.onGround &&
			(!s.altFt.ok || s.altFt.v-at.elevationFt > groundAGLFt || !s.gsKts.ok || s.gsKts.v > groundGSKts) {
			continue
		}
		if last := len(out) - 1; last >= 0 && out[last].at == at && out[last].to == i-1 {
			out[last].to = i
			continue
		}
		out = append(out, stay{at, i, i})
	}
	return out
}

// unseenStays is the stays no receiver saw, which at Rome Fiumicino or Milan
// Malpensa is all of them. Coverage there ends a few hundred feet up, so a
// stay shows only as its edges: a trace that ends low on final, one that
// begins low and climbing, or both with the turnaround as a hole between. An
// aircraft seen flying on is passing over, not landing.
func unseenStays(samples []sample, near []*field, stays []stay, fields *fieldIndex) []stay {
	if len(samples) < 2 {
		return nil
	}
	seen := map[int]bool{}
	for _, s := range stays {
		seen[s.from], seen[s.to] = true, true
	}
	landed := func(i int) *field {
		if s := &samples[i]; !seen[i] && !s.onGround && s.vsFPM.v < 0 {
			return fields.onFinal(s)
		}
		return nil
	}
	departed := func(i int) *field {
		if s := &samples[i]; !seen[i] && !s.onGround && s.vsFPM.v > 0 {
			return near[i]
		}
		return nil
	}
	var out []stay
	if at := departed(0); at != nil {
		out = append(out, stay{at, 0, 0})
	}
	for i := 1; i < len(samples); i++ {
		if samples[i].at-samples[i-1].at < turnaroundS {
			continue
		}
		if at := landed(i - 1); at != nil && departed(i) == at {
			out = append(out, stay{at, i - 1, i})
		}
	}
	last := len(samples) - 1
	if at := landed(last); at != nil {
		out = append(out, stay{at, last, last})
	}
	return out
}
