package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestTheObjectsInAModelsReply(t *testing.T) {
	for name, test := range map[string]struct {
		text string
		want []string
	}{
		"one, in a fence":            {"```json\n{\"a\":1}\n```", []string{`{"a":1}`}},
		"several, in order":          {`{"a":1} no, wait: {"a":2}`, []string{`{"a":1}`, `{"a":2}`}},
		"one inside another":         {`{"a":{"b":1}}`, []string{`{"a":{"b":1}}`}},
		"a closing brace in a value": {`{"a":"}"}`, []string{`{"a":"}"}`}},
		"an opening brace in a value": {
			`{"position":"1","reason":"the name has a { brace"}`,
			[]string{`{"position":"1","reason":"the name has a { brace"}`},
		},
		"an escaped quote before a brace":   {`{"a":"say \"}\" again"}`, []string{`{"a":"say \"}\" again"}`}},
		"an escaped backslash ends nothing": {`{"a":"\\"}`, []string{`{"a":"\\"}`}},
		"a stray closing brace":             {`} {"a":1}`, []string{`{"a":1}`}},
		"one that never closes":             {`{"a":1`, nil},
		"prose":                             {"I cannot tell.", nil},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, test.want, contract.JSONObjects(test.text)) })
	}
}

func TestTheSpanOfAModelsReply(t *testing.T) {
	for name, test := range map[string]struct {
		text  string
		want  string
		found bool
	}{
		"bare":          {text: `{"intent":"readback"}`, want: `{"intent":"readback"}`, found: true},
		"fenced":        {text: "```json\n{\"intent\":\"readback\"}\n```", want: `{"intent":"readback"}`, found: true},
		"broken tail":   {text: `{"intent":"readback","also":[{"slots:{}}]}`, want: `{"intent":"readback","also":[{"slots:{}}]}`, found: true},
		"two objects":   {text: `{"a":1} or rather {"a":2}`, want: `{"a":1} or rather {"a":2}`, found: true},
		"no object":     {text: "say again", found: false},
		"closed before": {text: "} then {", found: false},
	} {
		t.Run(name, func(t *testing.T) {
			span, found := contract.JSONSpan(test.text)
			assert.Equal(t, test.found, found)
			assert.Equal(t, test.want, span)
		})
	}
}
