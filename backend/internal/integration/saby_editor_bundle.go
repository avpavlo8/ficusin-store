package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

const sabyKitType = 9
const requiredModifierGroup = 7

// Saby returns one required group followed by its linked items. BaseQty is
// the number of pieces of a component per kit; Qty belongs to a sale.
type sabyBundleRows struct {
	set      *sabyEditorNativeRecordSet
	group    int
	children map[int64]int
}

func parseBundle(card *sabyEditorNativeRecord, allowConversion bool) (sabyBundleRows, error) {
	out := sabyBundleRows{group: -1, children: map[int64]int{}}
	typ, err := sabyEditorNativeInt(card.value("TypeCategory"))
	convert := allowConversion && typ == 0
	if err != nil || (typ != sabyKitType && !convert) {
		return out, errors.New("Связанная номенклатура СБИС должна иметь тип «Комплект»")
	}
	out.set, err = parseSabyEditorNativeRecordSet(card.value("Modifiers"))
	if err != nil {
		return out, err
	}
	set := out.set
	if convert {
		// Never replace an unrelated modifier group or guess a missing native type.
		if _, e := sabyEditorNativeInt(card.value("Type")); e != nil || len(set.rows) != 0 {
			return out, errors.New("Проверьте тип и модификаторы товара в СБИС перед переводом в комплект")
		}
	}
	var groupID int64
	for i := range set.rows {
		if string(set.cell(i, "Group@")) != "true" {
			continue
		}
		mode, e := sabyEditorNativeInt(set.cell(i, "GroupType"))
		if e != nil || mode != requiredModifierGroup || out.group >= 0 || string(set.cell(i, "Group")) != "null" {
			return out, errors.New("В СБИС у комплекта несколько групп или отдельное правило выбора составляющих")
		}
		groupID, err = sabyEditorNativeInt(set.cell(i, "@Modifier"))
		if err != nil {
			return out, err
		}
		out.group = i
	}
	for i := range set.rows {
		if i == out.group {
			continue
		}
		parent, e := sabyEditorNativeInt(set.cell(i, "Group"))
		id, e2 := sabyEditorNativeInt(set.cell(i, "Nomenclature"))
		if out.group < 0 || e != nil || parent != groupID || e2 != nil || id <= 0 {
			return out, errors.New("СБИС вернул нестандартную структуру комплекта")
		}
		if _, ok := out.children[id]; ok {
			return out, errors.New("СБИС вернул повторяющуюся составляющую")
		}
		out.children[id] = i
	}
	return out, nil
}

func verifyBundle(card *sabyEditorNativeRecord, parts []ce.SabyBundlePart) error {
	rows, err := parseBundle(card, false)
	if err != nil {
		return err
	}
	if len(parts) == 0 || len(rows.children) != len(parts) {
		return errors.New("СБИС не подтвердил состав комплекта")
	}
	for _, p := range parts {
		row, ok := rows.children[p.NomenclatureID]
		var qty float64
		if !ok || p.Quantity <= 0 || json.Unmarshal(rows.set.cell(row, "BaseQty"), &qty) != nil || qty != float64(p.Quantity) || string(rows.set.cell(row, "IsLinked")) != "true" || string(rows.set.cell(row, "IsKitComposition")) != "true" {
			return errors.New("СБИС не подтвердил количество или связь составляющей комплекта")
		}
		var unit string
		if json.Unmarshal(rows.set.cell(row, "ЕИУ"), &unit) != nil || !kitUnit(unit) {
			return errors.New("СБИС не подтвердил единицу измерения составляющей комплекта")
		}
	}
	return nil
}

