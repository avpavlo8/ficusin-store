package integration

import (
	"encoding/json"
	"slices"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

// Used only after a possibly successful Nomenclature.Update. No reconstructed
// request can authorize a write. The original, full request hash authenticates
// the stored snapshot before comparing the fields used by the Saby adapter.
func sabyCompatibleReadback(receipt sabyEditorPublishState, current ce.Request) bool {
	if len(receipt.PreparedRequest) > 0 {
		if sabyEditorPayloadHash(receipt.PreparedRequest) != receipt.PreparedRequestHash {
			return false
		}
		var original ce.Request
		if ce.DecodePublicationRequest("saby", receipt.PreparedRequest, &original) != nil {
			return false
		}
		return sameSabyRequest(original, current)
	}
	// Before #730 the shared channel structure did not decode brand/tnved.
	// Reproduce that precise preimage, retaining all other request fields.
	for _, ch := range []*ce.Channel{&current.Channel, &current.Marketplace.WB, &current.Marketplace.Ozon} {
		ch.Brand = nil
		ch.TNVED = nil
	}
	legacy, err := json.Marshal(current)
	if err == nil && sabyEditorPayloadHash(legacy) == receipt.PreparedRequestHash {
		return true
	}
	// The WB document flag was introduced in #721. Older receipts still
	// need an exact full preimage; never strip Saby gallery instructions.
	for _, ch := range []*ce.Channel{&current.Channel, &current.Marketplace.WB, &current.Marketplace.Ozon} {
		ch.ExcludeDocuments = nil
	}
	legacy, err = json.Marshal(current)
	return err == nil && sabyEditorPayloadHash(legacy) == receipt.PreparedRequestHash
}

func sameSabyRequest(a, b ce.Request) bool {
	return slices.Equal(a.SabyBundle, b.SabyBundle) && a.ProductID == b.ProductID && a.VariantID == b.VariantID && a.Action == b.Action &&
		a.SabyID == b.SabyID && a.ExistingID == b.ExistingID && a.SabyUUID == b.SabyUUID && a.Saby == b.Saby &&
		a.Name == b.Name && a.Description == b.Description && a.SKU == b.SKU && a.Barcode == b.Barcode &&
		a.PriceMinor == b.PriceMinor && a.ProcurementMeasurements == b.ProcurementMeasurements &&
		a.PackagingOnly == b.PackagingOnly && a.Price == nil && b.Price == nil &&
		slices.Equal(a.Images, b.Images) && ((a.Channel.Gallery == nil && b.Channel.Gallery == nil) ||
		(a.Channel.Gallery != nil && b.Channel.Gallery != nil && slices.Equal(*a.Channel.Gallery, *b.Channel.Gallery)))
}
