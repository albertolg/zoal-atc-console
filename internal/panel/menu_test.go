package panel_test

import (
	"context"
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

// lastTurn is the newest turn the pilots made.
func (f *facility) lastTurn(t *testing.T) turn.Completed {
	t.Helper()
	entries := f.onStream(t, turn.CompletedStream)
	require.NotEmpty(t, entries)
	var completed turn.Completed
	require.NoError(t, json.Unmarshal(entries[len(entries)-1].Event.Payload, &completed))
	return completed
}

// A press in the pilot's language carries both: the English every controller
// reads, and what the cockpit said aloud. The role whose menu drew the button
// goes with it, for a channel two roles share.
func TestAPressInThePilotsLanguageIsStillReadInEnglish(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	answer := f.ask(t, gateway.PanelRequest{
		RequestID: 7, Action: panel.ActionPilotCall, Radio: radioOn(121900000),
		Payload: json.RawMessage(`{"key":"taxi","sentence":"request taxi","said":" demande roulage ","role":"ground"}`),
	})
	require.True(t, answer.OK, answer.Error)
	completed := f.lastTurn(t)
	assert.Equal(t, "request taxi", completed.Transcript.Text)
	assert.Equal(t, "demande roulage", completed.Transcript.Said)
	assert.Equal(t, "ground", completed.SelectionRole)
}

// The radio the HUD read at the click is the one the call is made on, because
// the pilot may have retuned since the last telemetry. A radio it did not name
// properly is no fact, and the gateway's stands.
func TestACallIsMadeOnTheRadioReadAtTheClick(t *testing.T) {
	for name, tc := range map[string]struct {
		radio string
		com   int
		on    contract.FrequencyHz
	}{
		"named":           {`"transmit_com":2,"frequency_hz":118350000`, 2, 118350000},
		"no channel":      {`"transmit_com":2`, 1, 121900000},
		"no such radio":   {`"transmit_com":3,"frequency_hz":118350000`, 1, 121900000},
		"radio not named": {`"frequency_hz":118350000`, 1, 121900000},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFacility(t, panel.WorkerConfig{})
			for action, words := range map[string]string{
				panel.ActionSubmitText: `"text":"request taxi"`,
				panel.ActionPilotCall:  `"key":"taxi","sentence":"request taxi"`,
			} {
				answer := f.ask(t, gateway.PanelRequest{RequestID: 1, Action: action, Radio: radioOn(121900000),
					Payload: json.RawMessage("{" + words + "," + tc.radio + "}")})
				require.True(t, answer.OK, answer.Error)
				completed := f.lastTurn(t)
				assert.Equal(t, tc.on, completed.Radio.FrequencyHz, action)
				assert.Equal(t, tc.com, completed.Radio.TransmitCOM, action)
				assert.True(t, completed.Radio.Certain)
			}
		})
	}
}

// With no radio tuned there is no position to ask. The cockpit is told why
// rather than refused, and routing is asked nothing.
func TestAMenuWithNoRadioTunedIsNobodys(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	answer := f.ask(t, gateway.PanelRequest{RequestID: 9, Action: panel.ActionPilotMenu})
	require.True(t, answer.OK, answer.Error)
	assert.JSONEq(t, `{"accepted":false,"reason":"no radio tuned"}`, string(answer.Payload))
	assert.Empty(t, f.onStream(t, routing.MenuRequestStream))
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

const menuStream = atcruntime.ControllerMenuStream

// aMenu is Ground's to flight-1, with one call in it.
func aMenu() atcruntime.MenuEvent {
	return atcruntime.MenuEvent{
		Role: contract.RoleGround, FlightID: "flight-1", FrequencyHz: 121900000, At: time.Now().UTC(),
		Menu: contract.Menu{Items: []contract.MenuItem{{Key: "taxi", Label: "Taxi"}}},
	}
}

// A choice a call offers is drawn under it, and everything the position said
// about each one reaches the cockpit: which is expected, and which goes by
// datalink.
func TestAMenusChoicesAreCarriedWhole(t *testing.T) {
	menu := aMenu()
	menu.Menu.Items = []contract.MenuItem{{Key: "taxi", Label: "Taxi", Expected: true, Options: []contract.MenuItem{
		{Key: "taxi:a", Label: "With A", Sentence: "taxi, information A", Said: "roulage, information A"},
		{Key: "taxi:pdc", Label: "By datalink", Sentence: "taxi", Datalink: true},
	}}}
	body, err := json.Marshal(panel.ViewOfMenu(menu).Items)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"key":"taxi","label":"Taxi","expected":true,"options":[
		{"key":"taxi:a","label":"With A","sentence":"taxi, information A","said":"roulage, information A"},
		{"key":"taxi:pdc","label":"By datalink","sentence":"taxi","datalink":true}]}]`, string(body))
}

// brokenFence cannot say what a cockpit was last sent.
type brokenFence struct{}

func (*brokenFence) Send(context.Context, atcruntime.MenuEvent) (bool, error) { return false, errDown }

// A menu whose order could not be checked is sent: one out of order costs a
// button, and none costs every button.
func TestAMenuIsSentWhereItsOrderCannotBeChecked(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	carrier, err := panel.NewMenuCarrier(f.streams, panel.MenuCarrierConfig{Consumer: "test", Fence: &brokenFence{}}, quiet())
	require.NoError(t, err)
	envelope, err := event.New("menu-1", event.TypeControllerMenu, time.Now(), aMenu())
	require.NoError(t, err)
	require.NoError(t, carrier.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))
	assert.Equal(t, []string{"taxi"}, f.menusSent(t))
}

// A menu that could not be sent is left for another console, and one nobody
// could ever send is not left on the queue.
func TestOnlyAMenuThatCanStillBeSentIsKept(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{})
	stream := &failing{Streams: f.streams, refused: []string{gateway.EgressStream("flight-1")}}
	carrier, err := panel.NewMenuCarrier(stream, panel.MenuCarrierConfig{Consumer: "test"}, quiet())
	require.NoError(t, err)
	envelope, err := event.New("menu-1", event.TypeControllerMenu, time.Now(), aMenu())
	require.NoError(t, err)
	require.ErrorIs(t, carrier.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}), errDown)

	nobodys := envelope
	nobodys.Payload = json.RawMessage(`{"role":"ground"}`)
	garbled := envelope
	garbled.Payload = json.RawMessage(`[]`)
	require.NoError(t, carrier.Process(t.Context(), event.Delivery{EntryID: "2-0", Event: nobodys}))
	require.NoError(t, carrier.Process(t.Context(), event.Delivery{EntryID: "3-0", Event: garbled}))
	assert.Equal(t, []string{"2-0", "3-0"}, stream.acked)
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
