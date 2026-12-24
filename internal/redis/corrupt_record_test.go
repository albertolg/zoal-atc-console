package redis_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
)

func hashedKey(of string) string {
	sum := sha256.Sum256([]byte(of))
	return hex.EncodeToString(sum[:])
}

// A record that is there and cannot be read is not a record that is not there.
// A controller told "no clearance" or "no level assigned" issues another one.
func TestARecordThatCannotBeReadIsAnErrorAndNotAnAbsence(t *testing.T) {
	const torn = `{"flight_id":`
	ref := atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround}
	stateKey := []string{"controller", "{ground:flight-1}", "state"}
	type read func(context.Context, *redisstore.Client) (bool, error)

	for name, test := range map[string]struct {
		key    []string
		value  string
		fields map[string]any
		read   read
	}{
		"a filed plan": {key: []string{"flight-plan", "flight-1"}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewFlightPlanStore(c, 0).Get(ctx, "flight-1")
				return found, err
			}},
		"a clearance strip": {key: []string{"clearance-strip", "flight-1"}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewStripStore(c).Strip(ctx, "flight-1")
				return found, err
			}},
		"an assigned level": {key: []string{"level", "flight-1"}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewLevelStore(c).Assigned(ctx, "flight-1")
				return found, err
			}},
		"an observation": {key: []string{"weather", "observation", "CYOW"}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewWeatherStore(c, 0).Observed(ctx, "CYOW")
				return found, err
			}},
		"a transmission sent": {key: []string{"transmission-sent", "flight-1", "7"}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewTransmissionLedgerStore(c, 0).Sent(ctx, "flight-1", 7)
				return found, err
			}},
		"a question asked": {key: []string{"aircraft-query", "flight-1", "7"}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewAircraftQueryStore(c).Answered(ctx, "flight-1", 7)
				return found, err
			}},
		"a dataset's manifest": {key: []string{"navdata", "manifest", "dataset-a"}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewNavdataStore(c, 0, 0).Manifest(ctx, "dataset-a")
				return found, err
			}},
		"a completion": {key: []string{"model", "completion", hashedKey("fingerprint")}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewModelCompletionStore(c, 0).Load(ctx, "fingerprint")
				return found, err
			}},
		"a completion that says nothing": {key: []string{"model", "completion", hashedKey("fingerprint")}, value: `{}`,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewModelCompletionStore(c, 0).Load(ctx, "fingerprint")
				return found, err
			}},
		"one area's picture": {key: []string{"surveillance", "picture", hashedKey("CYOW")}, value: torn,
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewSurveillancePictureStore(c, 0).Picture(ctx, "CYOW")
				return found, err
			}},
		"the first event of a flight": {key: []string{"recording-first", "flight-1"}, value: "yesterday",
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, err := redisstore.NewRecordingSessionStore(c, 0).Began(ctx, "flight-1", time.Now())
				return false, err
			}},
		"who is staffing": {key: []string{"staffing", "CYOW", "tower"}, fields: map[string]any{"rev": "1", "body": torn},
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, err := redisstore.NewStaffingStore(c).Staffed(ctx, "CYOW", contract.RoleTower)
				return false, err
			}},
		"the revision of who is staffing": {key: []string{"staffing", "CYOW", "tower"}, fields: map[string]any{"rev": "one", "body": "{}"},
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, err := redisstore.NewStaffingStore(c).Staffed(ctx, "CYOW", contract.RoleTower)
				return false, err
			}},
		"the revision of a runway decision": {key: []string{"field", "flow", "CYOW"}, fields: map[string]any{"revision": "one", "decision": "{}"},
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, _, found, err := redisstore.NewRunwayDecisionStore(c).Decided(ctx, "CYOW")
				return found, err
			}},
		"a controller's state": {key: stateKey, fields: map[string]any{"version": "3", "body": torn},
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, err := redisstore.NewControllerStateStore(c).Load(ctx, ref)
				return false, err
			}},
		"the version of a controller's state": {key: stateKey, fields: map[string]any{"version": "three", "body": "{}"},
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, err := redisstore.NewControllerStateStore(c).Load(ctx, ref)
				return false, err
			}},
		"a committed turn": {key: []string{"controller", "{ground:flight-1}", "outbox"}, fields: map[string]any{"event-1": torn},
			read: func(ctx context.Context, c *redisstore.Client) (bool, error) {
				_, found, err := redisstore.NewControllerStateStore(c).LoadTurn(ctx, ref, "event-1")
				return found, err
			}},
	} {
		t.Run(name, func(t *testing.T) {
			client := isolatedClient(t)
			key := client.Key(test.key...)
			if test.fields != nil {
				require.NoError(t, client.Raw().HSet(t.Context(), key, test.fields).Err())
			} else {
				require.NoError(t, client.Raw().Set(t.Context(), key, test.value, time.Minute).Err())
			}
			found, err := test.read(t.Context(), client)
			require.Error(t, err)
			assert.False(t, found)
		})
	}
}

