package transmission

import (
	"context"
	"hash/fnv"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Accent is the English a position speaks with.
//
// A controller speaks English with the accent of the place they work, so a
// pilot flying into Paris hears French-accented English and one into Rome
// Italian. The plugin's voice catalogue has Kokoro's American and British
// voices and its Spanish, French, Hindi, Italian, Japanese, Portuguese and
// Mandarin speakers, who speak English with their accent, and blends of them
// for the accents Kokoro has few voices for. A country with none of those is
// American, which is also what a field the dataset cannot place gets.
type Accent string

const (
	AccentAmerican   Accent = "american"
	AccentBritish    Accent = "british"
	AccentFrench     Accent = "french"
	AccentSpanish    Accent = "spanish"
	AccentItalian    Accent = "italian"
	AccentPortuguese Accent = "portuguese"
	AccentHindi      Accent = "hindi"
	AccentJapanese   Accent = "japanese"
	AccentMandarin   Accent = "mandarin"
)

// accents is each country's, by ISO 3166-1 alpha-3. Canada and the US are
// American, the UK and the Commonwealth fields British; Puerto Rico is worked
// by the FAA and stays American.
var accents = map[string]Accent{
	"GBR": AccentBritish, "IRL": AccentBritish, "AUS": AccentBritish, "NZL": AccentBritish,
	"ZAF": AccentBritish, "HKG": AccentBritish, "SGP": AccentBritish,

	"FRA": AccentFrench, "BEL": AccentFrench, "LUX": AccentFrench, "MCO": AccentFrench,
	"MAR": AccentFrench, "DZA": AccentFrench, "TUN": AccentFrench, "SEN": AccentFrench,
	"CIV": AccentFrench, "CMR": AccentFrench, "GAB": AccentFrench, "COG": AccentFrench,
	"COD": AccentFrench, "MLI": AccentFrench, "BFA": AccentFrench, "NER": AccentFrench,
	"TCD": AccentFrench, "MDG": AccentFrench, "HTI": AccentFrench, "GLP": AccentFrench,
	"MTQ": AccentFrench, "GUF": AccentFrench, "REU": AccentFrench, "PYF": AccentFrench,
	"NCL": AccentFrench, "SPM": AccentFrench, "MYT": AccentFrench,

	"ESP": AccentSpanish, "MEX": AccentSpanish, "ARG": AccentSpanish, "COL": AccentSpanish,
	"CHL": AccentSpanish, "PER": AccentSpanish, "VEN": AccentSpanish, "ECU": AccentSpanish,
	"BOL": AccentSpanish, "PRY": AccentSpanish, "URY": AccentSpanish, "CRI": AccentSpanish,
	"PAN": AccentSpanish, "GTM": AccentSpanish, "HND": AccentSpanish, "SLV": AccentSpanish,
	"NIC": AccentSpanish, "CUB": AccentSpanish, "DOM": AccentSpanish,

	"ITA": AccentItalian, "SMR": AccentItalian, "VAT": AccentItalian,

	"BRA": AccentPortuguese, "PRT": AccentPortuguese, "AGO": AccentPortuguese,
	"MOZ": AccentPortuguese, "CPV": AccentPortuguese,

	"IND": AccentHindi,
	"JPN": AccentJapanese,
	"CHN": AccentMandarin, "TWN": AccentMandarin, "MAC": AccentMandarin,
}

// Place is where a field is, as the dataset publishes it: the country, an
// ISO 3166-1 alpha-3 code usually followed by a name ("CAN Canada"), and the
// province or state where it names one ("Quebec").
type Place struct {
	Country string
	State   string
}

// AccentOf is the accent for a field's place. Quebec's controllers work in
// French and English and are French-accented, so a Quebec field is French
// although Canada is American.
func AccentOf(place Place) Accent {
	code := strings.ToUpper(strings.TrimSpace(place.Country))
	if len(code) >= 3 {
		code = code[:3]
	}
	if code == "CAN" && quebec(place.State) {
		return AccentFrench
	}
	if accent, known := accents[code]; known {
		return accent
	}
	return AccentAmerican
}

func quebec(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "quebec", "québec", "qc":
		return true
	}
	return false
}

