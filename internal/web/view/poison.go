package view

import (
	"bytes"
	"encoding/json"
	"hash/fnv"
	"math"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// Poison is a dashboard read made useless while keeping its shape (#1183).
//
// Every value somebody would crawl the board for is wrong, and wrong the same
// way every time it is read, so two reads of one flight agree with each other
// and nothing about the answer says it was altered: a waypoint is moved miles
// off its airway and renamed to a fix that does not exist, a position is
// somewhere else, an altitude, a frequency and a squawk are other numbers. The
// structure, the identifiers a client joins on and the count of everything
// stay as they were.
func Poison(body []byte) []byte {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return body
	}
	out, err := json.Marshal(poisonValue("", value))
	if err != nil {
		return body
	}
	return append(out, '\n')
}

func poisonValue(key string, value any) any {
	switch v := value.(type) {
	case map[string]any:
		for k, child := range v {
			v[k] = poisonValue(k, child)
		}
		return v
	case []any:
		if pair, ok := coordinatePair(v); ok {
			lat, lon := shift(pair[0], pair[1])
			return []any{json.Number(format(lat)), json.Number(format(lon))}
		}
		for i, child := range v {
			v[i] = poisonValue(key, child)
		}
		return v
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return v
		}
		return json.Number(format(poisonNumber(key, f)))
	case string:
		return poisonString(key, v)
	default:
		return v
	}
}

// coordinatePair is a [latitude, longitude] pair, the form an outline or a
// path is drawn from.
func coordinatePair(v []any) ([2]float64, bool) {
	if len(v) != 2 {
		return [2]float64{}, false
	}
	var out [2]float64
	for i, element := range v {
		number, ok := element.(json.Number)
		if !ok {
			return out, false
		}
		f, err := number.Float64()
		if err != nil {
			return out, false
		}
		out[i] = f
	}
	return out, math.Abs(out[0]) <= 90 && math.Abs(out[1]) <= 180
}

// shift moves a position between four and twenty miles, the direction and
// distance decided by the position itself.
func shift(lat, lon float64) (float64, float64) {
	h := seed(format(lat) + "," + format(lon))
	bearing := float64(h%360) * math.Pi / 180
	nm := 4 + float64((h>>9)%160)/10
	dLat := nm / 60 * math.Cos(bearing)
	dLon := nm / 60 * math.Sin(bearing) / math.Max(math.Cos(lat*math.Pi/180), 0.1)
	return clampLat(lat + dLat), wrapLon(lon + dLon)
}

func poisonNumber(key string, f float64) float64 {
	k := strings.ToLower(key)
	h := seed(k + ":" + format(f))
	switch {
	case strings.Contains(k, "lat"):
		return clampLat(f + signed(h)*(0.07+float64(h%25)/100))
	case strings.Contains(k, "lon"):
		return wrapLon(f + signed(h>>1)*(0.07+float64((h>>3)%25)/100))
	case strings.Contains(k, "alt") || strings.HasSuffix(k, "_ft") || strings.Contains(k, "level"):
		return math.Max(0, math.Round(f+signed(h)*float64(1000+(h%40)*100)))
	case strings.Contains(k, "frequency") || strings.HasSuffix(k, "_hz"):
		return f + signed(h)*float64(25000*(1+h%40))
	case strings.Contains(k, "squawk") || strings.Contains(k, "code"):
		return float64(int(h%8)*1000 + int((h>>3)%8)*100 + int((h>>6)%8)*10 + int((h>>9)%8))
	case k == "tracks":
		// How many there are, not which way one is going.
		return f
	case strings.Contains(k, "heading") || strings.Contains(k, "track") || strings.Contains(k, "course") ||
		strings.Contains(k, "bearing") || k == "hdg" || k == "trk" || k == "true_deg" || k == "truedeg":
		return math.Mod(f+float64(40+h%280), 360)
	case strings.Contains(k, "speed") || strings.HasSuffix(k, "_kts"):
		return math.Max(0, math.Round(f*(0.6+float64(h%80)/100)))
	}
	return f
}

// poisonString renames what a route is made of: fixes, procedures, airways
// and runways become names nothing publishes, and an airport another field.
// Identifiers a client joins records on (flight IDs, station IDs) and prose
// are left alone.
func poisonString(key, s string) string {
	k := strings.ToLower(key)
	switch {
	case s == "":
		return s
	case k == "squawk":
		return scrambleSquawk(s)
	case k == "fix" || k == "next" || k == "toward" || k == "transition" || k == "ident" || k == "waypoint" || k == "fixes" || k == "via" ||
		strings.Contains(k, "procedure") || k == "sid" || k == "star" || k == "airway" || k == "approach":
		return scramble(s)
	case k == "route" || k == "filed_route" || k == "cleared_route":
		words := strings.Fields(s)
		for i, word := range words {
			if word != "DCT" {
				words[i] = scramble(word)
			}
		}
		return strings.Join(words, " ")
	case k == "runway" || strings.HasSuffix(k, "_runway"):
		return scrambleDigits(s)
	case k == "origin" || k == "destination" || k == "airport" || k == "alternate":
		return scramble(s)
	}
	return s
}

