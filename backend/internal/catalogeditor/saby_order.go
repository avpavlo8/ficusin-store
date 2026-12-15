package catalogeditor

import "slices"

// A read-only retry may compare an updated site order of the same files.
// Never use this exception for edits to the membership of a gallery.
func SabySiteOrder(r Request, ids RemoteIDs, current []string) bool {
	if len(current) < 2 || len(current) != len(r.Images) || slices.Equal(current, r.Images) ||
		r.ProductID <= 0 || r.VariantID <= 0 || r.ProcurementMeasurements || r.PackagingOnly || r.Price != nil ||
		r.Action != "update" && r.Action != "create" || ids.ProductID == "" || ids.OfferID == "" || ids.UUID == "" ||
		r.SabyID != "" && ids.ProductID != r.SabyID || r.ExistingID != "" && ids.ProductID != r.ExistingID ||
		r.Channel.Gallery != nil && !slices.Equal(*r.Channel.Gallery, r.Images) {
		return false
	}
	a, b := slices.Clone(r.Images), slices.Clone(current)
	slices.Sort(a)
	slices.Sort(b)
	return a[0] != "" && slices.Equal(a, b) && len(slices.Compact(a)) == len(a)
}
