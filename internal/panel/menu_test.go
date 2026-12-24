package panel_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A press enters where a typed turn enters: one completed transcript, with an
// ordinal and the radio fact, carrying the key it pressed.
func TestAPressIsATurnCarryingItsKey(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	radio := turn.RadioCapture{FrequencyHz: 121000000, Certain: true}
	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 7, Action: panel.ActionPilotCall, Radio: radio,
		Payload: json.RawMessage(`{"key":"clearance_ifr","sentence":"Clearance, AC21, request IFR clearance to CYYZ"}`),
	})
	require.True(t, answer.OK, answer.Error)

	entries, err := f.streams.Tail(t.Context(), turn.CompletedStream, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	var completed turn.Completed
	require.NoError(t, json.Unmarshal(entries[0].Event.Payload, &completed))
	assert.Equal(t, turn.SourceMenu, completed.Source)
	assert.Equal(t, "clearance_ifr", completed.Selection)
	assert.Equal(t, "Clearance, AC21, request IFR clearance to CYYZ", completed.Transcript.Text)
	assert.Equal(t, uint64(1), completed.Ordinal)
	assert.Equal(t, radio.FrequencyHz, completed.Radio.FrequencyHz)
	require.NoError(t, completed.Validate())
}

// A press without a key is not a press, and is refused rather than guessed.
func TestAPressNeedsItsKey(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 8, Action: panel.ActionPilotCall,
		Payload: json.RawMessage(`{"sentence":"request taxi"}`),
	})
	assert.False(t, answer.OK)
}

// Asking for the menu makes no call: it is a request routing puts in front of
// whoever is on the channel.
func TestAskingForTheMenuMakesNoCall(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 9, Action: panel.ActionPilotMenu,
		Radio:   turn.RadioCapture{FrequencyHz: 118800000},
		Payload: json.RawMessage(`{"transmit_com":2,"frequency_hz":121900000}`),
	})
	require.True(t, answer.OK, answer.Error)

	transcripts, err := f.streams.Tail(t.Context(), turn.CompletedStream, 10)
	require.NoError(t, err)
	assert.Empty(t, transcripts)
	requests, err := f.streams.Tail(t.Context(), routing.MenuRequestStream, 10)
	require.NoError(t, err)
	require.Len(t, requests, 1)
	var request routing.MenuRequest
	require.NoError(t, json.Unmarshal(requests[0].Event.Payload, &request))
	assert.Equal(t, contract.FrequencyHz(121900000), request.Radio.FrequencyHz)
	assert.Equal(t, 2, request.Radio.TransmitCOM)
	assert.True(t, request.Radio.Certain)
}

// A position's menu reaches the cockpit as a pushed pilot_menu event, with the
// channel it is for.
func TestAMenuIsPushedToTheCockpit(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	carrier, err := panel.NewMenuCarrier(f.streams, panel.MenuCarrierConfig{Consumer: "test"}, quiet())
	require.NoError(t, err)
	menu := atcruntime.MenuEvent{
		Role: contract.RoleGround, FlightID: "flight-1", StationID: "CYOW_GND",
		FrequencyHz: 121900000, StateVersion: 4, At: time.Now().UTC(),
		Menu: contract.Menu{NextFrequencyHz: 118800000, Items: []contract.MenuItem{
			{Key: "readback:abc", Label: "Read back", Sentence: "taxi via A, AC21", Readback: true},
		}},
	}
	envelope, err := event.New("in-1:menu", event.TypeControllerMenu, time.Now().UTC(), menu)
	require.NoError(t, err)
	require.NoError(t, carrier.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))

	entries, err := f.streams.Tail(t.Context(), gateway.EgressStream("flight-1"), 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	var out gateway.Egress
	require.NoError(t, json.Unmarshal(entries[0].Event.Payload, &out))
	frame, err := wire.DecodeToAircraft(out.Frame)
	require.NoError(t, err)
	pushed, ok := frame.(*wire.GUIEvent)
	require.True(t, ok, "expected a gui_event, got %T", frame)
	assert.Equal(t, panel.MenuEvent, pushed.Event)
	assert.JSONEq(t, `{"frequencyHz":121900000,"role":"ground","station":"CYOW_GND","revision":4,
		"nextFrequencyHz":118800000,"items":[{"key":"readback:abc","label":"Read back",
		"sentence":"taxi via A, AC21","readback":true}]}`, string(pushed.Payload))
}

