package integration

import (
	"encoding/json"
	"testing"
)

func TestSabyRequestDriftOnlyAllowsReadbackOfSameContent(t *testing.T) {
	for _, test := range []struct {
		name                                              string
		legacy, alterOwned, corruptSnapshot, remoteChange bool
		allowed                                           bool
	}{
		{name: "frozen request after marketplace edit", allowed: true},
		{name: "legacy exact old schema", legacy: true, allowed: true},
		{name: "legacy different description", legacy: true, alterOwned: true},
		{name: "different description", alterOwned: true},
		{name: "modified snapshot", corruptSnapshot: true},
		{name: "remote title changed", remoteChange: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.SabyID = "update", "1101"
			prepared := prepareSabyEditorFixture(t, p, r)
			var native sabyEditorPublishState
			if err := json.Unmarshal(prepared.Native, &native); err != nil {
				t.Fatal(err)
			}
			if test.legacy {
				native.PreparedRequest = nil
			}
			prepared.Native, _ = json.Marshal(native)
			sent, err := p.Advance(t.Context(), "saby", r, prepared)
			if err != nil || sent.Progress.Stage != "verify" || f.updates != 1 {
				t.Fatalf("send: %+v %v", sent, err)
			}
			wb := "WB-only name"
			r.Marketplace.WB.Brand = &wb
			if test.alterOwned {
				r.Description += " edited"
			}
			if test.corruptSnapshot {
				native.PreparedRequest = json.RawMessage(`{}`)
				sent.Progress.Native, _ = json.Marshal(native)
			}
			if test.remoteChange {
				setSabyRecordField(f.card, "Name", "Другое название")
			}
			blocked, err := p.Advance(t.Context(), "saby", r, prepared)
			if err != nil || blocked.Status != "needs_attention" || f.updates != 1 {
				t.Fatalf("stale send: %+v %v", blocked, err)
			}
			verified, err := p.Advance(t.Context(), "saby", r, sent.Progress)
			if err != nil || (verified.Status == "synced") != test.allowed || !test.allowed && verified.Status != "needs_attention" || f.updates != 1 || f.creates != 0 {
				t.Fatalf("verify: %+v %v writes %d creates %d", verified, err, f.updates, f.creates)
			}
		})
	}
}
