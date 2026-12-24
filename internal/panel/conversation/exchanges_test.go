package conversation_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
)

func TestExchangesAreOnePerTurnAcrossPositionsWithoutOverheardLines(t *testing.T) {
	at := time.Date(2026, 11, 17, 14, 0, 0, 0, time.UTC)
	line := func(seconds int, kind, text, turn string, by contract.Role) conversation.Entry {
		return conversation.Entry{Kind: kind, Text: text, TurnID: turn, SpokenBy: by,
			At: at.Add(time.Duration(seconds) * time.Second)}
	}
	entries := []conversation.Entry{
		// Written out of order, as two workers append one turn.
		line(1, conversation.SpeakerATC, "AC21, Delivery, cleared to KLAX", "t1", contract.RoleDelivery),
		line(0, conversation.SpeakerPilot, "delivery, AC21 IFR to Los Angeles", "t1", ""),
		line(10, conversation.SpeakerPilot, "ground, AC21 ready to taxi", "t2", ""),
		line(11, conversation.SpeakerATC, "AC21, taxi to runway 24 via A", "t2", contract.RoleGround),
		line(12, conversation.SpeakerATC, "AC21, hold short of 24", "t2", contract.RoleGround),
		{Kind: conversation.SpeakerPilot, Text: "DAL114 ready", TurnID: "x", Overheard: true, At: at.Add(13 * time.Second)},
		line(20, conversation.SpeakerATC, "AC21, contact tower", "", contract.RoleGround),
		line(30, conversation.SpeakerPilot, "can we go now", "t3", ""),
	}
	all := conversation.Group(entries, 10)
	require.Len(t, all, 4)
	assert.Equal(t, "delivery, AC21 IFR to Los Angeles", all[0].Pilot)
	assert.Equal(t, "AC21, Delivery, cleared to KLAX", all[0].Controller)
	assert.Equal(t, contract.RoleDelivery, all[0].By)
	assert.Equal(t, "AC21, taxi to runway 24 via A / AC21, hold short of 24", all[1].Controller)
	assert.Empty(t, all[2].Pilot, "a transmission nobody asked for is its own exchange")
	assert.Equal(t, "t3", all[3].TurnID)

	last := conversation.Group(entries, 2)
	require.Len(t, last, 2)
	assert.Equal(t, "AC21, contact tower", last[0].Controller)
}

func TestExchangesReadTheLog(t *testing.T) {
	log := memoryLog{entries: []conversation.Entry{
		{Kind: conversation.SpeakerPilot, Text: "radio check", TurnID: "t1", At: time.Now()},
	}}
	recent, err := (&conversation.Exchanges{Log: &log}).Recent(context.Background(), "f1", 3)
	require.NoError(t, err)
	require.Len(t, recent, 1)
	assert.Equal(t, "radio check", recent[0].Pilot)

	none, err := (&conversation.Exchanges{}).Recent(context.Background(), "f1", 3)
	require.NoError(t, err)
	assert.Empty(t, none)
}

type memoryLog struct{ entries []conversation.Entry }

func (m *memoryLog) Append(context.Context, string, string, conversation.Entry) error { return nil }
func (m *memoryLog) Read(context.Context, string, int) ([]conversation.Entry, error) {
	return m.entries, nil
}
func (m *memoryLog) Clear(context.Context, string, time.Time) error { return nil }
