package integration

import (
	"encoding/json"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestSabyCurrentReadProvesActualFieldsWithoutWriting(t *testing.T) {
	for _, tc := range []string{"same destination", "legacy", "created", "finalized media", "wrong price", "wrong folder", "wrong label", "missing EAN", "description differs", "photos reversed", "cover moved", "changed variant", "corrupt original", "changed UUID", "draft"} {
		t.Run(tc, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.ProductID, r.VariantID = "update", 103, 104
			if tc == "created" || tc == "finalized media" || tc == "wrong price" {
				r.Action = "create"
			} else {
				r.ExistingID, r.SabyID = "1101", "1101"
			}
			r.Channel.Gallery = &r.Images
			f.ignoreBasePrice = tc == "wrong price"
			prepared := prepareSabyEditorFixture(t, p, r)
			sent, e := p.Advance(t.Context(), "saby", r, prepared)
			if e != nil || sent.Progress.Stage != "verify" {
				t.Fatalf("send: %+v %v", sent, e)
			}
			s := sent.Progress
			s.Ambiguous = true
			var n sabyEditorPublishState
			if err := json.Unmarshal(s.Native, &n); err != nil {
				t.Fatal(err)
			}
			r.Name = "Новое название D13"
			setSabyRecordField(f.card, "Name", r.Name)
			setSabyRecordField(f.card, "NameBase", r.Name)
			rows := sabyRecordField(f.card, "ImageData").(map[string]any)["d"].([]any)
			a, b := rows[0].([]any), rows[1].([]any)
			a[2], b[2] = r.Images[0], r.Images[1]
			want := "needs_attention"
			var reason string
			switch tc {
			case "same destination":
				want = "synced"
			case "legacy":
				n.PreparedRequest = nil
				want = "synced"
			case "created":
				want = "created"
			case "finalized media":
				n = sabyEditorPublishState{Created: true}
				s.Stage = "saby-check-media"
				want = "created"
			case "wrong price":
				reason = "основная цена"
			case "wrong folder":
				setSabyRecordField(f.card, "Folder", 991)
				reason = "Folder"
			case "wrong label":
				setSabyRecordField(f.card, "NameBase", "Похожее название")
				reason = "базовое название"
			case "missing EAN":
				sabyRecordField(f.card, "CodeList").(map[string]any)["d"] = []any{}
				reason = "EAN-13"
			case "description differs":
				r.Description += "!"
				reason = "описание"
			case "photos reversed":
				a[2], b[2] = b[2], a[2]
				reason = "фото сайта №2"
			case "cover moved":
				a[6], b[6] = false, true
				reason = "обложка"
			case "changed variant":
				r.VariantID++
				reason = "другой карточке"
			case "corrupt original":
				n.PreparedRequest = json.RawMessage("{}")
				reason = "копия задания"
			case "changed UUID":
				s.IDs.UUID = "00000000-0000-4000-8000-000000000001"
				reason = "UUID"
			case "draft":
				setSabyRecordField(f.card, "IsDraft", true)
				reason = "черновика"
			}
			s.Native, _ = json.Marshal(n)
			writes := f.creates + f.uploads + f.updates
			result, e := p.Advance(t.Context(), "saby", r, s)
			if e != nil || result.Status != want || writes != f.creates+f.uploads+f.updates || !strings.Contains(result.Message, reason) {
				t.Fatalf("want %s (%s), got %s (%s) %v", want, reason, result.Status, result.Message, e)
			}
			if want != "needs_attention" && (result.Progress.Stage != "done" || result.Progress.Ambiguous || result.Progress.IDs.ImageCount != 2) {
				t.Fatal("incomplete confirmation")
			}
		})
	}
}

func TestSabyResumeDraftOnlyReusesConfirmedPrefix(t *testing.T) {
	for _, tc := range []string{"already attached", "unrecognized photo", "changed name", "different cover", "foreign draft"} {
		t.Run(tc, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.ProductID, r.VariantID, r.Action = 88, 89, "create"
			r.Channel.Gallery = &r.Images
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
			row := []any{"attached", "/photo", r.Images[0], "f.png", "Live", nil, true, true, true, "", false, nil, "{}", true}
			switch tc {
			case "unrecognized photo":
				row[2] = r.Images[1]
			case "changed name":
				setSabyRecordField(f.card, "Name", "Другой товар")
			case "different cover":
				row[6] = false
			case "foreign draft":
				s.IDs.OfferID = "Xforeign"
			}
			sabyRecordField(f.card, "ImageData").(map[string]any)["d"] = []any{row}
			result := driveSabyEditorFixture(t, p, r, s)
			if tc == "already attached" {
				if result.Status != "created" || f.creates != 1 || f.uploads != 2 || f.updates != 1 {
					t.Fatalf("failed resume %s", result.Message)
				}
				rows := sabyRecordField(f.card, "ImageData").(map[string]any)["d"].([]any)
				if len(rows) != 2 || rows[0].([]any)[0] != "attached" {
					t.Fatal("draft photo lost")
				}
			} else if result.Status != "needs_attention" || f.creates != 1 || f.uploads != 1 || f.updates != 0 {
				t.Fatalf("unexpected replay %s", result.Message)
			}
		})
	}
}
