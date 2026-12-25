package contract

import "encoding/json"

// The landline: one position asking another one closed question about a flight
// (docs/architecture/lookups.md).
//
// Some facts are decided by another position: a centre controller asked which
// approach an arrival will get has to ask the approach position. The question
// is a coordination addressed to a position, and the answer is one addressed
// back to it, so neither role imports the other.
//
// What can be asked is a closed list of topics, and the answer is facts rather
// than a sentence: the asking position says it in its own words, and the
// answering one decides what is true from its own policy, as it would for a
// pilot it was working. Answering authorizes nothing.

const (
	// CoordinationInquiry is a position asking another one a question.
	CoordinationInquiry = "inquiry.ask"
	// CoordinationInquiryAnswer is the answer, addressed to the position that
	// asked.
	CoordinationInquiryAnswer = "inquiry.answer"
)

// InquiryTopic is what can be asked over the landline.
type InquiryTopic string

const (
	// InquiryRunwayInUse is the runway an arrival should expect.
	InquiryRunwayInUse InquiryTopic = "runway_in_use"
	// InquiryExpectedApproach is the approach the position will run an
	// arrival onto, and the runway it is to.
	InquiryExpectedApproach InquiryTopic = "expected_approach"
)

// InquiryQuestion is a question in words, put by the open tier when no topic
// fits. The position asked answers it through its own answer desk, from the
// facts it holds, and says which ones and what they are: values, never a
// sentence, so the asker's sentence can still be checked against them.
const InquiryQuestion InquiryTopic = "question"

// InquiryTopics is every closed topic, in the order a prompt offers them.
var InquiryTopics = []InquiryTopic{InquiryRunwayInUse, InquiryExpectedApproach}

// Inquiry is the question.
type Inquiry struct {
	// ID names the question, so its answer can be told from a stale one.
	ID    string       `json:"id"`
	Topic InquiryTopic `json:"topic"`
	// Question is the words, for InquiryQuestion.
	Question string `json:"question,omitempty"`
}

// InquiryAnswer is what the asked position knows. Known is false where it does
// not know, such as a field whose configuration cannot be read.
type InquiryAnswer struct {
	ID    string       `json:"id"`
	Topic InquiryTopic `json:"topic"`
	Known bool         `json:"known"`
	// Station is the position that answered, so the asker can name it.
	Station string `json:"station,omitempty"`
	// Runway is the runway in use, or the one the approach is to.
	Runway string `json:"runway,omitempty"`
	// Approach is the approach's spoken name ("ILS", "RNAV Zulu"), when one
	// was asked for and is published.
	Approach string `json:"approach,omitempty"`
	// Facts answer an InquiryQuestion: each fact the asked position chose, as
	// "key: value" from its own sheet.
	Facts []string `json:"facts,omitempty"`
}

// Inquire is the coordination asking a position one question.
func Inquire(from Role, to StationView, inquiry Inquiry) CoordinationEffect {
	body, _ := json.Marshal(inquiry)
	return CoordinationEffect{
		Kind: CoordinationInquiry, From: from, To: to.Role, StationID: to.ID, Payload: body,
	}
}

// AnswerInquiry is the answer, addressed to the position that asked.
func AnswerInquiry(asked CoordinationEvent, from Role, answer InquiryAnswer) CoordinationEffect {
	body, _ := json.Marshal(answer)
	return CoordinationEffect{
		Kind: CoordinationInquiryAnswer, From: from, To: asked.From,
		StationID: asked.FromStation, Payload: body,
	}
}

// Inquiry decodes a question's payload.
func (e *CoordinationEvent) Inquiry() (Inquiry, bool) {
	var inquiry Inquiry
	if e.Kind != CoordinationInquiry || json.Unmarshal(e.Payload, &inquiry) != nil || inquiry.ID == "" {
		return Inquiry{}, false
	}
	return inquiry, true
}

// InquiryAnswer decodes an answer's payload.
func (e *CoordinationEvent) InquiryAnswer() (InquiryAnswer, bool) {
	var answer InquiryAnswer
	if e.Kind != CoordinationInquiryAnswer || json.Unmarshal(e.Payload, &answer) != nil || answer.ID == "" {
		return InquiryAnswer{}, false
	}
	return answer, true
}