// VoicesFor is the voice numbers that speak with an accent.
//
// They are the plugin's catalogue: voice n is entry n-1, Kokoro v1.0's 54
// speakers in the model's order and then its blends. 1-19 are American and
// 21-28 British, as before; 20, am_santa, is the Santa Claus voice and no
// controller is given it, and nor is 7, af_nicole, who speaks in a breathy
// near-whisper that is no voice for a radio — it was Wuhan Center's. A station
// holding a voice taken out of its pool is given another the next time it
// speaks. The accented ones are those auditioned and kept: a
// stock speaker where it sounded like a controller, and blends where the accent
// had too few.
func VoicesFor(accent Accent) []int {
	switch accent {
	case AccentBritish:
		return []int{21, 22, 23, 24, 25, 26, 27, 28}
	case AccentFrench:
		return []int{55, 56, 57}
	case AccentSpanish:
		return []int{54, 58, 59, 60}
	case AccentItalian:
		return []int{36, 37, 64, 65, 66, 73, 74, 75, 76, 77}
	case AccentPortuguese:
		return []int{43, 44, 45, 69, 70}
	case AccentHindi:
		return []int{32, 33, 34, 35, 61, 62, 63}
	case AccentJapanese:
		return []int{38, 39, 40, 42, 67, 68}
	case AccentMandarin:
		return []int{46, 48, 50, 51, 53, 71, 72}
	}
	return []int{1, 2, 3, 4, 5, 6, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}
}

// voiceIn is the voice a transmission in a language other than English is
// said in.
//
// A station's voice is chosen for the English it speaks with its place's
// accent, and an American voice reading French is not a French controller.
// A pilot who chose French is answered by a French speaker: the station's own
// voice where it already is one, and otherwise one of that language's voices
// chosen by the station, so a position keeps one voice for a pilot all
// flight and two positions are likely to sound different. It is not kept in
// the registry, because it is a choice about the listener's language rather
// than about the station.
func voiceIn(voice int, language contract.Language, station string) int {
	var pool []int
	switch language.Or() {
	case contract.LanguageFrench:
		pool = VoicesFor(AccentFrench)
	case contract.LanguageSpanish:
		pool = VoicesFor(AccentSpanish)
	case contract.LanguageItalian:
		pool = VoicesFor(AccentItalian)
	default:
		return voice
	}
	if slices.Contains(pool, voice) {
		return voice
	}
	sum := fnv.New32a()
	_, _ = sum.Write([]byte(station))
	return pool[int(sum.Sum32()%uint32(len(pool)))]
}

const (
	// englishVoices is how many voices a client without the catalogue has.
	englishVoices = 28
	// catalogue2Voices is how many a client with the first catalogue has.
	catalogue2Voices = 72
)

// beforeCatalogue3 is the voice a cockpit with only the first catalogue hears
// for each voice added after it: the nearest to it of the five Italian
// voices it has, so a controller at Rome is still Italian there.
var beforeCatalogue3 = map[int]int{73: 66, 74: 64, 75: 37, 76: 64, 77: 65}

// playable is the voice an aircraft is sent: the station's own, or the
// cockpit's default where the station's is in the catalogue and this cockpit
// did not declare it. A plugin that predates the catalogue would read a voice
// past its last as another one.
func playable(voice int, record flight.Record) int {
	if voice > catalogue2Voices && !record.Can(wire.CapabilityVoiceCatalogue3) {
		voice = beforeCatalogue3[voice]
	}
	if voice > englishVoices && !record.Can(wire.CapabilityVoiceCatalogue) {
		return 0
	}
	return voice
}

// Voices gives every station a voice of its own and keeps it.
//
// On a real frequency the pilot knows who is talking before they hear a word,
// because Ground and Tower are two people. A cockpit reading every position
// in one voice loses that, and a pilot handed from one to the other hears
// nothing change. So a station is assigned the voice least used among the
// other stations at its facility, from the voices with that field's accent,
// the first time it speaks, and says everything afterwards in it — on every
// console, because the assignment is shared, and across restarts, because it
// is kept. A voice held from outside the pool is given up for one inside it.
//
// Zero is the cockpit's own default, and is what a pilot hears when the
// registry cannot be reached: the words matter and the voice does not.
type Voices interface {
	Voice(ctx context.Context, facility, station string, pool []int) (int, error)
}

// Places answers where a facility is, as the dataset publishes it, or the zero
// Place when it does not know.
type Places func(ctx context.Context, facility string) Place

// Hosts answers the published position a combined station is worked by, so
// the two seats one controller works speak in that controller's one voice.
type Hosts func(ctx context.Context, facility, station string) string

func (w *Worker) voice(ctx context.Context, facility, station string) int {
	if w.voices == nil || station == "" {
		return 0
	}
	if w.hosts != nil && facility != "" {
		if host := w.hosts(ctx, facility, station); host != "" {
			station = host
		}
	}
	var place Place
	if w.places != nil && facility != "" {
		place = w.places(ctx, facility)
	}
	voice, err := w.voices.Voice(ctx, facility, station, VoicesFor(AccentOf(place)))
	if err != nil {
		w.log.Warn("station voice not assigned, the cockpit's default speaks",
			"station", station, "facility", facility, "error", err)
		return 0
	}
	return voice
}
