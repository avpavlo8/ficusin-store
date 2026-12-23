package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

type sabyEditorImageRoundTrip struct{}

func (sabyEditorImageRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 32)...)
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(png)), Request: r}, nil
}

type sabyEditorNativeFixture struct {
	t                                      *testing.T
	server                                 *httptest.Server
	card                                   map[string]any
	basePrices                             map[string]any
	ignoreBasePrice, ignoreConfiguredPrice bool
	emptyDescriptionReadback               bool
	wroteDescription                       bool
	creates, updates, uploads, reads       int
	lostCreate, lostUpdate                 bool
}

func newSabyEditorNativeFixture(t *testing.T) *sabyEditorNativeFixture {
	f := &sabyEditorNativeFixture{t: t}
	native := func(fields []string, types []any, values []any) map[string]any {
		schema := []any{}
		for i, name := range fields {
			schema = append(schema, map[string]any{"n": name, "t": types[i]})
		}
		return map[string]any{"_type": "record", "s": schema, "d": values}
	}
	codes := native([]string{"Id", "Code", "Type", "Packing", "PartyCode", "AccountCode", "Order"}, []any{"Число целое", "Строка", "Число целое", "JSON-объект", "Строка", "JSON-объект", "Число целое"}, []any{})
	codes["_type"] = "recordset"
	codes["d"] = []any{[]any{float64(-1), "Xfixture", float64(-1), nil, nil, nil, nil}}
	prices := native([]string{"Id", "PriceList", "Price", "CanEdit", "MeasureUnit", "IsUpdated"}, []any{"Строка", "Число целое", map[string]any{"n": "Деньги", "p": 2}, "Логическое", "Строка", "Логическое"}, []any{})
	prices["_type"] = "recordset"
	prices["d"] = []any{[]any{"6_base", float64(6), float64(100), true, nil, nil}}
	baseJSON, _ := json.Marshal(prices)
	json.Unmarshal(baseJSON, &f.basePrices)
	f.basePrices["d"] = []any{[]any{"None_base", nil, nil, true, nil, nil}}
	imageFields := []string{"id", "url", "fullUrl", "fileName", "title", "size", "isMaster", "canDelete", "canEdit", "UrlVideo", "isMarketImage", "marketImageId", "coords", "readFromDisk"}
	imageTypes := []any{"Строка", "Строка", "Строка", "Строка", "Строка", "Число целое", "Логическое", "Логическое", "Логическое", "Строка", "Логическое", "Число целое", "Строка", "Логическое"}
	images := native(imageFields, imageTypes, []any{})
	images["_type"] = "recordset"
	images["d"] = []any{}
	f.card = native([]string{"Id", "Folder", "Category", "Name", "NameBase", "Number", "Identifier", "IsDraft", "Description", "CodeList", "PriceData", "ImageData"}, []any{"Число целое", "Число целое", "Число целое", "Строка", "Строка", "Строка", "UUID", "Логическое", "JSON-объект", "Выборка", "Выборка", "Выборка"}, []any{float64(1101), float64(3333), float64(1041), "Старое название", "Старое название", "Xfixture", "0f56c2bd-2669-473f-9b94-875d521998a7", false, []any{[]any{"p", map[string]any{"version": "2"}, "Старое описание"}}, codes, prices, images})
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			io.WriteString(w, `{"token":"fixture"}`)
			return
		}
		var req struct {
			Method string
			Params map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		reply := func(value any) { json.NewEncoder(w).Encode(map[string]any{"result": value}) }
		switch req.Method {
		case "NomenclatureCategory.Read":
			reply(native([]string{"Id", "Name"}, []any{"Число целое", "Строка"}, []any{float64(1041), "Комнатные растения"}))
		case "Nomenclature.Read":
			if req.Params["ИдО"] != nil {
				if req.Params["ИдО"] != float64(3333) {
					t.Error("wrong folder")
				}
				reply(native([]string{"@Номенклатура", "Наименование"}, []any{"Число целое", "Строка"}, []any{float64(3333), "Цветы маркетплейс"}))
				return
			}
			f.reads++
			if id := req.Params["Id"]; id == float64(187) || id == float64(229) || id == float64(91) || id == float64(210) || id == float64(193) || id == float64(204) {
				reply(native([]string{"Id", "Identifier", "Name", "TypeCategory", "MeasureUnit"}, []any{"Число целое", "UUID", "Строка", "Число целое", map[string]string{"n": "Массив", "t": "Текст"}}, []any{id, fmt.Sprintf("0f56c2bd-2669-473f-9b94-%012d", int(id.(float64))), "Растение", 0, []string{fmt.Sprintf(`{"base":{"code":"796","name":"unit-%.0f"}}`, id), "secondary"}}))
				return
			}
			if req.Params["Id"] != sabyRecordField(f.card, "Id") {
				t.Error("wrong product")
			}
			option, _ := req.Params["Option"].(map[string]any)
			lists, _ := sabyRecordField(option, "PriceList").([]any)
			if len(lists) == 0 && len(option["s"].([]any)) == 0 {
				// Native Saby's unscoped projection returns the main Price,
				// not the configured retail list. Model this independently.
				copyJSON, _ := json.Marshal(f.card)
				var baseCard map[string]any
				json.Unmarshal(copyJSON, &baseCard)
				setSabyRecordField(baseCard, "PriceData", f.basePrices)
				reply(baseCard)
			} else {
				if len(lists) != 1 || lists[0] != float64(6) {
					t.Error("price list was not explicitly scoped")
				}
				reply(f.card)
			}
		case "Nomenclature.Create":
			f.creates++
			data, _ := req.Params["Data"].(map[string]any)
			if sabyRecordField(data, "IsDraft") != true || sabyRecordField(data, "Category") != float64(1041) || sabyRecordField(data, "Folder") != float64(3333) {
				t.Error("unverified create schema")
			}
			if typ := sabyRecordField(data, "Type"); typ != nil {
				if typ != float64(9) {
					t.Error("unexpected kit type")
				}
				addKitSchema(f, typ)
			}
			setSabyRecordField(f.card, "Name", sabyRecordField(data, "Name"))
			setSabyRecordField(f.card, "IsDraft", true)
			if f.lostCreate {
				w.WriteHeader(500)
				return
			}
			reply(f.card)
		case "NomenclatureImages.UploadTemporary":
			f.uploads++
			if req.Params["ИдО"] != float64(1101) {
				t.Error("wrong upload product")
			}
			reply(native([]string{"UUID", "UrlRelative", "Url", "Name"}, []any{"UUID", "Строка", "Строка", "Строка"}, []any{fmt.Sprintf("image-%d", f.uploads), fmt.Sprintf("/image-%d", f.uploads), fmt.Sprintf("https://disk.sbis.ru/image-%d", f.uploads), "Фото.png"}))
		case "Nomenclature.Update":
			f.updates++
			if req.Params["Id"] != sabyRecordField(f.card, "Id") {
				t.Error("wrong update product")
			}
			data, _ := req.Params["Data"].(map[string]any)
			schema, _ := data["s"].([]any)
			for _, raw := range schema {
				field, _ := raw.(map[string]any)
				name, _ := field["n"].(string)
				if name == "Modifiers" {
					// Model the write schema separately from Read. The server
					// derives the owning group and composition flags.
					set := sabyRecordField(data, name).(map[string]any)
					for i, row := range set["d"].([]any) {
						record := map[string]any{"s": set["s"], "d": row}
						if i == 0 {
							if sabyRecordField(record, "Nomenclature") != nil || sabyRecordField(record, "IsLinked") != true || sabyRecordField(record, "Group@") != true || sabyRecordField(record, "GroupType") != float64(7) {
								t.Error("invalid new group or self-reference")
							}
							setSabyRecordField(record, "Nomenclature", req.Params["Id"])
							setSabyRecordField(record, "IsLinked", nil)
						} else {
							if sabyRecordField(record, "IsKitComposition") != nil || sabyRecordField(record, "Group") != float64(-1) {
								t.Error("unexpected computed flag or missing group")
							}
							unit := fmt.Sprintf(`{"base":{"code":"796","name":"unit-%.0f"}}`, sabyRecordField(record, "Nomenclature"))
							units, _ := sabyRecordField(record, "BaseMeasureUnit").([]any)
							if sabyRecordField(record, "ЕИУ") != unit || len(units) != 2 || units[0] != unit || units[1] != "secondary" {
								t.Error("component measure missing or borrowed from another plant")
							}
							setSabyRecordField(record, "ЕИУ", unit[:len(unit)-1]+`,"qty":1}`)
							setSabyRecordField(record, "IsKitComposition", true)
						}
					}
				}
				if name == "Type" && sabyRecordField(data, name) == float64(sabyKitType) {
					if sabyRecordField(data, "TypeCategory") != float64(9) {
						t.Error("missing kit category")
					}
					setSabyRecordField(f.card, "TypeCategory", float64(sabyKitType))
				}
				if name == "Description" {
					f.wroteDescription = true
				}
				if name == "IsDraft" {
					t.Error("invented finalization mutation")
				}
				if name == "PriceData" {
					priceSet, _ := sabyRecordField(data, name).(map[string]any)
					incoming, _ := priceSet["d"].([]any)
					for _, row := range incoming {
						values, _ := row.([]any)
						if len(values) < 2 {
							t.Error("price row incomplete")
							continue
						}
						switch values[1] {
						case nil:
							if !f.ignoreBasePrice {
								f.basePrices["d"] = []any{values}
							}
						case float64(6):
							if !f.ignoreConfiguredPrice {
								sabyRecordField(f.card, "PriceData").(map[string]any)["d"] = []any{values}
							}
						default:
							t.Error("unmanaged price list changed")
						}
					}
					continue
				}
				if !setSabyRecordField(f.card, name, sabyRecordField(data, name)) {
					t.Errorf("unknown update field %s", name)
				}
			}
			if f.emptyDescriptionReadback {
				setSabyRecordField(f.card, "Description", nil)
			}
			setSabyRecordField(f.card, "IsDraft", false)
			if f.lostUpdate {
				w.WriteHeader(500)
				return
			}
			reply(true)
		default:
			t.Errorf("unsupported RPC: %s", req.Method)
			w.WriteHeader(400)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}
func (f *sabyEditorNativeFixture) publisher() *SabyEditorPublisher {
	client := NewSabyClient("id", "secret", "key", 278, 6)
	client.authURL = f.server.URL + "/auth"
	client.serviceURL = f.server.URL + "/service/"
	return &SabyEditorPublisher{Client: client, ImageClient: &http.Client{Transport: sabyEditorImageRoundTrip{}}}
}
func sabyEditorRequestFixture() ce.Request {
	return ce.Request{Name: "Адениум D13", Description: "Описание растения\nВторая строка", PriceMinor: 149099, SKU: "ficusin-13", Barcode: "2000000000015", Images: []string{"https://images.example.test/a.png", "https://images.example.test/b.png"}, Saby: ce.Saby{Mode: "create", Category: ce.Category{ID: "1041", Name: "Комнатные растения"}, Folder: ce.Category{ID: "3333", Name: "Цветы маркетплейс"}}}
}
func driveSabyEditorFixture(t *testing.T, p *SabyEditorPublisher, r ce.Request, s ce.Progress) ce.Result {
	t.Helper()
	for i := 0; i < 16; i++ {
		if s.Stage == "create" {
			s.CreateAttempted = true
		}
		res, err := p.Advance(context.Background(), "saby", r, s)
		if err != nil {
			t.Fatalf("stage %s: %v", s.Stage, err)
		}
		if res.Status != "queued" {
			return res
		}
		s = res.Progress
	}
	t.Fatal("provider did not finish")
	return ce.Result{}
}
func TestSabyEditorNativeCreateFullFlowPreservesTypedCodesPricePhotos(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	result := driveSabyEditorFixture(t, f.publisher(), sabyEditorRequestFixture(), ce.Progress{})
	if result.Status != "created" || f.creates != 1 || f.updates != 1 || f.uploads != 2 || result.Progress.IDs.OfferID != "Xfixture" || result.Progress.IDs.ImageCount != 2 {
		t.Fatalf("wrong outcome: %+v create=%d update=%d upload=%d", result, f.creates, f.updates, f.uploads)
	}
}
func TestSabyEditorCreateWithoutPhotos(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Images = nil
	r.Description = "  \n "
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "created" || f.creates != 1 || f.updates != 1 || f.uploads != 0 || f.wroteDescription || result.Progress.IDs.ProductID == "" {
		t.Fatalf("unexpected photo-free publication: %+v", result)
	}
}

func TestSabyLegacyBlankDescriptionReceipt(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	publisher := f.publisher()
	r := sabyEditorRequestFixture()
	r.Images = nil
	progress := prepareSabyEditorFixture(t, publisher, r)
	// Previous versions froze Description as an empty JsonML paragraph.
	// Keep the receipt and request hashes as they would have been persisted.
	var native sabyEditorPublishState
	if err := json.Unmarshal(progress.Native, &native); err != nil {
		t.Fatal(err)
	}
	data, err := parseSabyEditorNativeRecord(native.PreparedData)
	if err != nil {
		t.Fatal(err)
	}
	r.Description = ""
	fields := make(map[string]json.RawMessage)
	for name := range data.fields {
		fields[name] = data.value(name)
	}
	fields["Description"], err = sabyEditorDescription("")
	if err != nil {
		t.Fatal(err)
	}
	native.PreparedData, err = data.selectFields(fields)
	if err != nil {
		t.Fatal(err)
	}
	requestRaw, _ := json.Marshal(r)
	native.PreparedRequestHash = sabyEditorPayloadHash(requestRaw)
	native.PreparedHash = sabyEditorPayloadHash(native.PreparedData)
	progress.Native, _ = json.Marshal(native)
	f.emptyDescriptionReadback = true
	sent, err := publisher.Advance(context.Background(), "saby", r, progress)
	if err != nil || sent.Progress.Stage != "verify" || !f.wroteDescription || !bytes.Equal(sent.Progress.Native, progress.Native) {
		t.Fatalf("legacy save did not preserve the frozen payload: %+v/%v", sent, err)
	}
	result := driveSabyEditorFixture(t, publisher, r, sent.Progress)
	if result.Status != "created" || f.creates != 1 || f.updates != 1 {
		t.Fatalf("legacy blank description did not pass readback: %+v", result)
	}
}

func TestSabyExistingCardCanClearDescription(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	f.emptyDescriptionReadback = true
	r := sabyEditorRequestFixture()
	r.Action, r.SabyID, r.Description = "update", "1101", ""
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "synced" || !f.wroteDescription || f.creates != 0 || f.updates != 1 {
		t.Fatalf("description was not explicitly cleared: %+v", result)
	}
}

func TestSabyDescriptionDriftPreservesVerifiedIdentity(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	f.emptyDescriptionReadback = true
	r := sabyEditorRequestFixture()
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "needs_attention" || !result.VerifiedSabyIdentity || result.Progress.IDs.Barcode != r.Barcode {
		t.Fatalf("unexpected description readback: %+v", result)
	}
	setSabyRecordField(f.card, "IsDraft", true)
	result = driveSabyEditorFixture(t, f.publisher(), r, result.Progress)
	if result.VerifiedSabyIdentity || result.Status != "needs_attention" || f.creates != 1 || f.updates != 1 {
		t.Fatalf("draft linked or card resent: %+v", result)
	}
}

func TestSabyDescriptionReadbackAcceptsEquivalentParagraphs(t *testing.T) {
	expected, err := sabyEditorDescription("Первый абзац\n\nВторой абзац")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		raw   string
		match bool
	}{
		{"omitted blank paragraph and normalized spacing", `[["p",{"version":"2"},"Первый","\u00a0абзац"],["p","Второй абзац"]]`, true},
		{"empty rich-text marker", `[["p","Первый абзац"],["p",["br"]],["p","Второй абзац"]]`, true},
		{"changed text", `[["p","Первый абзац"],["p","Другой абзац"]]`, false},
		{"missing paragraph", `[["p","Первый абзац"]]`, false},
		{"unknown content node", `[["p","Первый абзац"],["p","Второй абзац",["img",{"src":"photo.jpg"}]]]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sabyEditorDescriptionMatches(json.RawMessage(tc.raw), expected); got != tc.match {
				t.Fatalf("description readback: got match=%v, want %v", got, tc.match)
			}
		})
	}
}

func TestSabyEditorNativeExistingUpdateNeverCreatesAndReconcilesLostSaveReply(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	f.lostUpdate = true
	r := sabyEditorRequestFixture()
	r.Action = "update"
	r.SabyID = "1101"
	r.SabyUUID = "0f56c2bd-2669-473f-9b94-875d521998a7"
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "synced" || f.creates != 0 || f.updates != 1 || result.Progress.Ambiguous {
		t.Fatalf("lost reply replayed or not reconciled: %+v", result)
	}
}
func TestSabyEditorLinkedUpdatePreservesUnspecifiedHierarchy(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Action = "update"
	r.SabyID = "1101"
	r.Saby.Category.ID = ""
	r.Saby.Folder.ID = ""
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "synced" || f.creates != 0 || f.updates != 1 {
		t.Fatalf("linked update failed: %+v", result)
	}
	if sabyRecordField(f.card, "Category") != float64(1041) || sabyRecordField(f.card, "Folder") != float64(3333) {
		t.Fatal("omitted hierarchy changed the linked card")
	}
	if err := validateSabyEditorPublishRequest(r); err == nil {
		t.Fatal("request without hierarchy would be accepted for creation")
	}
	r.Saby.Category.ID = "invalid"
	if err := validateSabyEditorRequest(r, true); err == nil {
		t.Fatal("explicit invalid category accepted for linked update")
	}
}

func TestSabyEditorExistingPreservesNumberAndAllOriginalCodes(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Action = "update"
	r.SabyID = "1101"
	original := sabyRecordField(f.card, "CodeList").(map[string]any)
	originalRows := original["d"].([]any)
	originalRows = append(originalRows, []any{float64(2702), "2000000002064", float64(2), nil, nil, nil, float64(1000)}, []any{float64(2571), "OZN2770570198", nil, nil, nil, nil, float64(2000)})
	original["d"] = originalRows
	snapshot, _ := json.Marshal(originalRows)
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "synced" || sabyRecordField(f.card, "Number") != "Xfixture" {
		t.Fatal("existing native Number was overwritten")
	}
	after := sabyRecordField(f.card, "CodeList").(map[string]any)["d"].([]any)
	preserved, _ := json.Marshal(after[:len(originalRows)])
	if string(snapshot) != string(preserved) {
		t.Fatal("an original nominal/article/barcode code was rewritten")
	}
}
func TestSabyEditorNativeUnknownCreateNeverRetries(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	f.lostCreate = true
	p := f.publisher()
	r := sabyEditorRequestFixture()
	result := driveSabyEditorFixture(t, p, r, ce.Progress{})
	if result.Status != "needs_attention" || f.creates != 1 {
		t.Fatalf("unknown create not stopped: %+v", result)
	}
	again, err := p.Advance(context.Background(), "saby", r, result.Progress)
	if err != nil || again.Status != "needs_attention" || f.creates != 1 {
		t.Fatal("unknown create retried")
	}
}
func TestSabyEditorNativeKnownIdentityMismatchBlocksEveryWrite(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Action = "update"
	r.SabyID = "1101"
	r.SabyUUID = "11111111-1111-1111-1111-111111111111"
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "needs_attention" || f.creates+f.updates+f.uploads != 0 {
		t.Fatal("mismatched UUID mutated card")
	}
}

func prepareSabyEditorFixture(t *testing.T, p *SabyEditorPublisher, r ce.Request) ce.Progress {
	t.Helper()
	s := ce.Progress{}
	for i := 0; i < 16; i++ {
		if s.Stage == "create" {
			s.CreateAttempted = true
		}
		result, err := p.Advance(context.Background(), "saby", r, s)
		if err != nil || result.Status != "queued" {
			t.Fatalf("prepare %s: %+v/%v", s.Stage, result, err)
		}
		// This JSON round trip is the exact persisted progress boundary used by the
		// worker. A send may only consume the result from the prior committed call.
		data, _ := json.Marshal(result.Progress)
		if err = json.Unmarshal(data, &s); err != nil {
			t.Fatal(err)
		}
		if s.Stage == "send-save" {
			return s
		}
	}
	t.Fatal("save payload was not durably prepared")
	return ce.Progress{}
}
func TestSabyEditorPreparedSaveSurvivesCrashAfterPOSTBeforeProgressCommit(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	p := f.publisher()
	r := sabyEditorRequestFixture()
	r.Action = "update"
	r.SabyID = "1101"
	saved := prepareSabyEditorFixture(t, p, r)
	if f.updates != 0 {
		t.Fatal("prepare-save performed a remote write")
	}
	var receipt sabyEditorPublishState
	if json.Unmarshal(saved.Native, &receipt) != nil || len(receipt.ImageIDs) != 2 || len(receipt.PreparedData) == 0 || receipt.PreparedHash == "" {
		t.Fatal("incomplete receipt before POST")
	}
	dbCommitted, _ := json.Marshal(saved)
	// Saby commits the Update, but the process dies before committing ANY of
	// Advance's returned fields. Only the earlier send-save receipt survives.
	sent, err := p.Advance(context.Background(), "saby", r, saved)
	if err != nil || sent.Progress.Stage != "verify" || f.updates != 1 {
		t.Fatalf("send %+v/%v", sent, err)
	}
	var recovered ce.Progress
	json.Unmarshal(dbCommitted, &recovered)
	// publisher_worker expired-processing recovery maps send-save to verify.
	recovered.Stage = "verify"
	recovered.Ambiguous = true
	verified, err := p.Advance(context.Background(), "saby", r, recovered)
	if err != nil || verified.Status != "synced" || f.updates != 1 || verified.Progress.IDs.ImageCount != 2 {
		t.Fatalf("crash replayed or lost expected image IDs: %+v/%v writes=%d", verified, err, f.updates)
	}
}
func TestSabyEditorPreparedSaveIgnoresRotatingURLsButRejectsRealEdits(t *testing.T) {
	for _, realEdit := range []bool{false, true} {
		t.Run(fmt.Sprint(realEdit), func(t *testing.T) {
			f := newSabyEditorNativeFixture(t)
			gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
			gallery["d"] = []any{[]any{"old-id", "/old?token=first", "https://disk.sbis.ru/old?token=first", "old.png", "Фото", nil, true, true, true, "", false, nil, "{}", true}}
			p := f.publisher()
			r := sabyEditorRequestFixture()
			r.Action = "update"
			r.SabyID = "1101"
			saved := prepareSabyEditorFixture(t, p, r)
			rows := gallery["d"].([]any)
			row := rows[0].([]any)
			row[1] = "/old?token=rotated"
			row[2] = "https://disk.sbis.ru/old?token=rotated"
			if realEdit {
				setSabyRecordField(f.card, "Name", "Другой редактор изменил название")
			}
			sent, err := p.Advance(context.Background(), "saby", r, saved)
			if err != nil {
				t.Fatal(err)
			}
			if realEdit {
				if sent.Status != "needs_attention" || f.updates != 0 {
					t.Fatal("concurrent owned edit was overwritten")
				}
			} else if sent.Status != "queued" || sent.Progress.Stage != "verify" || f.updates != 1 {
				t.Fatalf("URL rotation blocked save: %+v", sent)
			}
		})
	}
}
func TestSabyEditorVerifyRejectsLegacyIncompleteReceiptWithoutWriting(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.Action = "update"
	r.SabyID = "1101"
	result, err := f.publisher().Advance(context.Background(), "saby", r, ce.Progress{Stage: "verify", IDs: ce.RemoteIDs{ProductID: "1101"}})
	if err != nil || result.Status != "needs_attention" || f.updates+f.uploads+f.creates != 0 {
		t.Fatalf("legacy receipt fabricated verification or wrote: %+v/%v", result, err)
	}
}

func TestSabyEditorFailedCreationRevisionStillPublishesInitialPrice(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	p := f.publisher()
	before := sabyEditorRequestFixture()
	before.ProductID, before.VariantID = 11, 12
	prepared := prepareSabyEditorFixture(t, p, before)
	// The prior attempt has only created a draft and prepared its Update.
	// It has not sent its first price or finalized the card.
	if f.creates != 1 || f.updates != 0 {
		t.Fatal("fixture crossed the first save boundary")
	}
	next := before
	next.Action, next.SabyID = "update", "1101"
	next.PriceMinor, next.Description = 259099, "Corrected creation content"
	fresh, ok := ce.SabyPublicationRevision("failed", before, next, prepared)
	if !ok {
		t.Fatal("known draft correction rejected")
	}
	result := driveSabyEditorFixture(t, p, next, fresh)
	cardJSON, _ := json.Marshal(f.card)
	card, err := parseSabyEditorNativeRecord(cardJSON)
	if err != nil {
		t.Fatal(err)
	}
	matched, err := sabyEditorPriceMatches(card, 6, next.PriceMinor)
	if result.Status != "created" || !matched || err != nil || f.creates != 1 || f.updates != 1 {
		t.Fatalf("draft correction lost initial price or repeated Create: %+v price=%t/%v creates=%d updates=%d", result, matched, err, f.creates, f.updates)
	}
	// Once creation is verified, later content saves cannot silently change price.
	finished := next
	finished.PriceMinor, finished.Description = 999099, "Later content edit"
	ordinary, ok := ce.SabyPublicationRevision("created", next, finished, result.Progress)
	if !ok {
		t.Fatal("finished content revision rejected")
	}
	updated := driveSabyEditorFixture(t, p, finished, ordinary)
	cardJSON, _ = json.Marshal(f.card)
	card, err = parseSabyEditorNativeRecord(cardJSON)
	if err != nil {
		t.Fatal(err)
	}
	matched, err = sabyEditorPriceMatches(card, 6, next.PriceMinor)
	if updated.Status != "synced" || !matched || err != nil || f.creates != 1 {
		t.Fatal("content edit rewrote a finished card price", updated, matched, err)
	}
}

func TestSabyExistingGalleryKeepsManualPhotoAndItsCover(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	p := f.publisher()
	r := sabyEditorRequestFixture()
	r.Action, r.SabyID = "update", "1101"
	oldSource := "https://example.com/site-removed.jpg"
	gallery := sabyRecordField(f.card, "ImageData").(map[string]any)
	gallery["d"] = []any{
		[]any{"manual-id", "/manual", "https://example.com/manual.jpg", "manual.jpg", "Manual title", nil, true, true, true, "", false, nil, "{}", true},
		[]any{"site-old-id", "/site-old", oldSource, "site-removed.jpg", "From site", nil, false, true, true, "", false, nil, "{}", true},
	}
	progress := ce.Progress{SitePhotos: &ce.SitePhotoBaseline{Before: []string{oldSource}}}
	result := driveSabyEditorFixture(t, p, r, progress)
	if result.Status != "synced" || f.creates != 0 || f.updates != 1 || f.uploads != len(r.Images) {
		t.Fatalf("existing card photo delta did not finish: %+v", result)
	}
	raw, _ := json.Marshal(sabyRecordField(f.card, "ImageData"))
	got, err := parseSabyEditorNativeRecordSet(raw)
	if err != nil || len(got.rows) != len(r.Images)+1 || string(got.cell(0, "id")) != `"manual-id"` || string(got.cell(0, "isMaster")) != "true" || string(got.cell(0, "title")) != `"Manual title"` {
		t.Fatalf("seller cover and its metadata were lost: %s, %v", raw, err)
	}
	for i := range got.rows {
		if string(got.cell(i, "id")) == `"site-old-id"` {
			t.Fatal("deleted site photo still exists")
		}
	}
}

func TestSabyEditorKitCreateWritesAndVerifiesCompositionAndPrice(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.PriceMinor = 198000
	r.SabyBundle = []ce.SabyBundlePart{{NomenclatureID: 229, Quantity: 1}, {NomenclatureID: 91, Quantity: 1}}
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "created" || f.creates != 1 || f.updates != 1 {
		t.Fatalf("kit creation: %+v", result)
	}
	rows := sabyRecordField(f.card, "Modifiers").(map[string]any)
	if len(rows["d"].([]any)) != 3 {
		t.Fatal("missing kit components")
	}
	for i, raw := range rows["s"].([]any) {
		if raw.(map[string]any)["n"] == "BaseQty" {
			rows["d"].([]any)[1].([]any)[i] = float64(2)
		}
	}
	progress := result.Progress
	progress.Stage = "verify"
	checked := driveSabyEditorFixture(t, f.publisher(), r, progress)
	if checked.Status != "needs_attention" || f.updates != 1 {
		t.Fatalf("wrong quantity reported as success: %+v", checked)
	}
}

func TestSabyKitPriceMismatchHandsOffAfterContentAndAcceptsCurrentPrice(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	f.ignoreConfiguredPrice = true
	r := sabyEditorRequestFixture()
	r.PriceMinor = 209160
	r.SabyBundle = []ce.SabyBundlePart{{NomenclatureID: 229, Quantity: 1}, {NomenclatureID: 91, Quantity: 1}}
	stalled := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if stalled.Status != "needs_attention" || stalled.Progress.Stage != ce.SabyKitPriceReadback || f.updates != 1 {
		t.Fatalf("no price-only handoff: %+v", stalled)
	}
	f.ignoreConfiguredPrice = false
	price := &EditorPricePublisher{Saby: f.publisher().Client}
	req := ce.Request{Action: "price", SabyBundle: r.SabyBundle, SabyID: "1101", Price: &ce.PriceRequest{TargetID: "Xfixture", PriceMinor: 209200}}
	var progress ce.Progress
	var status string
	for i := 0; i < 6; i++ {
		res, err := price.Advance(context.Background(), "saby", req, progress)
		if err != nil {
			t.Fatal(err)
		}
		progress, status = res.Progress, res.Status
		if status != "queued" {
			break
		}
	}
	if status != "synced" {
		t.Fatal(status)
	}
	check := stalled.Progress
	check.KitReadbackPrice = 209200
	done := driveSabyEditorFixture(t, f.publisher(), r, check)
	if done.Status != "created" || f.creates != 1 || f.updates != 2 {
		t.Fatalf("card replay or stale-price check: %+v", done)
	}
}

func addKitSchema(f *sabyEditorNativeFixture, typ any) {
	names := []string{"@Modifier", "Group@", "GroupType", "Group", "Type", "Label", "OrdinalNumber", "Nomenclature", "ParentNomenclature", "BaseNomenclature", "BaseNomenclatureUUID", "IsLinked", "BaseQty", "Nom", "ComposionModifier", "IsKitComposition", "ЕИУ", "BaseMeasureUnit"}
	schema := []any{}
	for _, n := range names {
		schema = append(schema, map[string]any{"n": n, "t": "Строка"})
	}
	modifiers := map[string]any{"s": schema, "d": []any{}}
	modifiers["_type"] = "recordset"
	f.card["s"] = append(f.card["s"].([]any), map[string]any{"n": "Modifiers", "t": "Выборка"}, map[string]any{"n": "TypeCategory", "t": "Число целое"})
	f.card["d"] = append(f.card["d"].([]any), modifiers, typ)
}

func TestSabyEditorExistingCardBecomesKit(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	addKitSchema(f, float64(0))
	f.card["s"] = append(f.card["s"].([]any), map[string]any{"n": "Type", "t": "Число целое"})
	f.card["d"] = append(f.card["d"].([]any), float64(1))
	r.Action, r.SabyID = "update", "1101"
	r.PriceMinor = 148500
	r.SabyBundle = []ce.SabyBundlePart{{NomenclatureID: 210, Quantity: 1}, {NomenclatureID: 193, Quantity: 1}, {NomenclatureID: 204, Quantity: 1}}
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "synced" || f.creates != 0 || f.updates != 1 {
		t.Fatalf("kit conversion: %+v", result)
	}
	rows := sabyRecordField(f.card, "Modifiers").(map[string]any)
	if len(rows["d"].([]any)) != 4 {
		t.Fatal("expected one group and three plants")
	}
}

func TestSabyEditorKitConversionProtectsExistingModifiers(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	addKitSchema(f, float64(0))
	f.card["s"] = append(f.card["s"].([]any), map[string]any{"n": "Type", "t": "Число целое"})
	f.card["d"] = append(f.card["d"].([]any), float64(1))
	set := sabyRecordField(f.card, "Modifiers").(map[string]any)
	set["d"] = []any{make([]any, len(set["s"].([]any)))}
	r := sabyEditorRequestFixture()
	r.Action, r.SabyID = "update", "1101"
	r.SabyBundle = []ce.SabyBundlePart{{NomenclatureID: 210, Quantity: 1}}
	result := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if result.Status != "needs_attention" || f.updates != 0 || f.creates != 0 || f.uploads != 0 {
		t.Fatalf("unrelated modifiers: %+v", result)
	}
}

func TestSabyEditorKitThreeOfOne(t *testing.T) {
	f := newSabyEditorNativeFixture(t)
	r := sabyEditorRequestFixture()
	r.SabyBundle = []ce.SabyBundlePart{{NomenclatureID: 187, Quantity: 3}}
	r.PriceMinor = 78000
	got := driveSabyEditorFixture(t, f.publisher(), r, ce.Progress{})
	if got.Status != "created" || f.creates != 1 || f.updates != 1 {
		t.Fatalf("%s %s", got.Status, got.Message)
	}
	set := sabyRecordField(f.card, "Modifiers").(map[string]any)
	rows := set["d"].([]any)
	if len(rows) != 2 {
		t.Fatal("expected a group and one component")
	}
	part := map[string]any{"s": set["s"], "d": rows[1]}
	if sabyRecordField(part, "BaseQty") != float64(3) || sabyRecordField(part, "Nomenclature") != float64(187) {
		t.Fatal("wrong quantity or component")
	}
	setSabyRecordField(part, "ЕИУ", nil)
	got.Progress.Stage = "verify"
	checked := driveSabyEditorFixture(t, f.publisher(), r, got.Progress)
	if checked.Status != "needs_attention" || f.updates != 1 {
		t.Fatal("missing component unit accepted or update replayed")
	}
}

func TestSabyKitRepairRequiresUnchangedDraft(t *testing.T) {
	for _, changed := range []bool{false, true} {
		f := newSabyEditorNativeFixture(t)
		r := sabyEditorRequestFixture()
		r.SabyBundle = []ce.SabyBundlePart{{NomenclatureID: 187, Quantity: 3}}
		pub := f.publisher()
		var s ce.Progress
		for i := 0; i < 15 && s.Stage != "send-save"; i++ {
			if s.Stage == "create" {
				s.CreateAttempted = true
			}
			res, err := pub.Advance(t.Context(), "saby", r, s)
			if err != nil || res.Status != "queued" {
				t.Fatal(err, res.Message)
			}
			s = res.Progress
		}
		var n sabyEditorPublishState
		if s.Stage != "send-save" || json.Unmarshal(s.Native, &n) != nil {
			t.Fatal("missing prepared update")
		}
		var d map[string]any
		if json.Unmarshal(n.PreparedData, &d) != nil {
			t.Fatal("bad update")
		}
		m := sabyRecordField(d, "Modifiers").(map[string]any)
		if changed {
			setSabyRecordField(map[string]any{"s": m["s"], "d": m["d"].([]any)[0]}, "Nomenclature", 1101)
		} else {
			child := map[string]any{"s": m["s"], "d": m["d"].([]any)[1]}
			setSabyRecordField(child, "ЕИУ", nil)
			setSabyRecordField(child, "BaseMeasureUnit", nil)
			n.KitRejection = "missing unit"
		}
		n.PreparedData, _ = json.Marshal(d)
		n.PreparedHash = sabyEditorPayloadHash(n.PreparedData)
		s.Native, _ = json.Marshal(n)
		s.Stage, s.Ambiguous = "verify", true
		if changed {
			setSabyRecordField(f.card, "Name", "Другое название")
		}
		first := driveSabyEditorFixture(t, pub, r, s)
		if first.Status != "needs_attention" || f.updates != 0 {
			t.Fatal("automatic replay")
		}
		s = first.Progress
		s.Stage = ce.SabyKitRecheck
		got := driveSabyEditorFixture(t, pub, r, s)
		if f.creates != 1 || f.uploads != 2 {
			t.Fatal("duplicate draft or uploads")
		}
		if changed {
			if got.Status != "needs_attention" || f.updates != 0 {
				t.Fatal("overwrote changed draft")
			}
		} else if got.Status != "created" || f.updates != 1 {
			t.Fatal(got.Status, got.Message)
		}
	}
}
