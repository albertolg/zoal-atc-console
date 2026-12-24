package transmission_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/panel"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// ask sends one panel action and waits for the answer to it.
func (a *aircraft) ask(requestID uint64, action string, payload any) *wire.GUIResponse {
	a.t.Helper()
	var body json.RawMessage
	if payload != nil {
		encoded, err := json.Marshal(payload)
		require.NoError(a.t, err)
		body = encoded
	}
	a.say(wire.GUIRequest{
		Type: wire.TypeGUIRequest, RequestID: requestID, Action: action, Payload: body,
	})
	deadline := time.After(20 * time.Second)
	for {
		select {
		case frame, ok := <-a.heard:
			if !ok {
				a.t.Fatal("the socket closed before the panel was answered")
			}
			if response, is := frame.(*wire.GUIResponse); is && response.RequestID == requestID {
				return response
			}
		case <-deadline:
			a.t.Fatalf("the panel asked for %q and was never answered", action)
		}
	}
}

// A pilot with no microphone, no quiet room, or no confidence in their
// phraseology types instead. The words take the same road: the same ordinal,
// the same frequency gate, the same controller, the same radio back.
func TestAPilotWhoTypesIsAnsweredOnTheRadio(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "typing"})
	a.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "typing", groundChannelMHz)

	accepted := a.ask(1, panel.ActionSubmitText, map[string]string{
		"text": "San Francisco Ground, radio check",
	})
	require.True(t, accepted.OK, "the panel was refused: %s", accepted.Error)
	assert.Contains(t, string(accepted.Payload), `"accepted":true`)

	frame, spoke := a.hearRadio(20 * time.Second)
	require.True(t, spoke, "nobody answered the pilot who typed")
	reply, ok := frame.(*wire.ATCReply)
	require.True(t, ok, "expected an atc_reply, got %T", frame)
	assert.Contains(t, strings.ToLower(reply.Text), "you are readable")
}

// The same words on a frequency nobody works are still not answered. Typing
// must not be a way around the gate: the console would be talking over people
// on UNICOM, which is the whole reason the gate exists.
func TestTypingOnAnUnstaffedChannelIsNotAnswered(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "typing-elsewhere"})
	a.say(tunedTo(122.8))
	requireTunedTo(t, f, "typing-elsewhere", 122.8)

	accepted := a.ask(1, panel.ActionSubmitText, map[string]string{"text": "ground, radio check"})
	require.True(t, accepted.OK, "the console refused to take the words at all")

	for deadline := time.After(3 * time.Second); ; {
		select {
		case frame := <-a.heard:
			if _, spoke := frame.(*wire.ATCReply); spoke {
				t.Fatal("the console answered a typed call on a frequency nobody is working")
			}
		case <-deadline:
			return
		}
	}
}

// The chat window. A radio has no scrollback, which is why a pilot who missed a
// taxi route has to ask for it again; this is the record that makes that
// unnecessary, and it holds both sides of the exchange.
func TestTheChatWindowShowsBothSidesOfTheExchange(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "reading-back"})
	a.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "reading-back", groundChannelMHz)

	a.transmit(1)
	_, spoke := a.hearRadio(20 * time.Second)
	require.True(t, spoke)

	// The record is written by its own workers off the same streams, so it
	// arrives shortly after the words do rather than with them.
	var entries []conversation.Entry
	require.Eventually(t, func() bool {
		answer := a.ask(uint64(time.Now().UnixNano()), panel.ActionCommLog, nil)
		if !answer.OK {
			return false
		}
		entries = nil
		if err := json.Unmarshal(answer.Payload, &entries); err != nil {
			return false
		}
		return len(entries) >= 2
	}, 20*time.Second, 250*time.Millisecond, "the exchange never reached the record")

	assert.Equal(t, conversation.SpeakerPilot, entries[0].Kind, "the pilot spoke first")
	assert.Contains(t, entries[0].Text, "radio check")
	assert.Equal(t, conversation.SpeakerATC, entries[1].Kind)
	assert.Contains(t, strings.ToLower(entries[1].Text), "you are readable")
	assert.Equal(t, "ground", string(entries[1].SpokenBy), "who said it, so a pilot can tell the positions apart")
	assert.False(t, entries[0].At.IsZero())
}

// An action this console does not serve is refused by name. A blank tab looks
// exactly like a console that is not there, and the two need different things
// done about them.
func TestAnActionThisConsoleDoesNotServeSaysSo(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "curious"})
	a.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "curious", groundChannelMHz)

	answer := a.ask(4, "debug_tail", map[string]any{"limit": 10})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "debug_tail")
	assert.Contains(t, answer.Error, panel.ActionCommLog, "and what it does answer")
}

// Nothing typed is nothing said. Sending an empty box must not produce a turn
// the controller has to answer.
func TestAnEmptyBoxIsNotATransmission(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "silent-typist"})
	a.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "silent-typist", groundChannelMHz)

	answer := a.ask(1, panel.ActionSubmitText, map[string]string{"text": "   "})
	assert.False(t, answer.OK)
	assert.Contains(t, answer.Error, "nothing here to say")
}
