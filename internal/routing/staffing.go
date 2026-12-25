package routing

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Which of a role's published positions are open
// (docs/architecture/traffic-flow.md item 4).
//
// A field publishing several positions for a role can split the role, but does
// not always. When it is quiet one controller works every sector on the first
// published frequency; when that frequency is busy the next position opens. The
// record of which are open is shared by every console, because the frequency a
// pilot is told has to be the same wherever it is asked.
//
// It changes which frequency a controller names and nothing else. Routing still
// sends a call to the role by whatever published frequency it was made on, so
// an aircraft working a position that closes keeps talking to it. Only the next
// aircraft named into the sector hears the change.

// Staffed is which positions are open at one field for one role.
type Staffed struct {
	// Open is in the order the positions were opened. The first published is
	// always open and always first; the record starts combined there.
	Open []OpenPosition `json:"open"`
	// CheckedAt is when the load was last read for it, so consoles asking
	// often read it once a check interval between them.
	CheckedAt time.Time `json:"checkedAt"`
	// Revision fences a replacement: a console that read an older record
	// cannot overwrite a newer one.
	Revision int64 `json:"-"`
}

// OpenPosition is a published position somebody is working, and since when.
type OpenPosition struct {
	Station string    `json:"station"`
	Since   time.Time `json:"since"`
}

// Staffing is the shared record. A record nobody has written is the zero
// Staffed at revision 0: combined on the first published position.
type Staffing interface {
	Staffed(ctx context.Context, facility string, role contract.Role) (Staffed, error)
	// Replace writes next if the record is still at revision; false when
	// another console replaced it first.
	Replace(ctx context.Context, facility string, role contract.Role, revision int64, next Staffed) (bool, error)
}

// When a position opens and closes.
const (
	// A position opens when transmissions on an open channel waited more than
	// splitWait for it at the 95th percentile over the last splitWindow, with
	// at least splitWaits of them, and the newest open position has been open
	// that long, so it is given a chance to take the load before another opens.
	// It is the wait and not the load because the wait is what a pilot feels,
	// and a channel can keep pilots waiting well below full load. splitWaits
	// keeps one slow reply on a quiet channel from opening a position.
	splitWait   = 10 * time.Second
	splitWaits  = 10
	splitWindow = 5 * time.Minute
	// The newest position closes when every open channel was held less than
	// combineBusy of the last combineWindow, and it has been open that long.
	combineBusy   = 0.20
	combineWindow = 10 * time.Minute
	// staffingCheck is how often the load is read for one field and role.
	staffingCheck = 30 * time.Second
)

// channelUse is how one channel was used over a window, as staffing reads it:
// the busy fraction, and the 95th-percentile wait with how many waits there
// were.
type channelUse struct {
	busy func(contract.FrequencyHz, time.Duration) (float64, error)
	wait func(contract.FrequencyHz, time.Duration) (time.Duration, int, error)
}

// restaff is the decision: at most one position opened or closed per check.
// published is the role's positions, one per distinct frequency, in published
// order; use reads a channel's load and waits over a window. A load or a wait
// that cannot be read changes nothing.
func restaff(published []contract.StationView, record Staffed, now time.Time, use channelUse) (Staffed, bool) {
	if len(published) == 0 {
		return record, false
	}
	byID := map[string]contract.StationView{}
	for _, station := range published {
		byID[station.ID] = station
	}
	// The first published is always open and always first; anything the
	// field no longer publishes is closed.
	open := []OpenPosition{{Station: published[0].ID}}
	normalised := len(record.Open) == 0 || record.Open[0].Station != published[0].ID
	for i, position := range record.Open {
		if position.Station == published[0].ID {
			open[0].Since = position.Since
			if i != 0 {
				normalised = true
			}
			continue
		}
		if _, ok := byID[position.Station]; !ok {
			normalised = true
			continue
		}
		open = append(open, position)
	}
	next := Staffed{Open: open, CheckedAt: record.CheckedAt, Revision: record.Revision}
	newest := open[len(open)-1]

	loads := func(window time.Duration) ([]float64, bool) {
		out := make([]float64, 0, len(open))
		for _, position := range open {
			fraction, err := use.busy(byID[position.Station].FrequencyHz, window)
			if err != nil {
				return nil, false
			}
			out = append(out, fraction)
		}
		return out, true
	}
	// slowest is the longest 95th-percentile wait among the open channels
	// that carried enough transmissions to say.
	slowest := func(window time.Duration) (time.Duration, bool) {
		var longest time.Duration
		for _, position := range open {
			p95, count, err := use.wait(byID[position.Station].FrequencyHz, window)
			if err != nil {
				return 0, false
			}
			if count >= splitWaits && p95 > longest {
				longest = p95
			}
		}
		return longest, true
	}

	if len(open) < len(published) && (len(open) == 1 || now.Sub(newest.Since) >= splitWindow) {
		if wait, ok := slowest(splitWindow); ok && wait > splitWait {
			for _, station := range published {
				if !isOpen(open, station.ID) {
					next.Open = append(next.Open, OpenPosition{Station: station.ID, Since: now})
					return next, true
				}
			}
		}
	}
	if len(open) > 1 && now.Sub(newest.Since) >= combineWindow {
		if fractions, ok := loads(combineWindow); ok && maxOf(fractions) < combineBusy {
			next.Open = open[:len(open)-1]
			return next, true
		}
	}
	return next, normalised
}

