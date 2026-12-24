package routing

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Toronto's three Ground positions, as forRole returns them.
var torontoGround = []contract.StationView{
	{ID: "CYYZ_S_GND", Role: contract.RoleGround, FrequencyHz: 121_900_000},
	{ID: "CYYZ_N_GND", Role: contract.RoleGround, FrequencyHz: 121_650_000},
	{ID: "CYYZ_C_GND", Role: contract.RoleGround, FrequencyHz: 119_100_000},
}

var noon = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

// use is how each channel was used, the same for every window: its busy
// fraction and its transmissions' p95 wait, with how many there were.
type use struct {
	busy  map[contract.FrequencyHz]float64
	waits map[contract.FrequencyHz]waited
}

type waited struct {
	p95   time.Duration
	count int
}

func (u *use) channels() channelUse {
	return channelUse{
		busy: func(channel contract.FrequencyHz, _ time.Duration) (float64, error) { return u.busy[channel], nil },
		wait: func(channel contract.FrequencyHz, _ time.Duration) (time.Duration, int, error) {
			w := u.waits[channel]
			return w.p95, w.count, nil
		},
	}
}

// slow is a channel whose transmissions waited p95 for it, plenty of them.
func slow(p95 time.Duration) waited { return waited{p95: p95, count: 40} }

func openIDs(record Staffed) []string {
	ids := make([]string, 0, len(record.Open))
	for _, position := range record.Open {
		ids = append(ids, position.Station)
	}
	return ids
}

func TestAQuietFieldStaysCombinedOnItsFirstPosition(t *testing.T) {
	next, changed := restaff(torontoGround, Staffed{}, noon, (&use{waits: map[contract.FrequencyHz]waited{121_900_000: slow(3 * time.Second)}}).channels())
	assert.True(t, changed, "an unwritten record is written combined")
	assert.Equal(t, []string{"CYYZ_S_GND"}, openIDs(next))
}

// A position opens on the wait a pilot feels, not on the load: Toronto Ground
// at 54% busy, under the 60% it used to split at, had pilots waiting 17 s at
// p95 (#1103).
func TestALongWaitForTheChannelOpensTheNextPosition(t *testing.T) {
	waits := func(w map[contract.FrequencyHz]waited) channelUse { return (&use{waits: w}).channels() }
	next, changed := restaff(torontoGround, Staffed{}, noon, waits(map[contract.FrequencyHz]waited{121_900_000: slow(17 * time.Second)}))
	require.True(t, changed)
	assert.Equal(t, []string{"CYYZ_S_GND", "CYYZ_N_GND"}, openIDs(next))
	assert.True(t, next.Open[1].Since.Equal(noon))

	// The new position is given its five minutes before another opens.
	later, changed := restaff(torontoGround, next, noon.Add(4*time.Minute),
		waits(map[contract.FrequencyHz]waited{121_900_000: slow(17 * time.Second), 121_650_000: slow(17 * time.Second)}))
	assert.False(t, changed)
	assert.Len(t, later.Open, 2)

	third, changed := restaff(torontoGround, next, noon.Add(5*time.Minute), waits(map[contract.FrequencyHz]waited{121_650_000: slow(12 * time.Second)}))
	require.True(t, changed, "any open channel over the threshold")
	assert.Equal(t, []string{"CYYZ_S_GND", "CYYZ_N_GND", "CYYZ_C_GND"}, openIDs(third))

	// All open, and busy enough to stay so: nothing more to open.
	_, changed = restaff(torontoGround, third, noon.Add(time.Hour), (&use{busy: map[contract.FrequencyHz]float64{121_900_000: 0.5},
		waits: map[contract.FrequencyHz]waited{121_900_000: slow(time.Minute)}}).channels())
	assert.False(t, changed)
}

func TestABusyChannelWhosePilotsWaitLittleStaysCombined(t *testing.T) {
	quick := use{busy: map[contract.FrequencyHz]float64{121_900_000: 0.9},
		waits: map[contract.FrequencyHz]waited{121_900_000: slow(4 * time.Second)}}
	_, changed := restaff(torontoGround, Staffed{Open: []OpenPosition{{Station: "CYYZ_S_GND"}}}, noon, quick.channels())
	assert.False(t, changed, "load alone opens nothing")

	_, changed = restaff(torontoGround, Staffed{Open: []OpenPosition{{Station: "CYYZ_S_GND"}}}, noon,
		(&use{waits: map[contract.FrequencyHz]waited{121_900_000: {p95: 30 * time.Second, count: splitWaits - 1}}}).channels())
	assert.False(t, changed, "too few waits to say: one slow reply on a quiet channel")
}

