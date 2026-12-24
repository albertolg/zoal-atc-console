package runtime

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot's calls by button in the language they chose (pilot_language.txt).
//
// A button's sentence is the English that reaches the controller, and the
// cockpit says it in the pilot's voice. A pilot answered in Spanish who
// presses "request taxi" hears themselves say "solicito rodaje": MenuItem.Said
// carries that, and the English Sentence is still what is sent, so the role
// that offered the button recognises it by its key exactly as before.
//
// The table is per clause and the clauses are the roles' own, written once
// here because every seat's buttons end the same few ways. A sentence with a
// clause that is not in the table gets no translation at all, so a pilot
// never hears half a call in one language and half in another.

//go:embed pilot_language.txt
var pilotLanguageText string

type pilotClause struct {
	pattern *regexp.Regexp
	said    map[contract.Language]string
}

var pilotClauses = mustPilotClauses(pilotLanguageText)

var (
	pilotPlaceholder  = regexp.MustCompile(`\{([1-9])\}`)
	quotedPlaceholder = regexp.MustCompile(`\\\{[1-9]\\\}`)
)

func mustPilotClauses(text string) []pilotClause {
	var clauses []pilotClause
	for number, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if code, said, found := strings.Cut(line, " = "); found && len(clauses) > 0 {
			language := contract.LanguageOf(code)
			if string(language) != strings.TrimSpace(code) {
				panic(fmt.Sprintf("pilot_language.txt line %d: %q is not a language", number+1, code))
			}
			clauses[len(clauses)-1].said[language] = strings.TrimSpace(said)
			continue
		}
		// Each placeholder is a group, and the rest of the clause is literal.
		expression := "^" + quotedPlaceholder.ReplaceAllString(regexp.QuoteMeta(line), "(.+)") + "$"
		clauses = append(clauses, pilotClause{
			pattern: regexp.MustCompile(expression), said: map[contract.Language]string{},
		})
	}
	return clauses
}

// pilotSaid is a button's sentence in a language, or nothing where a clause
// of it has no translation. The station and the callsign — the first two
// parts — are kept as they are.
func pilotSaid(language contract.Language, sentence string) string {
	if language.English() {
		return ""
	}
	parts := strings.Split(sentence, ", ")
	if len(parts) < 2 {
		return ""
	}
	said := append([]string{}, parts[:2]...)
	for _, clause := range parts[2:] {
		translated, found := pilotClauseIn(language, clause)
		if !found {
			// A level alone is a check-in's clause.
			if level, isLevel := pilotLevelIn(language, clause); isLevel {
				said = append(said, level)
				continue
			}
			return ""
		}
		said = append(said, translated)
	}
	return strings.Join(said, ", ")
}

func pilotClauseIn(language contract.Language, clause string) (string, bool) {
	for _, candidate := range pilotClauses {
		match := candidate.pattern.FindStringSubmatch(clause)
		if match == nil {
			continue
		}
		template, found := candidate.said[language]
		if !found {
			return "", false
		}
		return pilotPlaceholder.ReplaceAllStringFunc(template, func(placeholder string) string {
			index := int(placeholder[1] - '0')
			if index >= len(match) {
				return placeholder
			}
			if level, isLevel := pilotLevelIn(language, match[index]); isLevel {
				return level
			}
			return match[index]
		}), true
	}
	return "", false
}

var (
	pilotFlightLevel = regexp.MustCompile(`^flight level (\d+)$`)
	pilotFeet        = regexp.MustCompile(`^(\d+) feet$`)
)

// pilotLevelIn is a level as a button writes it — "flight level 230", "5000
// feet" — said in a language.
func pilotLevelIn(language contract.Language, value string) (string, bool) {
	if match := pilotFlightLevel.FindStringSubmatch(value); match != nil {
		switch language {
		case contract.LanguageSpanish:
			return "nivel de vuelo " + match[1], true
		case contract.LanguageFrench:
			return "niveau " + match[1], true
		case contract.LanguageItalian:
			return "livello di volo " + match[1], true
		}
	}
	if match := pilotFeet.FindStringSubmatch(value); match != nil {
		switch language {
		case contract.LanguageSpanish:
			return match[1] + " pies", true
		case contract.LanguageFrench:
			return match[1] + " pieds", true
		case contract.LanguageItalian:
			return match[1] + " piedi", true
		}
	}
	return "", false
}

// writtenRunway is a runway as a button's sentence writes it, in any language
// a pilot is heard in: "runway 15L", "pista 15L", or a whole one, "15L/33R".
var (
	writtenRunway = regexp.MustCompile(`\b(?:runway|pista|piste) \d{1,2}[LRC]?(?:/\d{1,2}[LRC]?)?\b`)
	runwaySide    = regexp.MustCompile(`(\d)([LRC])\b`)
)

var runwaySides = map[contract.Language]map[string]string{
	contract.LanguageEnglish: {"L": "left", "R": "right", "C": "center"},
	contract.LanguageSpanish: {"L": "izquierda", "R": "derecha", "C": "central"},
	contract.LanguageFrench:  {"L": "gauche", "R": "droite", "C": "centre"},
	contract.LanguageItalian: {"L": "sinistra", "R": "destra", "C": "centrale"},
}

// runwaysSaid is a button's sentence with the side of each runway in it as a
// word: "runway 15L" is "runway 15 left". The roles write the published
// identifier, and the cockpit's voice read the bare letter out (Toronto, 13
// December: "ready to taxi, runway 06L"). Only a runway is touched, because a
// callsign, a stand or a procedure may end the same way.
func runwaysSaid(language contract.Language, sentence string) string {
	sides, found := runwaySides[language.Or()]
	if !found {
		return sentence
	}
	return writtenRunway.ReplaceAllStringFunc(sentence, func(runway string) string {
		return runwaySide.ReplaceAllStringFunc(runway, func(end string) string {
			return end[:1] + " " + sides[end[1:]]
		})
	})
}

// saidIn gives every item and option without words of its own the words it
// is said in, in a language. A readback carries its own, from the role.
func saidIn(language contract.Language, items []contract.MenuItem) []contract.MenuItem {
	out := make([]contract.MenuItem, len(items))
	for i, item := range items {
		if item.Said == "" && item.Sentence != "" {
			item.Said = pilotSaid(language, item.Sentence)
		}
		if len(item.Options) > 0 {
			item.Options = saidIn(language, item.Options)
		}
		out[i] = item
	}
	return out
}
