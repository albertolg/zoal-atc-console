package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The channel in a handoff is said the way the field's state says it (NAT-G3).
func TestGroundSaysTheTowerChannelTheStatesWay(t *testing.T) {
	tower := contract.FrequencyHz(118_700_000)
	assert.Equal(t, "BAW1, contact Tower one one eight point seven.",
		contactTowerWords("BAW1", tower, 0, contract.StandardCanada).In(contract.LanguageEnglish))
	assert.Equal(t, "BAW1, contact Tower one one eight decimal seven.",
		contactTowerWords("BAW1", tower, 0, contract.StandardUK).In(contract.LanguageEnglish))
	assert.Equal(t, "BAW1, contact Clearance Delivery one two one decimal niner seven five.",
		contactDeliveryWords("BAW1", 121_975_000, 0, contract.StandardICAO).In(contract.LanguageEnglish))
}
