package catalogeditor

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSabyCurrentDescriptionOnlyForSamePendingTarget(t *testing.T) {
	r := Request{Action: "update", ProductID: 21, VariantID: 22, ExistingID: "123", Description: "старый текст"}
	ids := RemoteIDs{ProductID: "123", OfferID: "X123", UUID: "uuid"}
	const site = "исправленный текст"
	if !allowsSabyDescription(r, ids, site, nil) || allowsSabyDescription(r, ids, "", nil) || allowsSabyDescription(r, ids, site, []byte("bad")) {
		t.Fatal("unproven current text")
	}
	for _, tc := range []string{"same", "other product", "variant", "id", "uuid", "code", "description", "packaging", "measurements"} {
		t.Run(tc, func(t *testing.T) {
			n := r
			n.Description = site
			switch tc {
			case "other product":
				n.ProductID++
			case "variant":
				n.VariantID++
			case "id":
				n.SabyID = "987"
			case "uuid":
				n.SabyUUID = "wrong"
			case "code":
				n.Saby.ExistingCode = "wrong"
			case "description":
				n.Description += "!"
			case "packaging":
				n.PackagingOnly = true
			case "measurements":
				n.ProcurementMeasurements = true
			}
			raw, _ := json.Marshal(n)
			if allowsSabyDescription(r, ids, site, raw) != (tc == "same") {
				t.Fatal("unexpected comparison target")
			}
		})
	}
	raw, _ := json.Marshal(Progress{CurrentSabyDescription: site})
	if bytes.Contains(raw, []byte(site)) {
		t.Fatal("current description persisted")
	}
}
