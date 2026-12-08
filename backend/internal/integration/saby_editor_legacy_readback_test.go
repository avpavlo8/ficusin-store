package integration

import (
	"encoding/json"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestSabyLegacyTextReadbackReleasesPendingWithoutClaimingImagesOrPrices(t *testing.T) {
	for _, scenario := range []string{"confirmed", "same request hash", "description mismatch", "wrong UUID", "malformed hash", "altered native payload", "additional field", "unsent"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.SabyID, r.ExistingID = "update", "1101", "1101"
			r.ProductID, r.VariantID = 92, 93
			for len(r.Images) < 8 {
				r.Images = append(r.Images, "https://images.example.test/d17.jpg")
			}
			raw, _ := json.Marshal(f.card)
			live, err := parseSabyEditorNativeRecord(raw)
			if err != nil {
				t.Fatal(err)
			}
			// The old publisher only submitted these native fields. Eight
			// site URLs and a price still appeared in its shared job payload.
			fields := map[string]json.RawMessage{}
			for _, key := range []string{"Name", "NameBase", "Category", "Description"} {
				fields[key] = live.value(key)
			}
			if scenario == "additional field" {
				fields["CodeList"] = live.value("CodeList")
			}
			prepared, err := live.selectFields(fields)
			if err != nil {
				t.Fatal(err)
			}
			native := sabyEditorPublishState{PreparedData: prepared, PreparedHash: sabyEditorPayloadHash(prepared), PreparedID: "1101",
				PreparedRequestHash: "json-v1:" + strings.Repeat("a", 64), PreparedBaseHash: sabyEditorPayloadHash(prepared)}
			if scenario == "same request hash" {
				data, _ := json.Marshal(r)
				native.PreparedRequestHash = sabyEditorPayloadHash(data)
			}
			uuid, _ := live.scalarString("Identifier")
			offer, _ := live.scalarString("Number")
			state := ce.Progress{Stage: "verify", Ambiguous: true, CreateAttempted: true, IDs: ce.RemoteIDs{ProductID: "1101", UUID: uuid, OfferID: offer},
				SitePhotos: &ce.SitePhotoBaseline{Before: []string{"https://images.example.test/verified-before.jpg"}}}
			setSabyRecordField(f.card, "IsDraft", false)
			switch scenario {
			case "description mismatch":
				desc, _ := sabyEditorDescription("Другое описание")
				var value any
				_ = json.Unmarshal(desc, &value)
				setSabyRecordField(f.card, "Description", value)
			case "wrong UUID":
				state.IDs.UUID = "00000000-0000-4000-8000-000000000001"
			case "malformed hash":
				native.PreparedRequestHash = "unknown"
			case "altered native payload":
				native.PreparedHash = "json-v1:" + strings.Repeat("b", 64)
			case "unsent":
				state.Stage = "send-save"
			}
			state.Native, _ = json.Marshal(native)
			result, err := p.Advance(t.Context(), "saby", r, state)
			if err != nil || f.creates+f.uploads+f.updates != 0 {
				t.Fatalf("readback wrote to vendor: %+v %v", result, err)
			}
			if scenario != "confirmed" && scenario != "same request hash" {
				if result.Status != "needs_attention" {
					t.Fatalf("unproven fields accepted: %+v", result)
				}
				return
			}
			if result.Progress.Stage != ce.SabyVerifiedText || result.Status != "synced" || result.Progress.Ambiguous || result.Progress.IDs.ImageCount != 0 {
				t.Fatalf("legacy result: %+v", result)
			}
			next := r
			next.PriceMinor += 64000
			follow, ok := ce.PendingPublicationProgress("saby", result.Status, r, next, result.Progress)
			if !ok || follow.Stage != "hydrate" {
				t.Fatalf("pending revision not released: %+v", follow)
			}
			if ce.CarrySitePhotos("saby", result.Status, r, next, result.Progress) != state.SitePhotos {
				t.Fatal("unpublished gallery claimed as a new baseline")
			}
		})
	}
}
