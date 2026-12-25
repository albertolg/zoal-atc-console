package transcription

// DefaultLanguage is the language a turn is transcribed in when nothing says
// otherwise: English, the language of international aviation radiotelephony
// (ICAO Annex 10 Volume II, 5.2.1.2). It is an ISO 639-1 code, the form the
// cockpit's recogniser (whisper) takes.
const DefaultLanguage = "en"

// Language is the language a turn on this situation's channel is to be
// transcribed in, sent to the cockpit beside the prompt (stt_context).
//
// A recogniser left to detect the language itself can take a clipped, accented
// English call for something else, so the language is always named. Every
// channel is English today. A console that works a station in another language
// decides it here, from the situation; a cockpit that does not read the field
// transcribes in English.
func Language(_ Situation) string {
	return DefaultLanguage
}
