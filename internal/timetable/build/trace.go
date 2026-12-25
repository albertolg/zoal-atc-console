package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/klauspost/compress/gzip"
)

// value is a number a trace may not have.
type value struct {
	v  float64
	ok bool
}

// sample is one row of a trace: where an aircraft was, and what it said.
type sample struct {
	// at is seconds after the trace's own start until the trace is read, and
	// Unix seconds from then on.
	at       float64
	lat, lon float64
	// located is false for a row with no position, which is dropped.
	located  bool
	onGround bool
	altFt    value
	gsKts    value
	trackDeg value
	vsFPM    value
	// selectedFt is the altitude set on the autopilot (nav_altitude_mcp).
	selectedFt value
	callsign   string
}

// trace is one aircraft's day, as readsb writes it.
type trace struct {
	Hex          string   `json:"icao"`
	Registration string   `json:"r"`
	Type         string   `json:"t"`
	Start        float64  `json:"timestamp"`
	Samples      []sample `json:"trace"`
}

var errRow = errors.New("not a trace row")

// UnmarshalJSON reads one row of a trace:
//
//	[seconds, lat, lon, altitude or "ground", speed, track, flags, vertical rate, {aircraft} or null, ...]
//
// The first eight hold no comma, so they are cut rather than decoded: a day is
// a hundred million rows.
func (s *sample) UnmarshalJSON(row []byte) error {
	rest, ok := bytes.CutPrefix(bytes.TrimSpace(row), []byte("["))
	if !ok {
		return errRow
	}
	rest = bytes.TrimSuffix(rest, []byte("]"))
	var fields [8][]byte
	for i := range fields {
		var found bool
		fields[i], rest, found = bytes.Cut(rest, []byte(","))
		if !found && i < len(fields)-1 {
			*s = sample{} // too short to be a position: dropped, as one with none is
			return nil
		}
	}
	at, lat, lon := numeric(fields[0]), numeric(fields[1]), numeric(fields[2])
	*s = sample{at: at.v, lat: lat.v, lon: lon.v, located: at.ok && lat.ok && lon.ok,
		gsKts: numeric(fields[4]), trackDeg: numeric(fields[5]), vsFPM: numeric(fields[7])}
	if s.onGround = string(bytes.TrimSpace(fields[3])) == `"ground"`; !s.onGround {
		s.altFt = numeric(fields[3])
	}
	if rest = bytes.TrimSpace(rest); len(rest) == 0 || rest[0] != '{' {
		return nil
	}
	var said struct {
		Flight   string   `json:"flight"`
		Selected *float64 `json:"nav_altitude_mcp"`
	}
	if err := json.NewDecoder(bytes.NewReader(rest)).Decode(&said); err != nil {
		return err
	}
	if callsign := strings.TrimSpace(said.Flight); strings.Trim(callsign, "0@") != "" {
		// All zeros is a transponder nobody has given a callsign.
		s.callsign = callsign
	}
	if said.Selected != nil {
		s.selectedFt = value{*said.Selected, true}
	}
	return nil
}

func numeric(field []byte) value {
	v, err := strconv.ParseFloat(string(bytes.TrimSpace(field)), 64)
	return value{v, err == nil}
}

// isTrace is whether an archive entry is one aircraft's day.
func isTrace(name string) bool {
	return strings.Contains(name, "/trace_full_") || strings.HasPrefix(name, "traces/")
}

// readTrace decodes one aircraft's day, gzipped or not, with every row's time
// absolute and its callsign and selected altitude the last ones heard.
func readTrace(packed []byte) (*trace, error) {
	if bytes.HasPrefix(packed, []byte{0x1f, 0x8b}) {
		unpacking, err := gzip.NewReader(bytes.NewReader(packed))
		if err != nil {
			return nil, err
		}
		if packed, err = io.ReadAll(unpacking); err != nil {
			return nil, err
		}
	}
	var t trace
	if err := json.Unmarshal(packed, &t); err != nil {
		return nil, err
	}
	kept, callsign, selected := t.Samples[:0], "", value{}
	for _, s := range t.Samples {
		if !s.located {
			continue
		}
		s.at += t.Start
		if s.callsign == "" {
			s.callsign = callsign
		}
		if !s.selectedFt.ok {
			s.selectedFt = selected
		}
		callsign, selected = s.callsign, s.selectedFt
		kept = append(kept, s)
	}
	t.Samples = kept
	return &t, nil
}
