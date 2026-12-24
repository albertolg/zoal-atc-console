package contract

import "strings"

// JSONObjects is every complete JSON object in a model's reply, in the order
// they appear, with the code fences and prose the model wrapped them in left
// out. An object inside another is part of it, not one of its own.
//
// It tracks strings and their escapes, because the values quoted back are
// transcribed speech, and a pilot who says something with a brace in it must
// not be able to end the object early. It only finds the objects: whether one
// parses, and which of several is the answer, is the caller's to decide.
func JSONObjects(text string) []string {
	var found []string
	depth, start := 0, 0
	inString, escaped := false, false
	for i := 0; i < len(text); i++ {
		char := text[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case char == '\\':
				escaped = true
			case char == '"':
				inString = false
			}
			continue
		}
		switch char {
		case '"':
			inString = true
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth == 0 {
				// A closing brace with nothing open is prose, not a document.
				continue
			}
			depth--
			if depth == 0 {
				found = append(found, text[start:i+1])
			}
		}
	}
	return found
}

// JSONSpan is a model's reply from its first opening brace to its last closing
// one, and whether there is one. It is the reading to fall back on when no
// object closes, which is what a broken quote in the acts behind the first
// looks like: the string it opened runs to the end of the reply, and the span
// is still one object with a broken tail that a seat may salvage the front of.
// Code fences around it are left out with the rest of the prose.
func JSONSpan(text string) (string, bool) {
	start, end := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	if start < 0 || end < start {
		return "", false
	}
	return text[start : end+1], true
}