// menusSent is the first item's key of every menu sent to flight-1, in order.
func (f *facility) menusSent(t *testing.T) []string {
	t.Helper()
	entries, err := f.streams.Tail(t.Context(), gateway.EgressStream("flight-1"), 20)
	require.NoError(t, err)
	var keys []string
	for _, entry := range entries {
		var out gateway.Egress
		require.NoError(t, json.Unmarshal(entry.Event.Payload, &out))
		frame, err := wire.DecodeToAircraft(out.Frame)
		require.NoError(t, err)
		var menu panel.PilotMenu
		require.NoError(t, json.Unmarshal(frame.(*wire.GUIEvent).Payload, &menu))
		keys = append(keys, menu.Items[0].Key)
	}
	return keys
}

// Two consoles carry menus side by side, so the menu a position decided first
// can reach the cockpit last, and the cockpit takes any position's menu for a
// channel over another's whatever its revision (#1349). A menu decided before
// the last one sent for the same role and channel is not sent.
func TestAMenuDecidedBeforeTheLastSentIsNotSent(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	carrier, err := panel.NewMenuCarrier(f.streams, panel.MenuCarrierConfig{
		Consumer: "test", Fence: redisstore.NewMenuFenceStore(f.redis),
	}, quiet())
	require.NoError(t, err)
	decided := time.Now().UTC()
	send := func(id, station string, version uint64, at time.Time, frequency contract.FrequencyHz) {
		t.Helper()
		menu := atcruntime.MenuEvent{
			Role: contract.RoleTower, FlightID: "flight-1", StationID: station,
			FrequencyHz: frequency, StateVersion: version, At: at,
			Menu: contract.Menu{Items: []contract.MenuItem{{Key: id, Label: id}}},
		}
		envelope, err := event.New(id, event.TypeControllerMenu, at, menu)
		require.NoError(t, err)
		require.NoError(t, carrier.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))
	}

	send("new", "CYOW_TWR", 9, decided, 118800000)
	// The position the pilot left, decided earlier, read later.
	send("left", "CYOW_TWR_2", 3, decided.Add(-2*time.Second), 118800000)
	// The same position's own older menu, read later.
	send("older", "CYOW_TWR", 8, decided.Add(-time.Second), 118800000)
	// The same menu asked for again (a reconnect) is still sent.
	send("again", "CYOW_TWR", 9, decided, 118800000)
	// Another channel is another slot in the cockpit.
	send("other", "CYOW_TWR_2", 3, decided.Add(-2*time.Second), 120100000)

	assert.Equal(t, []string{"new", "again", "other"}, f.menusSent(t))
}

// A cruising aircraft's every position report republished its position's
// menu, unchanged, every second and a half. A menu offering what its slot was
// last sent is not sent again unless the cockpit asked for it, and one decided
// earlier is still out of date after one was withheld.
func TestAMenuTheCockpitAlreadyHasIsNotSentAgain(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	carrier, err := panel.NewMenuCarrier(f.streams, panel.MenuCarrierConfig{
		Consumer: "test", Fence: redisstore.NewMenuFenceStore(f.redis),
	}, quiet())
	require.NoError(t, err)
	decided := time.Now().UTC()
	send := func(key, offer string, at time.Time, wanted bool) {
		t.Helper()
		menu := atcruntime.MenuEvent{
			Role: contract.RoleCenter, FlightID: "flight-1", StationID: "EISN_CTR",
			FrequencyHz: 119075000, StateVersion: 5, At: at,
			Menu:        contract.Menu{Items: []contract.MenuItem{{Key: key, Label: key}}},
			Fingerprint: offer, Wanted: wanted,
		}
		envelope, err := event.New(key, event.TypeControllerMenu, at, menu)
		require.NoError(t, err)
		require.NoError(t, carrier.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))
	}

	send("first", "offer-a", decided, false)
	send("same", "offer-a", decided.Add(time.Second), false)
	send("same-again", "offer-a", decided.Add(2*time.Second), false)
	// Decided before the one withheld: still out of date.
	send("late", "offer-b", decided.Add(1500*time.Millisecond), false)
	// The cockpit asked: it is sent whatever it was last sent.
	send("asked", "offer-a", decided.Add(3*time.Second), true)
	// Something changed.
	send("changed", "offer-b", decided.Add(4*time.Second), false)

	assert.Equal(t, []string{"first", "asked", "changed"}, f.menusSent(t))
}
