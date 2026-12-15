package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"testing"
)

func TestSabyDisplayedOrderRequiresUniquePhotoContent(t *testing.T) {
	for _, tc := range []string{"master last", "stale ids", "other cover", "permuted", "duplicate content", "missing master", "two masters", "draft"} {
		t.Run(tc, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Images = append(r.Images, "https://images.example.test/c.png")
			files := map[string][]byte{}
			for i, key := range []string{"a", "b", "c"} {
				img := image.NewRGBA(image.Rect(0, 0, 80, 80))
				for y := 0; y < 80; y++ {
					for x := 0; x < 80; x++ {
						img.SetRGBA(x, y, color.RGBA{R: byte(50*i + x), G: byte(y), B: byte(x + y), A: 255})
					}
				}
				var buf bytes.Buffer
				if e := png.Encode(&buf, img); e != nil {
					t.Fatal(e)
				}
				files["/"+key+".png"] = buf.Bytes()
			}
			if tc == "duplicate content" {
				files["/b.png"] = files["/a.png"]
			}
			reads := 0
			p.ImageClient = &http.Client{Transport: flowwowRoundTrip(func(req *http.Request) (*http.Response, error) {
				reads++
				file := files[req.URL.Path]
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(file)), ContentLength: int64(len(file))}, nil
			})}
			row := func(id, key string, master bool) []any {
				return []any{id, "/" + key, "https://disk.sbis.ru/" + key + ".png", key + ".png", "Native", nil, master, true, true, "", false, nil, "{}", true}
			}
			a, b, c := row("c", "a", true), row("a", "b", false), row("b", "c", false)
			rows := []any{b, c, a}
			switch tc {
			case "stale ids":
				rows = []any{a, b, c}
			case "other cover":
				rows = []any{a, c, b}
				a[6] = false
				b[6] = true
			case "permuted":
				rows = []any{c, b, a}
			case "missing master":
				a[6] = false
			case "two masters":
				c[6] = true
			case "draft":
				setSabyRecordField(f.card, "IsDraft", true)
			}
			sabyRecordField(f.card, "ImageData").(map[string]any)["d"] = rows
			raw, _ := json.Marshal(f.card)
			card, err := parseSabyEditorNativeRecord(raw)
			if err != nil {
				t.Fatal(err)
			}
			known := []string{"a", "b", "c"}
			err = p.sabyPhotoPositions(context.Background(), card, r.Images, known)
			ok := tc == "master last" || tc == "stale ids"
			if (err == nil) != ok || ok && reads != 6 {
				t.Fatalf("photo proof %v, reads %d", err, reads)
			}
			if f.updates+f.creates+f.uploads != 0 {
				t.Fatal("verification mutated gallery")
			}
		})
	}
}

func TestSabyReadCurrentDescriptionOnlyWithFullProof(t *testing.T) {
	for _, tc := range []string{"corrected", "stale receipt", "other image", "description differs", "old text", "new unsent"} {
		t.Run(tc, func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action, r.ProductID, r.VariantID, r.ExistingID, r.SabyID = "update", 103, 104, "1101", "1101"
			corrected := r.Description
			r.Description += "ыв"
			prepared := prepareSabyEditorFixture(t, p, r)
			sent, e := p.Advance(t.Context(), "saby", r, prepared)
			if e != nil || sent.Progress.Stage != "verify" {
				t.Fatal(e)
			}
			s := sent.Progress
			s.CurrentSabyDescription = corrected
			if tc == "description differs" {
				corrected += " другой текст"
			}
			if tc == "old text" {
				corrected = r.Description
			}
			desc, _ := sabyEditorDescription(corrected)
			setSabyRecordField(f.card, "Description", desc)
			rows := sabyRecordField(f.card, "ImageData").(map[string]any)["d"].([]any)
			for i, row := range rows {
				row.([]any)[2] = r.Images[i]
			}
			if tc == "other image" {
				rows[0].([]any)[2] = r.Images[1]
			}
			if tc == "stale receipt" {
				r.Description += " прежнее изменение"
			}
			if tc == "new unsent" {
				s.Stage = "send-save"
				r.Description = corrected
			}
			result, e := p.Advance(t.Context(), "saby", r, s)
			if e != nil || (result.Status == "synced") != (tc == "corrected" || tc == "stale receipt") || f.updates != 1 || f.creates != 0 {
				t.Fatalf("unexpected result %s %s %v", result.Status, result.Message, e)
			}
		})
	}
}
