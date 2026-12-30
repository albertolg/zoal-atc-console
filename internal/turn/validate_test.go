package turn_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

// spokenTurn is a turn a cockpit transcribed, complete in every field.
func spokenTurn() turn.Completed {
	return turn.Completed{
		TurnID: "turn-1", Source: turn.SourceAircraft, FlightID: "flight-1", Ordinal: 1,
		CompletedAt: time.Unix(10, 0),
		Transcript: turn.Transcript{
			Text: "request taxi", Confidence: 0.9, Provider: "whisper", Model: "small.en",
			Words: []turn.Word{{Text: "request", EndMS: 300, Confidence: 0.9}, {Text: "taxi", StartMS: 300, EndMS: 600, Confidence: 1}},
		},
	}
}

// Whatever is refused here never reaches routing, and whatever is not is given
// to a controller as what the pilot said.
func TestATurnIsRefusedUnlessItsEvidenceIsWhole(t *testing.T) {
	complete := spokenTurn()
	require.NoError(t, complete.Validate())

	for name, tc := range map[string]struct {
		spoil func(*turn.Completed)
		want  string
	}{
		"no turn":          {func(c *turn.Completed) { c.TurnID = " " }, "identity and ordinal"},
		"no flight":        {func(c *turn.Completed) { c.FlightID = "" }, "identity and ordinal"},
		"no place in line": {func(c *turn.Completed) { c.Ordinal = 0 }, "identity and ordinal"},
		"no time":          {func(c *turn.Completed) { c.CompletedAt = time.Time{} }, "timestamp"},
		"a press that pressed nothing": {func(c *turn.Completed) { c.Source = turn.SourceMenu },
			"carries the key"},
		"a key nobody pressed": {func(c *turn.Completed) { c.Selection = "taxi" }, "carries the key"},
		"a cockpit's transcript claiming a recording here": {func(c *turn.Completed) {
			c.AudioSHA256 = strings.Repeat("ab", 32)
		}, "no audio here"},
		"nobody named as having transcribed it": {func(c *turn.Completed) { c.Transcript.Provider = " " }, "provider and model"},
		"no model named":                        {func(c *turn.Completed) { c.Transcript.Model = "" }, "provider and model"},
		"surer than certain":                    {func(c *turn.Completed) { c.Transcript.Confidence = 1.01 }, "outside [0,1]"},
		"less than no confidence":               {func(c *turn.Completed) { c.Transcript.Confidence = -0.1 }, "outside [0,1]"},
		"a confidence that is no number":        {func(c *turn.Completed) { c.Transcript.Confidence = math.NaN() }, "outside [0,1]"},
		"silence with words in it":              {func(c *turn.Completed) { c.Transcript.NoSpeech = true }, "exactly one of"},
		"speech with no words":                  {func(c *turn.Completed) { c.Transcript.Text = "  " }, "exactly one of"},
		"a word that ends before it starts": {func(c *turn.Completed) {
			c.Transcript.Words[1].EndMS = 299
		}, "word timing"},
		"a blank word":                {func(c *turn.Completed) { c.Transcript.Words[0].Text = "" }, "word timing"},
		"a word surer than certain":   {func(c *turn.Completed) { c.Transcript.Words[0].Confidence = 2 }, "word timing"},
		"a word of negative standing": {func(c *turn.Completed) { c.Transcript.Words[0].Confidence = -1 }, "word timing"},
		"a word whose confidence is no number": {func(c *turn.Completed) {
			c.Transcript.Words[0].Confidence = math.NaN()
		}, "word timing"},
	} {
		t.Run(name, func(t *testing.T) {
			completed := spokenTurn()
			tc.spoil(&completed)
			assert.ErrorContains(t, completed.Validate(), tc.want)
		})
	}
}

// A pilot who keyed up and said nothing made a turn all the same: it holds its
// place in the order, so the turn behind it is not left waiting.
func TestATurnWithNoSpeechInItIsStillATurn(t *testing.T) {
	completed := spokenTurn()
	completed.Transcript = turn.Transcript{NoSpeech: true, Provider: "whisper", Model: "small.en"}
	assert.NoError(t, completed.Validate())
}

// Recorded flights hold voice turns evidenced by their recording's SHA-256,
// which must be whole or absent.
func TestARecordedVoiceTurnNeedsItsRecordingsChecksum(t *testing.T) {
	for name, tc := range map[string]struct {
		source, checksum string
		valid            bool
	}{
		"voice":                           {"voice", strings.Repeat("ab", 32), true},
		"from before a turn had a source": {"", strings.Repeat("ab", 32), true},
		"no checksum":                     {"voice", "", false},
		"a truncated checksum":            {"voice", strings.Repeat("ab", 31), false},
		"not hexadecimal":                 {"voice", strings.Repeat("zz", 32), false},
	} {
		t.Run(name, func(t *testing.T) {
			completed := spokenTurn()
			completed.Source, completed.AudioSHA256 = tc.source, tc.checksum
			if tc.valid {
				assert.NoError(t, completed.Validate())
				return
			}
			assert.ErrorContains(t, completed.Validate(), "audio evidence")
		})
	}
}
