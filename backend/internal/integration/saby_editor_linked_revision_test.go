package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestSabyEditorCreateIntentOnLinkedCardPreservesGallery(t *testing.T) {
	for _, scenario := range []string{"queued revision", "retry unsent save", "different request", "damaged receipt", "changed remote field", "different ID", "ambiguous send"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.ProductID, r.VariantID = "create", 11, 12
			r.Images = nil
			if scenario == "queued revision" {
				r.Description = ""
			}
			descriptionBefore, _ := json.Marshal(sabyRecordField(f.card, "Description"))
			old := r
			old.Name = "Старое название"
			ids := ce.RemoteIDs{ProductID: "1101", OfferID: "Xfixture", UUID: "0f56c2bd-2669-473f-9b94-875d521998a7"}
			progress, ok := ce.PendingPublicationProgress("saby", "created", old, r, ce.Progress{IDs: ids, Stage: "done", CreateAttempted: true})
			if !ok || progress.Stage != "hydrate" {
				t.Fatal("pending revision did not inherit the linked card")
			}
			gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
			gallery["d"] = []any{
				[]any{"manual-id", "/manual", "https://example.com/manual.jpg", "manual.jpg", "", nil, true, true, true, "", false, nil, "{}", true},
			}
			before, _ := json.Marshal(gallery)
			if scenario != "queued revision" {
				// Old hydrate skipped the gallery delta for create intents, even
				// after resolving an existing card. Reproduce its frozen payload.
				progress.Stage = "save"
				saved, err := p.Advance(context.Background(), "saby", r, progress)
				if err != nil || saved.Status != "queued" || saved.Progress.Stage != "send-save" {
					t.Fatalf("legacy prepare: %+v / %v", saved, err)
				}
				progress = saved.Progress
				switch scenario {
				case "different request":
					r.Name += " edited"
				case "damaged receipt":
					var n sabyEditorPublishState
					if err := json.Unmarshal(progress.Native, &n); err != nil {
						t.Fatal(err)
					}
					n.PreparedData = bytes.Replace(n.PreparedData, []byte(`"Name"`), []byte(`"WrongName"`), 1)
					progress.Native, _ = json.Marshal(n)
				case "changed remote field":
					setSabyRecordField(f.card, "Name", "Changed in Saby")
				case "different ID":
					r.ExistingID = "9999"
				case "ambiguous send":
					progress.Stage, progress.Ambiguous = "verify", true
				}
				requestRaw, _ := json.Marshal(r)
				progressRaw, _ := json.Marshal(progress)
				storedProblem := StoredSabySaveProblem(requestRaw, progressRaw, p.Client.priceListID)
				switch scenario {
				case "retry unsent save":
					if !strings.Contains(storedProblem, "замена галереи пустым списком") {
						t.Fatalf("read-only diagnosis missed the legacy empty-gallery receipt: %q", storedProblem)
					}
				case "ambiguous send":
					if storedProblem != "" {
						t.Fatalf("diagnosed a readback as an unsent save: %q", storedProblem)
					}
				}
				retry, err := p.Advance(context.Background(), "saby", r, progress)
				if err != nil || f.updates+f.creates+f.uploads != 0 {
					t.Fatalf("legacy save wrote to Saby: %+v / %v", retry, err)
				}
				if scenario != "retry unsent save" {
					reason := map[string]string{
						"different request":    "Задание сайта изменилось",
						"damaged receipt":      "Данные, подготовленные для СБИС, отличаются",
						"changed remote field": "Карточка СБИС изменилась после подготовки",
						"different ID":         "Идентификатор карточки СБИС отличается",
						"ambiguous send":       sabyEditorGalleryMismatch,
					}[scenario]
					if scenario != "ambiguous send" && scenario != "changed remote field" && !strings.Contains(storedProblem, reason) {
						t.Fatalf("read-only diagnosis missed mismatch: %q", storedProblem)
					}
					if retry.Status != "needs_attention" || !strings.Contains(retry.Message, reason) {
						t.Fatalf("mismatch was not identified: %+v", retry)
					}
					return
				}
				if retry.Status != "queued" || retry.Progress.Stage != "hydrate" || retry.Progress.IDs != ids {
					t.Fatalf("did not rebuild against the same card: %+v", retry)
				}
				progress = retry.Progress
			}
			result := driveSabyEditorFixture(t, p, r, progress)
			after, _ := json.Marshal(sabyRecordField(f.card, "ImageData"))
			if r.Description == "" {
				descriptionAfter, _ := json.Marshal(sabyRecordField(f.card, "Description"))
				if f.wroteDescription || !bytes.Equal(descriptionBefore, descriptionAfter) {
					t.Fatal("empty draft description overwrote existing Saby text")
				}
			}
			if result.Status != "synced" || result.Progress.IDs.ProductID != ids.ProductID ||
				f.creates != 0 || f.updates != 1 || f.uploads != 0 || !bytes.Equal(before, after) ||
				sabyRecordField(f.card, "Name") != r.Name {
				t.Fatalf("linked revision did not update the existing card and preserve the gallery: %+v", result)
			}
		})
	}
}
