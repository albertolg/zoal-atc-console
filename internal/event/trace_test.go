package event_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// The dashboard offers an operator this list. A type declared and left off it
// is traffic they cannot see, so it is held to the declarations themselves.
func TestEveryDeclaredTypeIsInTheVocabularyOnce(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "envelope.go", nil, parser.SkipObjectResolution)
	require.NoError(t, err)
	var declared []event.Type
	ast.Inspect(file, func(node ast.Node) bool {
		spec, isValue := node.(*ast.ValueSpec)
		if !isValue {
			return true
		}
		if named, isNamed := spec.Type.(*ast.Ident); !isNamed || named.Name != "Type" {
			return true
		}
		for _, value := range spec.Values {
			literal, isLiteral := value.(*ast.BasicLit)
			require.True(t, isLiteral, "%s is not a plain string", spec.Names[0].Name)
			name, err := strconv.Unquote(literal.Value)
			require.NoError(t, err)
			declared = append(declared, event.Type(name))
		}
		return true
	})

	require.NotEmpty(t, declared)
	assert.ElementsMatch(t, declared, event.KnownTypes())
}

// A turn crosses several streams, and an operator follows it by one identifier
// while each hop still names the message that caused it.
func TestATurnKeepsOneCorrelationAcrossItsHops(t *testing.T) {
	turn := event.Envelope{ID: "turn-1"}
	input := event.Envelope{ID: "input-1"}
	outcome := event.Envelope{ID: "outcome-1"}

	input.Trace(turn)
	outcome.Trace(input)

	assert.Equal(t, "turn-1", input.CausationID)
	assert.Equal(t, "turn-1", input.CorrelationID, "what started the chain names it")
	assert.Equal(t, "input-1", outcome.CausationID)
	assert.Equal(t, "turn-1", outcome.CorrelationID)
}

func TestAnEnvelopeSaysWhichPartIsMissing(t *testing.T) {
	for missing, strip := range map[string]func(*event.Envelope){
		"id":             func(e *event.Envelope) { e.ID = " " },
		"type":           func(e *event.Envelope) { e.Type = " " },
		"schema version": func(e *event.Envelope) { e.SchemaVersion = 0 },
		"occurred_at":    func(e *event.Envelope) { e.OccurredAt = time.Time{} },
		"payload":        func(e *event.Envelope) { e.Payload = nil },
	} {
		t.Run(missing, func(t *testing.T) {
			envelope := event.Envelope{
				ID: "input-1", Type: event.TypeControllerInput, SchemaVersion: event.SchemaVersionV1,
				OccurredAt: time.Unix(123, 0), Payload: json.RawMessage(`{}`),
			}
			require.NoError(t, envelope.Validate())
			strip(&envelope)
			assert.ErrorContains(t, envelope.Validate(), "event: "+missing)
		})
	}
}

// What cannot be read at the other end is refused before it is published.
func TestAnUnreadableEnvelopeIsNeverBuilt(t *testing.T) {
	unencodable, err := event.New("input-1", event.TypeControllerInput, time.Unix(123, 0), make(chan int))
	require.ErrorContains(t, err, string(event.TypeControllerInput), "the refusal names the producer's message")
	assert.Empty(t, unencodable)

	unnamed, err := event.New("", event.TypeControllerInput, time.Unix(123, 0), "ground")
	require.ErrorContains(t, err, "id is required")
	assert.Empty(t, unnamed)
}