// scramble turns a name into another of the same shape: letters to letters
// and digits to digits, the same input to the same output.
func scramble(s string) string {
	h := seed(s)
	out := []byte(s)
	for i, c := range out {
		step := byte(1 + (h>>(uint(i)%24))%23)
		switch {
		case c >= 'A' && c <= 'Z':
			out[i] = 'A' + (c-'A'+step)%26
		case c >= 'a' && c <= 'z':
			out[i] = 'a' + (c-'a'+step)%26
		case c >= '0' && c <= '9':
			out[i] = '0' + (c-'0'+step)%10
		}
	}
	return string(out)
}

// scrambleSquawk is another transponder code, which has no 8 or 9 in it.
func scrambleSquawk(s string) string {
	h := seed(s)
	out := []byte(s)
	for i, c := range out {
		if c >= '0' && c <= '7' {
			out[i] = '0' + (c-'0'+byte(1+(h>>(uint(i)*3))%7))%8
		}
	}
	return string(out)
}

func scrambleDigits(s string) string {
	h := seed(s)
	out := []byte(s)
	for i, c := range out {
		if c >= '0' && c <= '9' {
			out[i] = '0' + (c-'0'+byte(1+(h>>(uint(i)*3))%9))%10
		}
	}
	return string(out)
}

func seed(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("zoal-atc dashboard:" + s))
	return h.Sum64()
}

func signed(h uint64) float64 {
	if h&1 == 0 {
		return -1
	}
	return 1
}

func clampLat(lat float64) float64 { return math.Max(-89.9, math.Min(89.9, lat)) }

func wrapLon(lon float64) float64 {
	for lon > 180 {
		lon -= 360
	}
	for lon < -180 {
		lon += 360
	}
	return lon
}

func format(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// PoisonWriter is a response poisoned on its way out. A JSON answer is held
// until the handler returns and poisoned whole; an event stream is poisoned
// one event at a time, each data line as it is completed, so the stream still
// streams. Whether it is a stream is read from the Content-Type when the
// first byte is written, which every view sets before it writes.
type PoisonWriter struct {
	gin.ResponseWriter
	buffer    bytes.Buffer
	streaming bool
	decided   bool
}

// NewPoisonWriter poisons whatever is written through it to w.
func NewPoisonWriter(w gin.ResponseWriter) *PoisonWriter { return &PoisonWriter{ResponseWriter: w} }

func (p *PoisonWriter) decide() {
	if p.decided {
		return
	}
	p.decided = true
	p.streaming = strings.HasPrefix(p.Header().Get("Content-Type"), "text/event-stream")
	p.Header().Del("Content-Length")
}

func (p *PoisonWriter) Write(b []byte) (int, error) {
	p.decide()
	p.buffer.Write(b)
	if p.streaming {
		if err := p.drainEvents(); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

func (p *PoisonWriter) WriteString(s string) (int, error) { return p.Write([]byte(s)) }

// drainEvents writes every complete event in the buffer, poisoned.
func (p *PoisonWriter) drainEvents() error {
	for {
		data := p.buffer.Bytes()
		end := bytes.Index(data, []byte("\n\n"))
		if end < 0 {
			return nil
		}
		event := string(data[:end+2])
		p.buffer.Next(end + 2)
		if _, err := p.ResponseWriter.Write([]byte(poisonEvent(event))); err != nil {
			return err
		}
	}
}

func poisonEvent(event string) string {
	lines := strings.Split(event, "\n")
	for i, line := range lines {
		if payload, ok := strings.CutPrefix(line, "data: "); ok {
			lines[i] = "data: " + strings.TrimSuffix(string(Poison([]byte(payload))), "\n")
		}
	}
	return strings.Join(lines, "\n")
}

// Finish writes what a JSON answer held back. It is called once the handler
// has returned.
func (p *PoisonWriter) Finish() {
	p.decide()
	if p.streaming {
		_, _ = p.ResponseWriter.Write(p.buffer.Bytes())
		return
	}
	body := p.buffer.Bytes()
	if strings.Contains(p.Header().Get("Content-Type"), "json") {
		body = Poison(body)
	}
	_, _ = p.ResponseWriter.Write(body)
}
