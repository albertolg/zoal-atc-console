package departure

import (
	"embed"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Departure's sentences, one file per language (contract.Messages).
//
// phraseology.go decides which sentence is said and with which values; the
// words themselves are in messages/, English first. A pilot who chose
// another language hears that language's sentence with the same values, and
// every check in the console reads the English one, which is the
// transmission's Text.

//go:embed messages/*.txt
var messageFiles embed.FS

var messages = contract.MustMessages(messageFiles, "messages")

// line is one sentence of Departure's messages (contract.Messages.Line).
func line(key string, args ...any) contract.Words { return messages.Line(key, args...) }

var (
	digits    = contract.SaidDigits
	frequency = contract.SaidFrequency
	joined    = contract.Joined
	then      = contract.Then
	kept      = contract.Kept
	literal   = contract.Literal
	address   = contract.Addressed
)

// What this position says in the language it speaks to the pilot in.
var (
	spokenFor = messages.SpokenFor
	heardIn   = messages.HeardIn
	replied   = answer.RepliedIn(messages)
)