// A runway decision or a menu in a shape this console cannot read is replaced
// by the next one, so it reads as none, at the revision the next one needs.
func TestADecisionNobodyCanReadIsReplacedByTheNext(t *testing.T) {
	client := isolatedClient(t)
	ctx := t.Context()
	decisions := redisstore.NewRunwayDecisionStore(client)
	require.NoError(t, client.Raw().HSet(ctx, client.Key("field", "flow", "CYOW"), "revision", 4, "decision", "{").Err())

	decision, revision, found, err := decisions.Decided(ctx, "cyow")
	require.NoError(t, err)
	assert.False(t, found)
	require.EqualValues(t, 4, revision)
	applied, err := decisions.Decide(ctx, "CYOW", revision, decision)
	require.NoError(t, err)
	assert.True(t, applied)
	_, revision, found, err = decisions.Decided(ctx, "CYOW")
	require.NoError(t, err)
	assert.True(t, found)
	assert.EqualValues(t, 5, revision)

	require.NoError(t, client.Raw().HSet(ctx, client.Key("controller-menu-offered", "flight-1"), "ground|CYOW_GND", "{").Err())
	_, found, err = redisstore.NewOfferedMenuStore(client).OfferedMenu(ctx, "flight-1", contract.RoleGround, "CYOW_GND")
	require.NoError(t, err)
	assert.False(t, found)
}

// Where a view is a list of independent things, one unreadable entry costs
// itself and never the rest: an older console's line must not empty the chat,
// and one bad report must not blind a controller to every other aircraft.
func TestOneUnreadableEntryDoesNotHideTheRest(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)

	t.Run("the chat", func(t *testing.T) {
		client := isolatedClient(t)
		store := redisstore.NewConversationStore(client, 0)
		require.NoError(t, client.Raw().RPush(t.Context(), client.Key("conversation", "flight-1"), "not a line").Err())
		require.NoError(t, store.Append(t.Context(), "flight-1", "line-1",
			conversation.Entry{Kind: conversation.SpeakerATC, Text: "Radar contact.", At: now}))
		entries, err := store.Read(t.Context(), "flight-1", 0)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, "Radar contact.", entries[0].Text)
	})

	t.Run("a trail", func(t *testing.T) {
		client := isolatedClient(t)
		store := redisstore.NewTrailStore(client, 0)
		require.NoError(t, client.Raw().RPush(t.Context(), client.Key("flight-trail", "flight-1"),
			"1,2,3", "noon,45,-75,3000,200,0").Err())
		require.NoError(t, store.Extend(t.Context(), "flight-1",
			flight.TrailPoint{At: now, LatitudeDeg: 45, LongitudeDeg: -75, OnGround: true}))
		points, err := store.Trail(t.Context(), "flight-1")
		require.NoError(t, err)
		assert.Equal(t, []flight.TrailPoint{{At: now, LatitudeDeg: 45, LongitudeDeg: -75, OnGround: true}}, points)
	})

	t.Run("the reporters of an area", func(t *testing.T) {
		client := isolatedClient(t)
		store := redisstore.NewSurveillanceReportStore(client)
		report := westbound(now, 45, -75, false)
		_, _, err := store.Record(t.Context(), report, time.Minute)
		require.NoError(t, err)
		key := client.Key("world-reporters", "{"+hashedKey(report.FacilityID)+"}")
		require.NoError(t, client.Raw().HSet(t.Context(), key, "broken", "{").Err())

		participants, err := store.Participants(t.Context(), report.FacilityID, now, time.Minute)
		require.NoError(t, err)
		require.Len(t, participants, 1)
		assert.Equal(t, "ACA252", participants[0].FlightID)
		left, err := client.Raw().HExists(t.Context(), key, "broken").Result()
		require.NoError(t, err)
		assert.False(t, left, "and it is cleared away so the reporter can write again")
	})

	t.Run("traffic for a cockpit", func(t *testing.T) {
		client := isolatedClient(t)
		store := redisstore.NewTrafficStore(client)
		require.NoError(t, client.Raw().HSet(t.Context(), client.Key("traffic", "participants"), "broken", "{").Err())
		_, err := store.PutParticipant(t.Context(), traffic.Participant{FlightID: "flight-1", ObservedAt: now})
		require.NoError(t, err)
		participants, err := store.Participants(t.Context(), now, time.Minute)
		require.NoError(t, err)
		require.Len(t, participants, 1)
		assert.Equal(t, "flight-1", participants[0].FlightID)
	})

	t.Run("a channel's claims and waits", func(t *testing.T) {
		client := isolatedClient(t)
		store := redisstore.NewOccupancyStore(client)
		const ground = contract.FrequencyHz(121_900_000)
		require.NoError(t, store.Occupy(t.Context(), ground, frequency.Site{}, "flight-1", now.Add(time.Second)))
		require.NoError(t, client.Raw().HSet(t.Context(), client.Key("frequency", "busy", "121900000"), "broken", "soon").Err())
		quiet, err := store.QuietFrom(t.Context(), ground, frequency.Site{}, now)
		require.NoError(t, err)
		assert.True(t, now.Add(time.Second+frequency.Gap).Equal(quiet))

		waits := client.Key("frequency", "wait", "121900000")
		require.NoError(t, store.Waited(t.Context(), ground, frequency.Site{}, "tx-1", now, 2*time.Second))
		for _, member := range []string{"no wait at all", "tx-2|a while"} {
			require.NoError(t, client.Raw().ZAdd(t.Context(), waits, scoredAt(now, member)).Err())
		}
		wait, count, err := store.WaitedFor(t.Context(), ground, frequency.Site{}, time.Minute, now)
		require.NoError(t, err)
		assert.Equal(t, 1, count)
		assert.Equal(t, 2*time.Second, wait)
	})

	t.Run("the timers due", func(t *testing.T) {
		client := isolatedClient(t)
		store := redisstore.NewControllerTimerStore(client)
		for _, member := range []string{"no identity", "pilot\x1fflight-1\x1freadback"} {
			require.NoError(t, client.Raw().ZAdd(t.Context(), client.Key("controller-timers"),
				scoredAt(now.Add(-time.Minute), member)).Err())
		}
		require.NoError(t, store.Schedule(t.Context(), timer("flight-1", "readback", now)))
		due, err := store.Due(t.Context(), now, 0)
		require.NoError(t, err)
		require.Len(t, due, 1)
		assert.Equal(t, "readback", due[0].ID)
	})
}

