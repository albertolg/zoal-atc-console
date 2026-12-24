package conversation

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Exchanges is the record read as the recent conversation a controller may be
// shown: one exchange per pilot turn, the pilot's words and what was said back,
// across every position, oldest first.
//
// Lines said to somebody else are left out. They are on this pilot's frequency
// and in their chat window, and they are not this flight's conversation.
type Exchanges struct {
	Log Log
}

var _ contract.Exchanges = &Exchanges{}

// Recent is the last count exchanges.
func (e *Exchanges) Recent(ctx context.Context, flightID string, count int) ([]contract.Exchange, error) {
	if e.Log == nil || count <= 0 {
		return nil, nil
	}
	entries, err := e.Log.Read(ctx, flightID, 0)
	if err != nil {
		return nil, err
	}
	return Group(entries, count), nil
}

// Group folds chronological entries into exchanges and keeps the last count.
//
// A turn is the pilot's transmission and everything said back on it, which is
// what the turn ID ties together. A line with no turn is its own exchange: a
// transmission nobody asked for.
func Group(entries []Entry, count int) []contract.Exchange {
	var exchanges []contract.Exchange
	index := map[string]int{}
	for _, entry := range Chronological(entries) {
		if entry.Overheard {
			continue
		}
		text := strings.TrimSpace(entry.Text)
		spoken := ""
		if english := strings.TrimSpace(entry.English); english != "" {
			text, spoken = english, strings.TrimSpace(entry.Text)
		}
		if text == "" {
			continue
		}
		at, found := -1, false
		if entry.TurnID != "" {
			at, found = index[entry.TurnID]
		}
		if !found {
			exchanges = append(exchanges, contract.Exchange{TurnID: entry.TurnID, At: entry.At})
			at = len(exchanges) - 1
			if entry.TurnID != "" {
				index[entry.TurnID] = at
			}
		}
		exchange := &exchanges[at]
		switch entry.Kind {
		case SpeakerPilot:
			exchange.Pilot = join(exchange.Pilot, text)
		case SpeakerATC:
			exchange.Controller = join(exchange.Controller, text)
			if spoken != "" {
				exchange.Spoken = join(exchange.Spoken, spoken)
				exchange.Language = entry.Language
			}
			if exchange.By == "" {
				exchange.By = entry.SpokenBy
			}
		}
	}
	if len(exchanges) > count {
		exchanges = exchanges[len(exchanges)-count:]
	}
	return exchanges
}

func join(already, more string) string {
	if already == "" {
		return more
	}
	return already + " / " + more
}