func isOpen(open []OpenPosition, station string) bool {
	for _, position := range open {
		if position.Station == station {
			return true
		}
	}
	return false
}

func maxOf(values []float64) float64 {
	highest := 0.0
	for _, value := range values {
		if value > highest {
			highest = value
		}
	}
	return highest
}

// staffed is the role's open positions among candidates, in published order.
// The record is checked against the load at most once a staffingCheck, by
// whichever console asks first. A record that cannot be read leaves every
// position open.
func (d *Directory) staffed(ctx context.Context, facility string, role contract.Role,
	candidates []contract.StationView) []contract.StationView {
	if d.staffing == nil || d.load == nil || len(candidates) < 2 {
		return candidates
	}
	record, err := d.staffing.Staffed(ctx, facility, role)
	if err != nil {
		return candidates
	}
	now := d.clock()
	if now.Sub(record.CheckedAt) >= staffingCheck {
		site := d.fieldSite(ctx, facility)
		var read []string
		next, _ := restaff(candidates, record, now, channelUse{
			busy: func(channel contract.FrequencyHz, window time.Duration) (float64, error) {
				fraction, err := d.load.Busy(ctx, channel, site, window, now)
				if err == nil {
					read = append(read, fmt.Sprintf("%d/%s=%.2f", channel, window, fraction))
				}
				return fraction, err
			},
			wait: func(channel contract.FrequencyHz, window time.Duration) (time.Duration, int, error) {
				p95, count, err := d.load.WaitedFor(ctx, channel, site, window, now)
				if err == nil {
					read = append(read, fmt.Sprintf("%d/%s:p95=%s,n=%d", channel, window, p95.Round(100*time.Millisecond), count))
				}
				return p95, count, err
			},
		})
		next.CheckedAt = now
		replaced, err := d.staffing.Replace(ctx, facility, role, record.Revision, next)
		switch {
		case err != nil:
			return candidates
		case replaced:
			if before, after := openStations(record.Open, candidates[0].ID), openStations(next.Open, candidates[0].ID); before != after {
				// The one place a staffing change is visible outside Redis:
				// what opened or closed, and the waits and load it was read
				// from.
				slog.Default().Info("staffing changed", "facility", facility, "role", string(role),
					"open_before", before, "open", after, "positions", len(candidates), "busy", strings.Join(read, " "))
			}
			record = next
		default:
			// Another console checked first: its record is the answer.
			if record, err = d.staffing.Staffed(ctx, facility, role); err != nil {
				return candidates
			}
		}
	}
	open := make([]contract.StationView, 0, len(candidates))
	for i, station := range candidates {
		if i == 0 || isOpen(record.Open, station.ID) {
			open = append(open, station)
		}
	}
	return open
}

// quietest is the open position whose channel was held least over the last
// splitWindow, the first published of equals or where a load cannot be read. A
// position opened to take some of the talking takes none unless aircraft are
// named to it. O'Hare publishes four Tower positions as "TWR", and Los Angeles
// numbers its Approach positions ("SOCAL APP 1") and hands arrivals to them too
// far out to ask about: with every one open, all were still named to the first.
func (d *Directory) quietest(ctx context.Context, airport navdata.Airport, open []contract.StationView) contract.StationView {
	site, now := frequency.FieldSite(geo.At(airport.LatitudeDeg, airport.LongitudeDeg)), d.clock()
	best, least := open[0], 0.0
	for i, station := range open {
		busy, err := d.load.Busy(ctx, station.FrequencyHz, site, splitWindow, now)
		if err != nil {
			return open[0]
		}
		if i == 0 || busy < least {
			best, least = station, busy
		}
	}
	return best
}

// fieldSite is where a field's channels are used, so traffic on the same
// frequency at another field does not open its positions. A field that cannot
// be read is a place not known, in range of everywhere.
func (d *Directory) fieldSite(ctx context.Context, facility string) frequency.Site {
	if d.fields == nil {
		return frequency.Site{}
	}
	airport, found, err := d.fields.Airport(ctx, facility)
	if err != nil || !found || airport == nil {
		return frequency.Site{}
	}
	return frequency.FieldSite(geo.At(airport.LatitudeDeg, airport.LongitudeDeg))
}

// openStations is the open positions as one comparable string, in order. A
// record nobody has written is combined on the first published position,
// which restaff writes down without anything having changed.
func openStations(open []OpenPosition, first string) string {
	if len(open) == 0 {
		return first
	}
	ids := make([]string, 0, len(open))
	for _, position := range open {
		ids = append(ids, position.Station)
	}
	return strings.Join(ids, ",")
}
