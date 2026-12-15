package integration

import (
	"encoding/json"
	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"testing"
)

func TestSabyResumesTemporaryUploadOnlyAfterCheckedRetry(t *testing.T) {
	for _, tc := range []string{"resume", "automatic", "already finished", "changed identity", "prepared update", "changed photo"} {
		t.Run(tc, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.ProductID, r.VariantID = "create", 88, 89
			var s ce.Progress
			for step := 0; step < 8 && f.uploads == 0; step++ {
				if s.Stage == "create" {
					s.CreateAttempted = true
				}
				res, err := p.Advance(t.Context(), "saby", r, s)
				if err != nil || res.Status != "queued" {
					t.Fatalf("prepare %v %+v", err, res)
				}
				s = res.Progress
			}
			s.Stage, s.Ambiguous = "saby-check-media", true
			switch tc {
			case "automatic":
				s.Stage = "media-unknown"
			case "already finished":
				setSabyRecordField(f.card, "IsDraft", false)
			case "changed identity":
				setSabyRecordField(f.card, "Number", "Xother")
			case "prepared update":
				var n sabyEditorPublishState
				_ = json.Unmarshal(s.Native, &n)
				n.PreparedID = s.IDs.ProductID
				s.Native, _ = json.Marshal(n)
			case "changed photo":
				r.Images[0] = "https://images.example.test/c.png"
			}
			result := driveSabyEditorFixture(t, p, r, s)
			if tc == "resume" {
				if result.Status != "created" || f.creates != 1 || f.uploads != 2 || f.updates != 1 {
					t.Fatalf("resume %+v", result)
				}
			} else if result.Status != "needs_attention" || f.creates != 1 || f.uploads != 1 || f.updates != 0 {
				t.Fatalf("unsafe resume %+v", result)
			}
		})
	}
}

func TestSabyLegacyNativeContentReadback(t *testing.T) {
	for _, tc := range []string{"update", "create", "ordered photos", "different description", "different photo", "different barcode", "different UUID", "different remote name", "duplicate diameter"} {
		t.Run(tc, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.ProductID, r.VariantID = "update", 88, 89
			if tc == "create" {
				r.Action = "create"
			} else {
				r.ExistingID, r.SabyID = "1101", "1101"
			}
			if tc == "ordered photos" || tc == "different photo" {
				r.Channel.Gallery = &r.Images
			}
			if tc == "duplicate diameter" {
				r.Name = "Орхидея D12 Микс D12"
			}
			prepared := prepareSabyEditorFixture(t, p, r)
			sent, e := p.Advance(t.Context(), "saby", r, prepared)
			if e != nil || sent.Progress.Stage != "verify" {
				t.Fatalf("send %+v %v", sent, e)
			}
			var n sabyEditorPublishState
			_ = json.Unmarshal(sent.Progress.Native, &n)
			n.PreparedRequest = nil
			sent.Progress.Native, _ = json.Marshal(n)
			r.Marketplace.Name = "Revamped marketplace fields"
			want := "needs_attention"
			switch tc {
			case "create":
				want = "created"
			case "ordered photos", "update":
				want = "synced"
			case "different description":
				r.Description += " changed"
			case "different photo":
				r.Images[0] = "https://images.example.test/c.png"
			case "different barcode":
				r.Barcode = "2000000000022"
			case "different UUID":
				sent.Progress.IDs.UUID = "00000000-0000-4000-8000-000000000001"
			case "different remote name":
				setSabyRecordField(f.card, "Name", "Другое название")
			case "duplicate diameter":
				setSabyRecordField(f.card, "Name", "Орхидея D12 Микс")
				want = "synced"
			}
			prepared.Native = sent.Progress.Native
			blocked, e := p.Advance(t.Context(), "saby", r, prepared)
			if e != nil || blocked.Status != "needs_attention" {
				t.Fatal("stale send allowed")
			}
			writes := f.creates + f.uploads + f.updates
			result, e := p.Advance(t.Context(), "saby", r, sent.Progress)
			if e != nil || result.Status != want || f.updates != 1 || f.creates+f.uploads+f.updates != writes {
				t.Fatalf("got %s, expected %s, %v %s", result.Status, want, e, result.Message)
			}
		})
	}
}

func TestSabyLegacyAmbiguousPhotoPreservesBothRowsAndCover(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Action, r.SabyID = "update", "1101"
	old := "https://images.example.test/old.jpg"
	gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
	row := func(id, url string, master bool) []any {
		return []any{id, "/" + id, url, id + ".png", "Native " + id, nil, master, true, true, "", false, nil, "{}", true}
	}
	gallery["d"] = []any{row("a", old, true), row("b", old, false), row("c", r.Images[0], false)}
	r.Images = r.Images[:1]
	progress := ce.Progress{SitePhotos: &ce.SitePhotoBaseline{Before: []string{old}}}
	result := driveSabyEditorFixture(t, f.publisher(), r, progress)
	if result.Status != "synced" || f.uploads != 0 || f.updates != 1 {
		t.Fatalf("got %s, %s", result.Status, result.Message)
	}
	images := sabyRecordField(f.card, "ImageData").(map[string]any)["d"].([]any)
	if len(images) != 3 || images[0].([]any)[0] != "a" || images[0].([]any)[6] != true || images[1].([]any)[0] != "b" || images[2].([]any)[0] != "c" {
		t.Fatal("seller gallery changed")
	}
}

func TestSabyTemporaryIDChangeRequiresSameOrderAndCover(t *testing.T) {
	for _, tc := range []string{"new IDs", "swapped IDs", "swapped URLs", "wrong cover", "duplicate ID"} {
		t.Run(tc, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.SabyID = "update", "1101"
			r.Channel.Gallery = &r.Images
			prepared := prepareSabyEditorFixture(t, p, r)
			sent, e := p.Advance(t.Context(), "saby", r, prepared)
			if e != nil || sent.Progress.Stage != "verify" {
				t.Fatalf("send %+v %v", sent, e)
			}
			sent.Progress.Checks = 3
			rows := sabyRecordField(f.card, "ImageData").(map[string]any)["d"].([]any)
			a, b := rows[0].([]any), rows[1].([]any)
			a[0], a[2] = "new-a", r.Images[0]
			b[0], b[2] = "new-b", r.Images[1]
			switch tc {
			case "swapped IDs":
				a[0], b[0] = "image-2", "image-1"
			case "swapped URLs":
				a[2], b[2] = b[2], a[2]
			case "wrong cover":
				a[6], b[6] = false, true
			case "duplicate ID":
				b[0] = a[0]
			}
			result, e := p.Advance(t.Context(), "saby", r, sent.Progress)
			if e != nil || (result.Status == "synced") != (tc == "new IDs") || f.updates != 1 {
				t.Fatalf("%v %s %s", e, result.Status, result.Message)
			}
		})
	}
}