// A picture that cannot be read has no revision to be compared with, so nothing
// is written over it on a guess, and the dashboard's list says which is bad.
func TestAPictureNobodyCanReadIsReportedAndNotGuessedPast(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewSurveillancePictureStore(client, 0)
	picture := surveillance.Picture{FacilityID: "CYOW", Revision: 1, ObservedAt: time.Now()}
	_, err := store.SavePicture(t.Context(), picture)
	require.NoError(t, err)
	key := client.Key("surveillance", "picture", hashedKey("CYOW"))

	for name, body := range map[string]string{"torn": "{", "naming no area": `{"revision":0}`} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, client.Raw().Set(t.Context(), key, body, time.Minute).Err())
			_, err := store.Pictures(t.Context())
			assert.ErrorContains(t, err, "CYOW")
		})
	}

	require.NoError(t, client.Raw().Set(t.Context(), key, "{", time.Minute).Err())
	picture.Revision = 2
	saved, err := store.SavePicture(t.Context(), picture)
	require.ErrorContains(t, err, "corrupt")
	assert.False(t, saved)
}

// Pavement whose holder cannot be read is not free pavement.
func TestPavementWithAnUnreadableHolderIsNotGranted(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewZoneStore(client)
	taxi := route("flight-1", time.Now().Add(time.Minute), "A1", "A2")
	granted, err := store.Reserve(t.Context(), taxi)
	require.NoError(t, err)
	require.True(t, granted.Granted)
	require.NoError(t, client.Raw().HSet(t.Context(),
		client.Key("surface-zone", "CYOW:"+taxi[0].Place), "flight-1", "{").Err())

	_, err = store.Held(t.Context(), "CYOW", "flight-1")
	assert.Error(t, err)
	granted, err = store.Reserve(t.Context(), route("flight-2", time.Now().Add(time.Minute), "A2", "A1"))
	require.Error(t, err)
	assert.False(t, granted.Granted)
}

func scoredAt(at time.Time, member string) redisgo.Z {
	return redisgo.Z{Score: float64(at.UnixMilli()), Member: member}
}
