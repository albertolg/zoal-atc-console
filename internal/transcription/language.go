package transcription

// DefaultLanguage is the language a turn is transcribed in when nothing says
// otherwise: English, the language of international aviation radiotelephony
// (ICAO Annex 10 Volume II, 5.2.1.2). It is an ISO 639-1 code, the form the
// cockpit's recogniser (whisper) takes.
const DefaultLanguage = "en"

// Language is the language a turn on this situation's channel is to be
// transcribed in, sent to the cockpit beside the prompt (stt_context).
//
// A recogniser left to detect the language itself hears a clipped, accented
// English call as something else often enough to matter, and an English
// transcript of French is no help to anybody either; naming the language is
// what keeps it on one. Today every channel is English. A console that works
// a station in another language — a French-speaking Quebec tower, a Spanish
// approach — decides it here, from the situation, and nothing downstream
// changes: the cockpit transcribes in what it is told, and an older cockpit
// that does not read the field keeps transcribing in English.
func Language(_ Situation) string {
	return DefaultLanguage
}
