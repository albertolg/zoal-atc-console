package readback

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A readback can be made by pressing a button as well as by speaking
// (docs/architecture/pilot-menu.md). The press carries a key naming the
// instruction it reads back, and the key is the instruction's own fingerprint,
// so a press of a readback for a clearance that has since been amended does
// not read back the amendment. Nothing about it needs a role: it is a fact
// about two texts, like every other answer this package gives.

const keyPrefix = "readback:"

// Key names the readback of one instruction.
func Key(instruction Instruction) string {
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(strings.ToLower(instruction.Text)), " ")))
	return keyPrefix + hex.EncodeToString(sum[:6])
}

// Item keeps the button tied to the original instruction and gives the pilot
// their own wording for it.
func Item(instruction Instruction, callsign string) contract.MenuItem {
	item := contract.MenuItem{
		Key: Key(instruction), Label: "Read back",
		Sentence: Sentence(instruction.Text, callsign), Readback: true,
	}
	if strings.TrimSpace(instruction.Spoken) != "" {
		item.Said = Sentence(instruction.Spoken, callsign)
	}
	return item
}

// ATIS prompts and surface wind are controller advisories. The pilot reads
// back the clearance itself and reports their ATIS only when they have it.
var controllerAdvisory = regexp.MustCompile(`(?i), (advise you have information [[:alpha:]]+|wind [^,.]+)([,.]|$)`)

var pilotVerbs = regexp.MustCompile(`(?i)(^|, |\. )(climb and maintain|descend and maintain|climb via SID|fly heading|turn left|turn right|hold short of|hold position)\b`)

var readbackVerb = map[string]string{
	"climb and maintain":   "climbing to",
	"descend and maintain": "descending to",
	"climb via sid":        "climbing via SID",
	"fly heading":          "heading",
	"turn left":            "turning left",
	"turn right":           "turning right",
	"hold short of":        "holding short of",
	"hold position":        "holding position",
}

// Sentence renders the clearance or instruction as the pilot acknowledges it.
func Sentence(text, callsign string) string {
	body := strings.TrimSpace(text)
	callsign = strings.TrimSpace(callsign)
	if addressed, rest, ok := strings.Cut(body, ", "); ok && strings.EqualFold(addressed, callsign) {
		body = rest
	}
	for _, prefix := range []string{"amended clearance, ", "negative, ", "negative. ",
		// The same openings in the languages a pilot may hear them in.
		"autorización enmendada, ", "negativo, ", "negativo. ",
		"clairance modifiée, ", "négatif, ", "négatif. "} {
		if strings.HasPrefix(strings.ToLower(body), prefix) {
			body = body[len(prefix):]
		}
	}
	body = controllerAdvisory.ReplaceAllString(body, "$2")
	body = pilotVerbs.ReplaceAllStringFunc(body, func(phrase string) string {
		parts := pilotVerbs.FindStringSubmatch(phrase)
		return parts[1] + readbackVerb[strings.ToLower(parts[2])]
	})
	body = strings.TrimRight(body, ". ")
	if callsign == "" {
		return body
	}
	return body + ", " + callsign
}

// pressed is the readback a transcript's selection makes, if it is one: true
// with matched when the key is this instruction's, true without when the
// pilot pressed the readback of some other instruction.
func pressed(instruction Instruction, transcript *contract.Transcript) (matched, isReadback bool) {
	if transcript == nil || transcript.Selection == nil ||
		!strings.HasPrefix(transcript.Selection.Key, keyPrefix) {
		return false, false
	}
	return transcript.Selection.Key == Key(instruction), true
}
