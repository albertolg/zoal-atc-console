package contract

// DeliveryRecorded is what became of one transmission, as the position that
// said it records it.
type DeliveryRecorded struct {
	TransmissionID string `json:"transmissionId,omitempty"`
	Delivered      bool   `json:"delivered"`
	Reason         string `json:"reason,omitempty"`
}

// Delivery records the delivery result an input carries, under the role's own
// event kind, and returns it. What a transmission nobody heard undoes is the
// role's.
func (r *Recorder) Delivery(kind string, input Input) DeliveryResult {
	result := *input.Delivery
	r.Add(kind, DeliveryRecorded{
		TransmissionID: result.TransmissionID, Delivered: result.Delivered, Reason: result.Reason,
	})
	return result
}
