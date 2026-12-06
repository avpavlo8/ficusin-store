package integration

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

func TestSabyOrderedSiteGallery(t *testing.T) {
	const a, b = "https://images.example.test/a.png", "https://images.example.test/b.png"
	for _, tc := range []struct {
		name                      string
		wanted                    []string
		locked, create, lostReply bool
		wantIDs                   []string
		uploads                   int
	}{
		{name: "reorder and remove extra", wanted: []string{b, a}, wantIDs: []string{"b", "a"}},
		{name: "interleave fresh upload", wanted: []string{b, "https://images.example.test/c.png", a}, uploads: 1, wantIDs: []string{"b", "image-1", "a"}},
		{name: "clear", wanted: []string{}, wantIDs: []string{}},
		{name: "protected extra", wanted: []string{a}, locked: true},
		{name: "created native draft", wanted: []string{b, a}, create: true, wantIDs: []string{"b", "a"}},
		{name: "lost reply", wanted: []string{a}, lostReply: true, wantIDs: []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			r := sabyEditorRequestFixture()
			if !tc.create {
				r.Action, r.SabyID = "update", "1101"
			}
			r.Images = tc.wanted
			r.Channel.Gallery = &r.Images
			f.lostUpdate = tc.lostReply
			row := func(id, url string, master, editable bool) []any {
				return []any{id, "/" + id, url, id + ".png", "Native " + id, nil, master, editable, editable, "", false, nil, "{}", true}
			}
			gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
			gallery["d"] = []any{row("extra", "https://images.example.test/extra.jpg", true, !tc.locked), row("a", a, false, true), row("b", b, false, true)}
			res := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
			if tc.locked {
				if res.Status != "needs_attention" || f.updates != 0 {
					t.Fatalf("protected photo: %+v, writes %d", res, f.updates)
				}
				return
			}
			if (res.Status != "created" && res.Status != "synced") || f.updates != 1 || f.uploads != tc.uploads {
				t.Fatalf("result %+v writes %d uploads %d", res, f.updates, f.uploads)
			}
			raw, _ := json.Marshal(sabyRecordField(f.card, "ImageData"))
			set, err := parseSabyEditorNativeRecordSet(raw)
			if err != nil || len(set.rows) != len(tc.wantIDs) {
				t.Fatalf("gallery=%s, %v", raw, err)
			}
			for i, id := range tc.wantIDs {
				var got string
				var master bool
				_ = json.Unmarshal(set.cell(i, "id"), &got)
				_ = json.Unmarshal(set.cell(i, "isMaster"), &master)
				if got != id || master != (i == 0) {
					t.Fatalf("wrong order or cover: %s", raw)
				}
			}
		})
	}
}

func TestSabyOrderedGalleryDoesNotOverwriteConcurrentChange(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	p := f.publisher()
	r := sabyEditorRequestFixture()
	r.Action, r.SabyID = "update", "1101"
	r.Channel.Gallery = &r.Images
	state := prepareSabyEditorFixture(t, p, r)
	gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
	gallery["d"] = []any{[]any{"manual-after", "/manual", "https://images.example.test/manual.png", "doc.png", "Manual", nil, true, true, true, "", false, nil, "{}", true}}
	res, err := p.Advance(t.Context(), "saby", r, state)
	if err != nil || res.Status != "needs_attention" || f.updates != 0 {
		t.Fatalf("concurrent update overwritten: %v %+v", err, res)
	}
}

func TestSabyOrderedUpdateIncludesThirtyFirstSiteImage(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Action, r.SabyID = "update", "1101"
	r.Images = make([]string, 31)
	rows := make([]any, 31)
	for i := range rows {
		id := strconv.Itoa(i + 1)
		source := "https://images.example.test/" + id + ".png"
		r.Images[len(rows)-i-1] = source
		rows[i] = []any{id, "/" + id, source, id + ".png", "Native", nil, i == 0, true, true, "", false, nil, "{}", true}
	}
	r.Channel.Gallery = &r.Images
	sabyRecordField(f.card, "ImageData").(map[string]any)["d"] = rows
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "synced" || result.Progress.IDs.ImageCount != 31 || f.uploads != 0 {
		t.Fatalf("31-photo transfer: %#v", result)
	}
	gallery, _ := json.Marshal(sabyRecordField(f.card, "ImageData"))
	set, err := parseSabyEditorNativeRecordSet(gallery)
	if err != nil || len(set.rows) != 31 || string(set.cell(0, "id")) != `"31"` || string(set.cell(30, "id")) != `"1"` {
		t.Fatalf("gallery order: %s (%v)", gallery, err)
	}
}

func TestSabyDuplicateRowsPreferProtectedSlotAcrossSaves(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	p := f.publisher()
	r := sabyEditorRequestFixture()
	r.Action, r.SabyID = "update", "1101"
	r.Channel.Gallery = &r.Images
	row := func(id, url string, master, editable bool) []any {
		return []any{id, "/" + id, url, id + ".png", "Native " + id, nil, master, editable, editable, "", false, nil, "{}", true}
	}
	gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
	gallery["d"] = []any{row("duplicate-of-b", r.Images[1], true, true), row("protected-b", r.Images[1], false, false), row("a", r.Images[0], false, true)}
	for save := 1; save <= 2; save++ {
		result := driveSabyEditorFixture(t, p, r, ce.Progress{})
		if result.Status != "synced" || f.uploads != 0 || f.updates != save {
			t.Fatalf("save %d: %+v uploads %d", save, result, f.uploads)
		}
		raw, _ := json.Marshal(sabyRecordField(f.card, "ImageData"))
		set, err := parseSabyEditorNativeRecordSet(raw)
		if err != nil || len(set.rows) != 2 || string(set.cell(0, "id")) != `"a"` || string(set.cell(0, "isMaster")) != "true" || string(set.cell(1, "id")) != `"protected-b"` {
			t.Fatalf("save %d duplicated or moved protected row: %s (%v)", save, raw, err)
		}
	}
}

func TestSabyOptionalPhotoComparisonUsesOneDeadline(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	p := f.publisher()
	r := sabyEditorRequestFixture()
	gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
	gallery["d"] = []any{[]any{"old", "/old", "https://images.example.test/old.png", "old.png", "Old", nil, true, true, true, "", false, nil, "{}", true}}
	raw, _ := json.Marshal(f.card)
	card, err := parseSabyEditorNativeRecord(raw)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	p.ImageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		reads++
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 3*time.Second {
			t.Fatal("optional matching without bounded deadline")
		}
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	plan, err := p.sabyOrderedGallery(t.Context(), card, r.Images)
	if err != nil || reads != 1 || !slices.Equal(plan.Added, r.Images) {
		t.Fatalf("unavailable preview: reads=%d plan=%+v err=%v", reads, plan, err)
	}
}