func TestTheNewestPositionClosesWhenEveryChannelIsQuiet(t *testing.T) {
	split := Staffed{Open: []OpenPosition{{Station: "CYYZ_S_GND"}, {Station: "CYYZ_N_GND", Since: noon}}}
	busy := func(b map[contract.FrequencyHz]float64) channelUse { return (&use{busy: b}).channels() }

	_, changed := restaff(torontoGround, split, noon.Add(9*time.Minute), busy(nil))
	assert.False(t, changed, "open less than ten minutes")

	_, changed = restaff(torontoGround, split, noon.Add(10*time.Minute), busy(map[contract.FrequencyHz]float64{121_650_000: 0.25}))
	assert.False(t, changed, "one channel still at a quarter")

	next, changed := restaff(torontoGround, split, noon.Add(10*time.Minute), busy(map[contract.FrequencyHz]float64{121_900_000: 0.1, 121_650_000: 0.1}))
	require.True(t, changed)
	assert.Equal(t, []string{"CYYZ_S_GND"}, openIDs(next))
}

func TestBetweenTheThresholdsNothingChanges(t *testing.T) {
	split := Staffed{Open: []OpenPosition{{Station: "CYYZ_S_GND"}, {Station: "CYYZ_N_GND", Since: noon}}}
	middling := use{busy: map[contract.FrequencyHz]float64{121_900_000: 0.4, 121_650_000: 0.4},
		waits: map[contract.FrequencyHz]waited{121_900_000: slow(6 * time.Second), 121_650_000: slow(6 * time.Second)}}
	_, changed := restaff(torontoGround, split, noon.Add(time.Hour), middling.channels())
	assert.False(t, changed)
}

func TestALoadThatCannotBeReadChangesNothing(t *testing.T) {
	failing := channelUse{
		busy: func(contract.FrequencyHz, time.Duration) (float64, error) { return 0, errors.New("down") },
		wait: func(contract.FrequencyHz, time.Duration) (time.Duration, int, error) { return 0, 0, errors.New("down") },
	}
	split := Staffed{Open: []OpenPosition{{Station: "CYYZ_S_GND"}, {Station: "CYYZ_N_GND", Since: noon}}}
	next, changed := restaff(torontoGround, split, noon.Add(time.Hour), failing)
	assert.False(t, changed)
	assert.Len(t, next.Open, 2)

	_, changed = restaff(torontoGround, Staffed{Open: []OpenPosition{{Station: "CYYZ_S_GND"}}}, noon, failing)
	assert.False(t, changed, "nor opens one")
}

func TestAPositionTheFieldNoLongerPublishesIsClosed(t *testing.T) {
	stale := Staffed{Open: []OpenPosition{{Station: "CYYZ_S_GND"}, {Station: "CYYZ_GONE", Since: noon}}}
	next, changed := restaff(torontoGround, stale, noon.Add(time.Minute), (&use{}).channels())
	assert.True(t, changed)
	assert.Equal(t, []string{"CYYZ_S_GND"}, openIDs(next))
}

// memoryStaffing is routing.Staffing in memory, with the same revision fence.
type memoryStaffing struct {
	mu      sync.Mutex
	records map[string]Staffed
	fail    bool
}

func (m *memoryStaffing) Staffed(_ context.Context, facility string, role contract.Role) (Staffed, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return Staffed{}, errors.New("unreachable")
	}
	return m.records[facility+"/"+string(role)], nil
}

func (m *memoryStaffing) Replace(_ context.Context, facility string, role contract.Role, revision int64, next Staffed) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := facility + "/" + string(role)
	if m.records[key].Revision != revision {
		return false, nil
	}
	next.Revision = revision + 1
	m.records[key] = next
	return true, nil
}

// fixedLoad is frequency.Load with each channel's p95 wait, plenty of them,
// and nothing busy.
type fixedLoad map[contract.FrequencyHz]time.Duration

func (f fixedLoad) Busy(context.Context, contract.FrequencyHz, frequency.Site, time.Duration, time.Time) (float64, error) {
	return 0, nil
}

func (f fixedLoad) WaitedFor(_ context.Context, channel contract.FrequencyHz, _ frequency.Site, _ time.Duration, _ time.Time) (time.Duration, int, error) {
	return f[channel], 40, nil
}

func staffedDirectory(record *memoryStaffing, load fixedLoad, now *time.Time) *Directory {
	return &Directory{staffing: record, load: load, now: func() time.Time { return *now }}
}

