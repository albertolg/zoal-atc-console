package redis_test

import (
	"context"
	"strings"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// isolatedClient is one connection in a namespace of its own, for a test that
// looks at what a store left behind as well as at what it answers.
func isolatedClient(t *testing.T) *redisstore.Client {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func judgedCompletion() contract.ModelResponse {
	return contract.ModelResponse{
		RequestID: "request-1", Task: contract.ModelTaskJudge, Text: `{"intent":"radio_check"}`,
		Provider: "ollama", Model: "one", PromptSHA256: strings.Repeat("a", 64), CompletedAt: time.Now(),
	}
}

// An outage must never look like an answer. Controllers act on "no strip", "no
// conflict", "nobody owes this a hearing" and "not claimed", so a store that
// cannot reach Redis has to return an error and nothing else.
func TestAnOutageIsNeverReadAsAnAnswer(t *testing.T) {
	const channel = contract.FrequencyHz(121_900_000)
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := isolatedClient(t)
	aircraft, err := redisstore.NewAIAircraftStore(client, time.Minute)
	require.NoError(t, err)
	claims, err := redisstore.NewClaimStore(client, "claim", time.Minute)
	require.NoError(t, err)
	var (
		airtime     = redisstore.NewAirtimeStore(client, 0)
		letters     = redisstore.NewATISStore(client)
		queries     = redisstore.NewAircraftQueryStore(client)
		states      = redisstore.NewControllerStateStore(client)
		timers      = redisstore.NewControllerTimerStore(client)
		talk        = redisstore.NewConversationStore(client, 0)
		throttle    = redisstore.NewDashboardThrottleStore(client)
		plans       = redisstore.NewFlightPlanStore(client, 0)
		marks       = redisstore.NewGuidanceMarkStore(client)
		hearings    = redisstore.NewHearingStore(client)
		levels      = redisstore.NewLevelStore(client)
		fence       = redisstore.NewMenuFenceStore(client)
		completions = redisstore.NewModelCompletionStore(client, 0)
		datasets    = redisstore.NewNavdataStore(client, 0, 0)
		occupancy   = redisstore.NewOccupancyStore(client)
		menus       = redisstore.NewOfferedMenuStore(client)
		intents     = redisstore.NewPlanStore(client)
		sessions    = redisstore.NewRecordingSessionStore(client, 0)
		decisions   = redisstore.NewRunwayDecisionStore(client)
		staffing    = redisstore.NewStaffingStore(client)
		strips      = redisstore.NewStripStore(client)
		pictures    = redisstore.NewSurveillancePictureStore(client, 0)
		reports     = redisstore.NewSurveillanceReportStore(client)
		cockpits    = redisstore.NewTrafficStore(client)
		sent        = redisstore.NewTrafficLedgerStore(client)
		trails      = redisstore.NewTrailStore(client, 0)
		ledger      = redisstore.NewTransmissionLedgerStore(client, 0)
		voices      = redisstore.NewVoiceStore(client)
		weather     = redisstore.NewWeatherStore(client, 0)
		zones       = redisstore.NewZoneStore(client)
		consoles    = redisstore.NewFleetConsoleStore(client)
	)
	ref := atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround}
	menu := atcruntime.MenuEvent{FlightID: "flight-1", Role: contract.RoleGround, At: now}
	chunk := navdata.ChunkRef{Kind: navdata.KindAirports, Key: "CYOW"}
	require.NoError(t, client.Close())

	for name, ask := range map[string]func(context.Context) (any, error){
		"save an aircraft":     func(ctx context.Context) (any, error) { return aircraft.Save(ctx, "ai-1", 1, nil, nil, now) },
		"drop an aircraft":     func(ctx context.Context) (any, error) { return nil, aircraft.Drop(ctx, "ai-1", 1) },
		"is an aircraft kept":  func(ctx context.Context) (any, error) { return aircraft.Kept(ctx, "ai-1") },
		"load the fleet":       func(ctx context.Context) (any, error) { return aircraft.Load(ctx) },
		"request of the fleet": func(ctx context.Context) (any, error) { return nil, aircraft.Request(ctx, []byte("{}")) },
		"list the fleet":       func(ctx context.Context) (any, error) { return aircraft.Listed(ctx) },
		"fleet requests":       func(ctx context.Context) (any, error) { return aircraft.Requests(ctx, 8) },
		"take a fleet request": func(ctx context.Context) (any, error) { return aircraft.TakeRequest(ctx, []byte("{}")) },
		"fleet consoles":       func(ctx context.Context) (any, error) { return consoles.Exchange(ctx, "console-a", nil) },
		"forget a console":     func(ctx context.Context) (any, error) { return nil, consoles.Remove(ctx, "console-a") },
		"claim":                func(ctx context.Context) (any, error) { return claims.Claim(ctx, "one", "console-a") },
		"unclaim":              func(ctx context.Context) (any, error) { return nil, claims.Unclaim(ctx, "one") },
		"wait in line":         func(ctx context.Context) (any, error) { return nil, airtime.Wait(ctx, queued("tx-1", 0, now)) },
		"stations with a line": func(ctx context.Context) (any, error) {
			return airtime.Lined(ctx)
		},
		"claim a microphone": func(ctx context.Context) (any, error) {
			return airtime.Claim(ctx, "CYOW_GND", "console-a", time.Minute)
		},
		"next transmission": func(ctx context.Context) (any, error) {
			waiting, found, err := airtime.Next(ctx, "CYOW_GND", "console-a")
			assert.False(t, found)
			return waiting, err
		},
		"settle a transmission": func(ctx context.Context) (any, error) {
			_, settled, err := airtime.Settle(ctx, "CYOW_GND", "console-a", "tx-1",
				transmission.Settlement{Fate: transmission.FateSaid, Stream: "tx", Envelope: queued("tx-1", 0, now).Decided})
			return settled, err
		},
		"publish what was settled": func(ctx context.Context) (any, error) {
			return airtime.Publish(ctx, transmission.Settlement{Fate: transmission.FateSaid, Stream: "tx",
				Envelope: queued("tx-1", 0, now).Decided, At: now})
		},
		"mark spoken": func(ctx context.Context) (any, error) {
			return nil, airtime.Spoken(ctx, "CYOW_GND", "console-a", "tx-1")
		},
		"yield a microphone": func(ctx context.Context) (any, error) { return nil, airtime.Yield(ctx, "CYOW_GND", "console-a") },
		"information letter": func(ctx context.Context) (any, error) { return letters.Letter(ctx, "CYOW", "wind 270") },
		"ask an aircraft": func(ctx context.Context) (any, error) {
			return nil, queries.Asked(ctx, transmission.QueryRecord{FlightID: "flight-1", QueryID: 1})
		},
		"what an aircraft was asked": func(ctx context.Context) (any, error) {
			record, found, err := queries.Answered(ctx, "flight-1", 1)
			assert.False(t, found)
			return record, err
		},
		"positions": func(ctx context.Context) (any, error) { return states.Positions(ctx, "flight-1", contract.RoleTower) },
		"state":     func(ctx context.Context) (any, error) { return states.Load(ctx, ref) },
		"committed turn": func(ctx context.Context) (any, error) {
			turn, found, err := states.LoadTurn(ctx, ref, "event-1")
			assert.False(t, found)
			return turn, err
		},
		"commit": func(ctx context.Context) (any, error) {
			return states.Commit(ctx, atcruntime.CommitRequest{Ref: ref, EventID: "event-1", Body: []byte("{}")})
		},
		"set a timer":    func(ctx context.Context) (any, error) { return nil, timers.Schedule(ctx, timer("flight-1", "t", now)) },
		"cancel a timer": func(ctx context.Context) (any, error) { return nil, timers.Cancel(ctx, timer("flight-1", "t", now)) },
		"clear a timer":  func(ctx context.Context) (any, error) { return nil, timers.Clear(ctx, timer("flight-1", "t", now)) },
		"due timers":     func(ctx context.Context) (any, error) { return timers.Due(ctx, now, 0) },
		"record a line": func(ctx context.Context) (any, error) {
			return nil, talk.Append(ctx, "flight-1", "line-1", conversation.Entry{Kind: "atc", Text: "Roger.", At: now})
		},
		"read the chat":     func(ctx context.Context) (any, error) { return talk.Read(ctx, "flight-1", 0) },
		"clear the chat":    func(ctx context.Context) (any, error) { return nil, talk.Clear(ctx, "flight-1", now) },
		"count an attempt":  func(ctx context.Context) (any, error) { return throttle.Count(ctx, "address", time.Minute) },
		"distinct attempts": func(ctx context.Context) (any, error) { return throttle.Distinct(ctx, "address", "name", time.Minute) },
		"file a plan": func(ctx context.Context) (any, error) {
			return nil, plans.Save(ctx, flightplan.Plan{FlightID: "flight-1", Destination: "CYYZ", FiledAt: now})
		},
		"filed plan": func(ctx context.Context) (any, error) {
			plan, found, err := plans.Get(ctx, "flight-1")
			assert.False(t, found)
			return plan, err
		},
		"is a route new": func(ctx context.Context) (any, error) {
			return marks.Changed(ctx, "flight-1", contract.RoleGround, "CYOW_GND", "route")
		},
		"expect a hearing": func(ctx context.Context) (any, error) {
			return nil, hearings.Expect(ctx, "tx-1", channel, frequency.Site{}, []string{"flight-1"}, time.Minute)
		},
		"heard":             func(ctx context.Context) (any, error) { return nil, hearings.Heard(ctx, "tx-1", "flight-1") },
		"owed":              func(ctx context.Context) (any, error) { return hearings.Owed(ctx, "tx-1") },
		"owed on a channel": func(ctx context.Context) (any, error) { return hearings.OwedOn(ctx, channel, frequency.Site{}) },
		"assign a level": func(ctx context.Context) (any, error) {
			return nil, levels.Assign(ctx, assigned("flight-1", 36000, now))
		},
		"assigned level": func(ctx context.Context) (any, error) {
			level, found, err := levels.Assigned(ctx, "flight-1")
			assert.False(t, found)
			return level, err
		},
		"may a menu go": func(ctx context.Context) (any, error) { return fence.Send(ctx, menu) },
		"keep a menu":   func(ctx context.Context) (any, error) { return nil, menus.KeepMenu(ctx, menu) },
		"offered menu": func(ctx context.Context) (any, error) {
			offered, found, err := menus.OfferedMenu(ctx, "flight-1", contract.RoleGround, "CYOW_GND")
			assert.False(t, found)
			return offered, err
		},
		"completion": func(ctx context.Context) (any, error) {
			completion, found, err := completions.Load(ctx, "fingerprint")
			assert.False(t, found)
			return completion, err
		},
		"save a completion": func(ctx context.Context) (any, error) {
			return completions.SaveIfAbsent(ctx, "fingerprint", judgedCompletion())
		},
		"claim a build":    func(ctx context.Context) (any, error) { return datasets.Lease(ctx, "dataset-a", "console-a") },
		"release a build":  func(ctx context.Context) (any, error) { return nil, datasets.Release(ctx, "dataset-a", "console-a") },
		"store a chunk":    func(ctx context.Context) (any, error) { return nil, datasets.PutChunk(ctx, "dataset-a", chunk, nil) },
		"store a manifest": func(ctx context.Context) (any, error) { return nil, datasets.PutManifest(ctx, navdata.Manifest{}) },
		"chunk": func(ctx context.Context) (any, error) {
			body, found, err := datasets.Chunk(ctx, "dataset-a", chunk)
			assert.False(t, found)
			return body, err
		},
		"manifest": func(ctx context.Context) (any, error) {
			manifest, found, err := datasets.Manifest(ctx, "dataset-a")
			assert.False(t, found)
			return manifest, err
		},
		"activate a dataset": func(ctx context.Context) (any, error) { return datasets.Activate(ctx, "dataset-a") },
		"active dataset": func(ctx context.Context) (any, error) {
			active, found, err := datasets.Active(ctx)
			assert.False(t, found)
			return active, err
		},
		"occupy a channel": func(ctx context.Context) (any, error) {
			return nil, occupancy.Occupy(ctx, channel, frequency.Site{}, "flight-1", now)
		},
		"release a channel": func(ctx context.Context) (any, error) { return nil, occupancy.Release(ctx, channel, "flight-1") },
		"load on a channel": func(ctx context.Context) (any, error) {
			return occupancy.Busy(ctx, channel, frequency.Site{}, time.Minute, now)
		},
		"record a wait": func(ctx context.Context) (any, error) {
			return nil, occupancy.Waited(ctx, channel, frequency.Site{}, "tx-1", now, time.Second)
		},
		"waits on a channel": func(ctx context.Context) (any, error) {
			wait, count, err := occupancy.WaitedFor(ctx, channel, frequency.Site{}, time.Minute, now)
			assert.Zero(t, count)
			return wait, err
		},
		"keep a controller's plan": func(ctx context.Context) (any, error) {
			return nil, intents.Keep(ctx, atcruntime.PlanRecord{FlightID: "flight-1"})
		},
		"controllers' plans": func(ctx context.Context) (any, error) { return intents.Plans(ctx, "flight-1") },
		"session of an event": func(ctx context.Context) (any, error) {
			return sessions.Began(ctx, "flight-1", now)
		},
		"end a session": func(ctx context.Context) (any, error) { return nil, sessions.Ended(ctx, "flight-1", now) },
		"runway decided": func(ctx context.Context) (any, error) {
			decision, revision, found, err := decisions.Decided(ctx, "CYOW")
			assert.False(t, found)
			assert.Zero(t, revision)
			return decision, err
		},
		"decide a runway": func(ctx context.Context) (any, error) {
			return decisions.Decide(ctx, "CYOW", 0, runwayinuse.Decision{})
		},
		"staffing": func(ctx context.Context) (any, error) { return staffing.Staffed(ctx, "CYOW", contract.RoleTower) },
		"replace staffing": func(ctx context.Context) (any, error) {
			return staffing.Replace(ctx, "CYOW", contract.RoleTower, 0, routing.Staffed{})
		},
		"post a strip":     func(ctx context.Context) (any, error) { return strips.Post(ctx, stripFor("clearance-1", now)) },
		"withdraw a strip": func(ctx context.Context) (any, error) { return nil, strips.Withdraw(ctx, "flight-1", "clearance-1") },
		"strip": func(ctx context.Context) (any, error) {
			strip, found, err := strips.Strip(ctx, "flight-1")
			assert.False(t, found)
			return strip, err
		},
		"save a picture": func(ctx context.Context) (any, error) {
			return pictures.SavePicture(ctx, surveillance.Picture{FacilityID: "CYOW", Revision: 1, ObservedAt: now})
		},
		"picture": func(ctx context.Context) (any, error) {
			picture, found, err := pictures.Picture(ctx, "CYOW")
			assert.False(t, found)
			return picture, err
		},
		"every picture": func(ctx context.Context) (any, error) { return pictures.Pictures(ctx) },
		"record a report": func(ctx context.Context) (any, error) {
			revision, recorded, err := reports.Record(ctx, westbound(now, 45, -75, false), time.Minute)
			assert.False(t, recorded)
			return revision, err
		},
		"claim a rebuild": func(ctx context.Context) (any, error) { return reports.Due(ctx, "CYOW", time.Minute) },
		"reporters":       func(ctx context.Context) (any, error) { return reports.Participants(ctx, "CYOW", now, time.Minute) },
		"put traffic": func(ctx context.Context) (any, error) {
			return cockpits.PutParticipant(ctx, traffic.Participant{FlightID: "flight-1", ObservedAt: now})
		},
		"traffic": func(ctx context.Context) (any, error) { return cockpits.Participants(ctx, now, time.Minute) },
		"traffic frame": func(ctx context.Context) (any, error) {
			plan, due, err := sent.Frame(ctx, "flight-1", now, time.Second, nil)
			assert.False(t, due)
			return plan, err
		},
		"relay traffic":  func(ctx context.Context) (any, error) { return sent.Relayed(ctx, []string{"flight-1"}, "flight-2") },
		"is a relay due": func(ctx context.Context) (any, error) { return sent.RelayDue(ctx, "flight-1", now, time.Second) },
		"extend a trail": func(ctx context.Context) (any, error) {
			return nil, trails.Extend(ctx, "flight-1", flight.TrailPoint{At: now, LatitudeDeg: 45, LongitudeDeg: -75})
		},
		"trail":          func(ctx context.Context) (any, error) { return trails.Trail(ctx, "flight-1") },
		"forget a trail": func(ctx context.Context) (any, error) { return nil, trails.Forget(ctx, "flight-1") },
		"record a transmission": func(ctx context.Context) (any, error) {
			return nil, ledger.Queued(ctx, transmission.Record{FlightID: "flight-1", Generation: 1})
		},
		"transmission sent": func(ctx context.Context) (any, error) {
			record, found, err := ledger.Sent(ctx, "flight-1", 1)
			assert.False(t, found)
			return record, err
		},
		"voice":              func(ctx context.Context) (any, error) { return voices.Voice(ctx, "CYOW", "CYOW_GND", []int{1, 2}) },
		"record the weather": func(ctx context.Context) (any, error) { return weather.Record(ctx, observation("CYOW", now, 10)) },
		"weather": func(ctx context.Context) (any, error) {
			observed, found, err := weather.Observed(ctx, "CYOW")
			assert.False(t, found)
			return observed, err
		},
		"reserve a taxi route": func(ctx context.Context) (any, error) {
			return zones.Reserve(ctx, route("flight-1", now.Add(time.Minute), "A1", "A2"))
		},
		"release pavement":     func(ctx context.Context) (any, error) { return nil, zones.Release(ctx, "CYOW", "flight-1", "A1-A2") },
		"release all pavement": func(ctx context.Context) (any, error) { return nil, zones.Release(ctx, "CYOW", "flight-1") },
		"pavement held":        func(ctx context.Context) (any, error) { return zones.Held(ctx, "CYOW", "flight-1") },
	} {
		t.Run(name, func(t *testing.T) {
			answer, err := ask(t.Context())
			require.ErrorIs(t, err, redisgo.ErrClosed)
			if answer != nil {
				assert.Zero(t, answer, "nothing is known, so nothing is answered")
			}
		})
	}

	// Occupancy answers a time either way: with nothing known it is the caller's
	// own now, alongside the error.
	quiet, err := occupancy.QuietFrom(t.Context(), channel, frequency.Site{}, now)
	require.ErrorIs(t, err, redisgo.ErrClosed)
	assert.Equal(t, now, quiet)
}

// A write that does not say whose it is would be filed under a key every other
// such write shares, so it is refused before it reaches Redis.
func TestAWriteThatDoesNotSayWhoseItIsIsRefused(t *testing.T) {
	client := isolatedClient(t)
	now := time.Now()
	aircraft, err := redisstore.NewAIAircraftStore(client, time.Minute)
	require.NoError(t, err)
	claims, err := redisstore.NewClaimStore(client, "claim", time.Minute)
	require.NoError(t, err)

	for name, write := range map[string]func(context.Context) error{
		"an aircraft with no flight": func(ctx context.Context) error {
			_, err := aircraft.Save(ctx, " ", 1, nil, nil, now)
			return err
		},
		"an aircraft under no epoch": func(ctx context.Context) error {
			_, err := aircraft.Save(ctx, "ai-1", 0, nil, nil, now)
			return err
		},
		"a claim on nothing": func(ctx context.Context) error {
			_, err := claims.Claim(ctx, " ", "console-a")
			return err
		},
		"a letter for no field": func(ctx context.Context) error {
			_, err := redisstore.NewATISStore(client).Letter(ctx, " ", "wind 270")
			return err
		},
		"a letter for no conditions": func(ctx context.Context) error {
			_, err := redisstore.NewATISStore(client).Letter(ctx, "CYOW", " ")
			return err
		},
		"a menu for nobody": func(ctx context.Context) error {
			return redisstore.NewOfferedMenuStore(client).KeepMenu(ctx, atcruntime.MenuEvent{})
		},
		"a menu sent to nobody": func(ctx context.Context) error {
			_, err := redisstore.NewMenuFenceStore(client).Send(ctx, atcruntime.MenuEvent{})
			return err
		},
		"a controller's plan for nobody": func(ctx context.Context) error {
			return redisstore.NewPlanStore(client).Keep(ctx, atcruntime.PlanRecord{})
		},
		"a session of nobody's": func(ctx context.Context) error {
			return redisstore.NewRecordingSessionStore(client, 0).Ended(ctx, "", now)
		},
		"an event of nobody's": func(ctx context.Context) error {
			_, err := redisstore.NewRecordingSessionStore(client, 0).Began(ctx, "", now)
			return err
		},
		"staffing of no field": func(ctx context.Context) error {
			_, err := redisstore.NewStaffingStore(client).Replace(ctx, " ", contract.RoleTower, 0, routing.Staffed{})
			return err
		},
		"a withdrawal from nobody": func(ctx context.Context) error {
			return redisstore.NewStripStore(client).Withdraw(ctx, " ", "clearance-1")
		},
		"a report from no area": func(ctx context.Context) error {
			report := westbound(now, 45, -75, false)
			report.FacilityID = ""
			_, _, err := redisstore.NewSurveillanceReportStore(client).Record(ctx, report, time.Minute)
			return err
		},
		"a picture of nowhere": func(ctx context.Context) error {
			_, err := redisstore.NewSurveillancePictureStore(client, 0).SavePicture(ctx,
				surveillance.Picture{Revision: 1, ObservedAt: now})
			return err
		},
		"a trail point with no time": func(ctx context.Context) error {
			return redisstore.NewTrailStore(client, 0).Extend(ctx, "flight-1", flight.TrailPoint{LatitudeDeg: 45})
		},
		"a transmission with no generation": func(ctx context.Context) error {
			return redisstore.NewTransmissionLedgerStore(client, 0).Queued(ctx, transmission.Record{FlightID: "flight-1"})
		},
		"a voice for no station": func(ctx context.Context) error {
			_, err := redisstore.NewVoiceStore(client).Voice(ctx, "CYOW", " ", []int{1})
			return err
		},
		"a voice from no voices": func(ctx context.Context) error {
			_, err := redisstore.NewVoiceStore(client).Voice(ctx, "CYOW", "CYOW_GND", nil)
			return err
		},
		"weather from no station": func(ctx context.Context) error {
			_, err := redisstore.NewWeatherStore(client, 0).Record(ctx, observation(" ", now, 10))
			return err
		},
		"pavement given back by nobody": func(ctx context.Context) error {
			return redisstore.NewZoneStore(client).Release(ctx, "CYOW", " ")
		},
		"a timer with no deadline": func(ctx context.Context) error {
			return redisstore.NewControllerTimerStore(client).Schedule(ctx, activation.Timer{
				Role: contract.RoleGround, FlightID: "flight-1", ID: "t", Kind: "readback",
			})
		},
		"a level for nobody": func(ctx context.Context) error {
			return redisstore.NewLevelStore(client).Assign(ctx, assigned("", 36000, now))
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.Error(t, write(t.Context()))
			keys, err := client.Raw().Keys(t.Context(), client.Key("*")).Result()
			require.NoError(t, err)
			assert.Empty(t, keys, "and nothing of it is kept")
		})
	}

	_, err = redisstore.NewAIAircraftStore(client, 0)
	assert.Error(t, err, "aircraft kept for no time at all")
	_, err = redisstore.NewClaimStore(client, "claim", 0)
	assert.Error(t, err, "a claim that never lapses outlives the console holding it")
}