func (p *SabyEditorPublisher) bundleFields(ctx context.Context, card *sabyEditorNativeRecord, parts []ce.SabyBundlePart, allowConversion bool) (json.RawMessage, error) {
	rows, err := parseBundle(card, allowConversion)
	if err != nil {
		return nil, err
	}
	set := rows.set
	owner, err := sabyEditorNativeInt(card.value("Id"))
	if err != nil {
		return nil, err
	}
	uuid, err := card.scalarString("Identifier")
	if err != nil || !sabyEditorUUID.MatchString(uuid) {
		return nil, errors.New("СБИС не подтвердил UUID комплекта")
	}
	// Retain server-assigned modifier keys across changes. New keys are negative
	// (the native editor's convention) until Update assigns persistent keys.
	old := set.rows
	set.rows = nil
	add := func(index int, values map[string]any) error {
		var row []json.RawMessage
		if index >= 0 {
			row = old[index]
		} else {
			row = make([]json.RawMessage, len(set.schema))
			for i := range row {
				row[i] = json.RawMessage("null")
			}
			values["BaseNomenclature"] = owner
			values["BaseNomenclatureUUID"] = uuid
			// ParentNomenclature and IsKitComposition are derived on read.
			// New groups are linked, but never point at the kit as a component.
			values["IsLinked"] = true
		}
		set.rows = append(set.rows, row)
		for key, val := range values {
			if err := set.set(len(set.rows)-1, key, val); err != nil {
				return err
			}
		}
		return nil
	}
	groupID := int64(-1)
	var group = map[string]any{}
	if rows.group >= 0 {
		groupID, err = sabyEditorNativeInt(old[rows.group][set.fields["@Modifier"]])
		if err != nil {
			return nil, err
		}
	} else {
		group = map[string]any{"@Modifier": groupID, "Group@": true, "GroupType": requiredModifierGroup, "Type": 0, "Label": "Наименования", "OrdinalNumber": 1}
	}
	if err = add(rows.group, group); err != nil {
		return nil, err
	}
	for i, part := range parts {
		values := map[string]any{"BaseQty": part.Quantity, "Group": groupID, "OrdinalNumber": i + 1}
		n, ok := rows.children[part.NomenclatureID]
		if !ok {
			n = -1
			component, e := p.Client.readSabyEditorNativeProjection(ctx, part.NomenclatureID, []string{"Identifier", "Name", "TypeCategory", "MeasureUnit"}, sabyRecord(map[string]any{}))
			if e != nil {
				return nil, e
			}
			name, _ := component.scalarString("Name")
			ref, _ := component.scalarString("Identifier")
			typ, e := sabyEditorNativeInt(component.value("TypeCategory"))
			if e != nil || typ == sabyKitType || name == "" || !sabyEditorUUID.MatchString(ref) || part.NomenclatureID == owner {
				return nil, fmt.Errorf("СБИС не подтвердил составляющую %d", part.NomenclatureID)
			}
			values["@Modifier"] = -2 - i
			values["Type"] = 0
			values["Nomenclature"] = part.NomenclatureID
			values["Nom"] = ref
			values["Label"] = name
			var units []string
			if json.Unmarshal(component.value("MeasureUnit"), &units) != nil || len(units) == 0 || !kitUnit(units[0]) {
				return nil, fmt.Errorf("СБИС не вернул базовую единицу измерения для «%s»", name)
			}
			// Native MUP carries a list of serialized packs. Use one base
			// unit, independently of the component count in BaseQty.
			values["BaseMeasureUnit"] = units
			values["ЕИУ"] = units[0]
		}
		if err = add(n, values); err != nil {
			return nil, err
		}
	}
	return set.marshal()
}

func validateBundle(parts []ce.SabyBundlePart) error {
	seen := map[int64]bool{}
	for _, p := range parts {
		if p.NomenclatureID <= 0 || p.Quantity <= 0 || seen[p.NomenclatureID] {
			return errors.New("Проверьте количество и связи составляющих комплекта со СБИС")
		}
		seen[p.NomenclatureID] = true
	}
	return nil
}

func kitUnit(unit string) bool {
	var pack struct {
		Base struct {
			Code json.Number `json:"code"`
		} `json:"base"`
	}
	return json.Unmarshal([]byte(unit), &pack) == nil && pack.Base.Code != ""
}

// Only repair an old self-referencing root or a unitless temporary row.
// Corrected writes cannot qualify again after a lost response.
func legacyKitGroup(native sabyEditorPublishState) bool {
	if len(native.PreparedData) == 0 {
		return false
	}
	data, err := parseSabyEditorNativeRecord(native.PreparedData)
	if err != nil {
		return false
	}
	set, err := parseSabyEditorNativeRecordSet(data.value("Modifiers"))
	if err != nil || len(set.rows) < 2 || string(set.cell(0, "@Modifier")) != "-1" || string(set.cell(0, "Group@")) != "true" {
		return false
	}
	if string(set.cell(0, "Nomenclature")) == native.PreparedID {
		return true
	}
	for i := 1; i < len(set.rows); i++ {
		if string(set.cell(i, "ЕИУ")) == "null" && string(set.cell(i, "BaseMeasureUnit")) == "null" {
			return true
		}
	}
	return false
}
