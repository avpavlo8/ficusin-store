package integration

import (
	"bytes"
	"encoding/json"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func retainedSabyEANFixture(t *testing.T) (*sabyEditorNativeFixture, ce.Request) {
	t.Helper()
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.ProductID, r.VariantID, r.Images, r.Barcode = 99, 11417, nil, "2000000000725"
	r.Action, r.SabyID, r.ExistingID = "update", "3898", "3898"
	r.SabyUUID = "23a677f8-daa4-4d28-8a93-0ca4d44d168c"
	setSabyRecordField(f.card, "Id", float64(3898))
	setSabyRecordField(f.card, "Number", "X847471388")
	setSabyRecordField(f.card, "Identifier", r.SabyUUID)
	codes := sabyRecordField(f.card, "CodeList").(map[string]any)
	codes["d"] = []any{[]any{float64(-1), "X847471388", float64(-1), nil, nil, nil, nil}, []any{float64(2), "2000000008349", float64(2), nil, nil, nil, nil}}
	return f, r
}

func TestSabyRetainedEANOnlyVerifiesSellerCode(t *testing.T) {
	f, r := retainedSabyEANFixture(t)
	p := f.publisher()
	original, _ := json.Marshal(sabyRecordField(f.card, "CodeList"))
	s := prepareSabyEditorFixture(t, p, r)
	var n sabyEditorPublishState
	if err := json.Unmarshal(s.Native, &n); err != nil {
		t.Fatal(err)
	}
	var saved ce.Request
	if err := json.Unmarshal(n.PreparedRequest, &saved); err != nil || saved.Barcode != "2000000000725" {
		t.Fatal("request changed")
	}
	record, err := parseSabyEditorNativeRecord(n.PreparedData)
	if err != nil || record.value("CodeList") != nil {
		t.Fatal("sent CodeList")
	}
	res := driveSabyEditorFixture(t, p, r, s)
	current, _ := json.Marshal(sabyRecordField(f.card, "CodeList"))
	if !bytes.Equal(current, original) || res.Status != "synced" || res.Progress.IDs.Barcode != "2000000008349" || f.updates != 1 || f.creates != 0 {
		t.Fatalf("invalid result %s %s", res.Status, res.Message)
	}
	// Recover a lost media reply on an already finalized card without writing.
	r.Action, r.SabyID, r.ExistingID = "create", "", ""
	s = ce.Progress{IDs: res.Progress.IDs, CreateAttempted: true, Stage: "saby-check-media", Native: json.RawMessage(`{"created":true}`)}
	sabyRecordField(f.card, "PriceData").(map[string]any)["d"].([]any)[0].([]any)[2] = 1490.99
	f.basePrices["d"].([]any)[0].([]any)[2] = 1490.99
	res = driveSabyEditorFixture(t, p, r, s)
	if res.Status != "created" || res.Progress.IDs.Barcode != "2000000008349" || f.creates+f.uploads+f.updates != 1 {
		t.Fatalf("lost reply %s %s", res.Status, res.Message)
	}
}

func TestSabyRetainedEANFailsClosed(t *testing.T) {
	for _, tc := range []string{"wrong variant", "wrong site EAN", "wrong number", "wrong UUID", "wrong ID", "unknown remote EAN", "wrong type", "duplicate", "site code present", "lost before send", "stale send", "unlinked"} {
		t.Run(tc, func(t *testing.T) {
			f, r := retainedSabyEANFixture(t)
			p := f.publisher()
			codes := sabyRecordField(f.card, "CodeList").(map[string]any)
			row := codes["d"].([]any)[1].([]any)
			var s ce.Progress
			switch tc {
			case "wrong variant":
				r.VariantID++
			case "wrong site EAN":
				r.Barcode = "2000000000015"
			case "wrong number":
				setSabyRecordField(f.card, "Number", "Xother")
			case "wrong UUID":
				r.SabyUUID = "00000000-0000-4000-8000-000000000001"
				setSabyRecordField(f.card, "Identifier", r.SabyUUID)
			case "wrong ID":
				r.SabyID, r.ExistingID = "1101", "1101"
				setSabyRecordField(f.card, "Id", float64(1101))
			case "unknown remote EAN":
				row[1] = "2000000000015"
			case "wrong type":
				row[2] = float64(1)
			case "duplicate":
				codes["d"] = append(codes["d"].([]any), row)
			case "site code present":
				codes["d"] = append(codes["d"].([]any), []any{float64(3), r.Barcode, float64(2), nil, nil, nil, nil})
			case "lost before send":
				s = prepareSabyEditorFixture(t, p, r)
				row[1] = "2000000000015"
			case "stale send":
				s = prepareSabyEditorFixture(t, p, r)
				var n sabyEditorPublishState
				_ = json.Unmarshal(s.Native, &n)
				raw, _ := json.Marshal(f.card)
				card, _ := parseSabyEditorNativeRecord(raw)
				n.PreparedData, _ = card.selectFields(map[string]json.RawMessage{"CodeList": card.value("CodeList")})
				n.PreparedHash = sabyEditorPayloadHash(n.PreparedData)
				n.PreparedBaseHash, _ = sabyEditorBaselineHash(card, n.PreparedData)
				s.Native, _ = json.Marshal(n)
			case "unlinked":
				r.SabyID, r.ExistingID, r.Action = "", "", "create"
			}
			res := driveSabyEditorFixture(t, p, r, s)
			if res.Status != "needs_attention" || f.creates+f.updates+f.uploads != 0 {
				t.Fatalf("sent unsafe update %s %s", res.Status, res.Message)
			}
		})
	}
}

func TestSabyUnrelatedVariantKeepsNormalSiteEAN(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Action, r.VariantID, r.SabyID, r.ExistingID, r.Barcode = "update", 223, "1101", "1101", "2000000000725"
	res := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if res.Status != "synced" || res.Progress.IDs.Barcode != r.Barcode || f.updates != 1 {
		t.Fatal("unrelated card changed barcode policy")
	}
}