func TestStaffedNamesOnlyTheOpenPositions(t *testing.T) {
	ctx := context.Background()
	now := noon
	record := &memoryStaffing{records: map[string]Staffed{}}
	load := fixedLoad{121_900_000: 2 * time.Second}
	d := staffedDirectory(record, load, &now)

	assert.Equal(t, torontoGround[:1], d.staffed(ctx, "CYYZ", contract.RoleGround, torontoGround), "quiet: combined")

	load[121_900_000] = 15 * time.Second
	now = now.Add(10 * time.Second)
	assert.Len(t, d.staffed(ctx, "CYYZ", contract.RoleGround, torontoGround), 1, "checked once every thirty seconds")

	now = now.Add(staffingCheck)
	open := d.staffed(ctx, "CYYZ", contract.RoleGround, torontoGround)
	assert.Equal(t, torontoGround[:2], open, "split, in published order")
}

func TestStaffingThatCannotBeReadNamesEveryPosition(t *testing.T) {
	now := noon
	d := staffedDirectory(&memoryStaffing{fail: true}, fixedLoad{}, &now)
	assert.Equal(t, torontoGround, d.staffed(context.Background(), "CYYZ", contract.RoleGround, torontoGround))

	assert.Equal(t, torontoGround, (&Directory{}).staffed(context.Background(), "CYYZ", contract.RoleGround, torontoGround),
		"and so does a directory given no staffing at all")
}

// Two consoles checking at once: one writes, the other reads what it wrote.
func TestTheConsoleThatLosesTheRaceNamesTheWinnersRecord(t *testing.T) {
	ctx := context.Background()
	now := noon
	record := &memoryStaffing{records: map[string]Staffed{}}
	// The record moved on after this console read it: a split another
	// console wrote at revision 4.
	record.records["CYYZ/ground"] = Staffed{
		Open:      []OpenPosition{{Station: "CYYZ_S_GND"}, {Station: "CYYZ_N_GND", Since: noon}},
		CheckedAt: noon.Add(-time.Minute), Revision: 4,
	}
	stale := &racingStaffing{memoryStaffing: record, staleOnce: true}
	d := &Directory{staffing: stale, load: fixedLoad{}, now: func() time.Time { return now }}
	open := d.staffed(ctx, "CYYZ", contract.RoleGround, torontoGround)
	assert.Equal(t, torontoGround[:2], open)
}

// racingStaffing hands out a revision that is already gone the first time.
type racingStaffing struct {
	*memoryStaffing
	staleOnce bool
}

func (r *racingStaffing) Staffed(ctx context.Context, facility string, role contract.Role) (Staffed, error) {
	if r.staleOnce {
		r.staleOnce = false
		return Staffed{CheckedAt: noon.Add(-time.Hour), Revision: 3}, nil
	}
	return r.memoryStaffing.Staffed(ctx, facility, role)
}

// torontoField is where Toronto is.
type torontoField struct{}

func (*torontoField) Airport(context.Context, string) (*navdata.Airport, bool, error) {
	return &navdata.Airport{ICAO: "CYYZ", LatitudeDeg: 43.6772, LongitudeDeg: -79.6306}, true, nil
}

// besideAnother is a load where the channel is slow only for another field on
// the same frequency, out of radio range of Toronto.
type besideAnother struct {
	fixedLoad
	other frequency.Site
}

func (b *besideAnother) WaitedFor(_ context.Context, channel contract.FrequencyHz, site frequency.Site, _ time.Duration, _ time.Time) (time.Duration, int, error) {
	if site.Reaches(b.other, channel) {
		return time.Minute, 40, nil
	}
	return 0, 40, nil
}

// A queue on another field's 121.9 opens nothing at Toronto (#1384).
func TestAnotherFieldsQueueDoesNotOpenAPosition(t *testing.T) {
	now := noon
	d := staffedDirectory(&memoryStaffing{records: map[string]Staffed{}}, nil, &now)
	d.fields = &torontoField{}

	d.load = &besideAnother{other: frequency.FieldSite(geo.At(49.1947, -123.1825))}
	assert.Equal(t, torontoGround[:1], d.staffed(t.Context(), "CYYZ", contract.RoleGround, torontoGround), "Vancouver's queue")

	now = now.Add(staffingCheck)
	d.load = &besideAnother{other: frequency.FieldSite(geo.At(43.68, -79.63))}
	assert.Equal(t, torontoGround[:2], d.staffed(t.Context(), "CYYZ", contract.RoleGround, torontoGround), "its own")
}

// unwritable keeps no record.
type unwritable struct{ memoryStaffing }

func (*unwritable) Replace(context.Context, string, contract.Role, int64, Staffed) (bool, error) {
	return false, errors.New("unreachable")
}

// A split nobody else could read of is not one: every position is named, as
// before there was staffing.
func TestStaffingThatCannotBeRecordedNamesEveryPosition(t *testing.T) {
	d := &Directory{staffing: &unwritable{memoryStaffing{records: map[string]Staffed{}}}, load: fixedLoad{},
		now: func() time.Time { return noon }}
	assert.Equal(t, torontoGround, d.staffed(t.Context(), "CYYZ", contract.RoleGround, torontoGround))
}
