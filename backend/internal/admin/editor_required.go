package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
	"github.com/avpavlo8/ficusin-store/backend/internal/integration"
	"github.com/jackc/pgx/v5"
)

func editorSchema(ctx context.Context, tx pgx.Tx, channel string, ch EditorChannel, mode string) ([]ce.Attribute, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT payload FROM catalog_editor_references WHERE channel=$1 AND kind=$3 AND scope=$2 AND fetched_at>NOW()-INTERVAL '24 hours'`, channel, fmt.Sprintf("%s:%d:0:", ch.Category.ID, ch.Category.TypeID), editorReferenceKind(mode, "attributes")).Scan(&raw)
	if err == pgx.ErrNoRows {
		return nil, fmt.Errorf("%w: сначала загрузите характеристики категории %s", ErrInvalidInput, channel)
	}
	if err != nil {
		return nil, err
	}
	var schema struct {
		Result []ce.Attribute `json:"result"`
		Data   []ce.Attribute `json:"data"`
	}
	if err = json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	fields := append(schema.Result, schema.Data...)
	if len(fields) == 0 {
		return nil, fmt.Errorf("%w: не получены характеристики категории %s", ErrInvalidInput, channel)
	}
	return fields, nil
}
func validateEditorDictionaries(ctx context.Context, tx pgx.Tx, v EditorVariantPlan, mode string, content ce.Request, submit bool) error {
	for channel, ch := range map[string]EditorChannel{"ozon": v.Marketplace.Ozon, "wb": v.Marketplace.WB} {
		if !ch.Enabled || ch.Mode == "link" {
			continue
		}
		content.Channel = ch
		name, description := content.CatalogContent()
		if name == "" {
			return fmt.Errorf("%w: %s: заполните название товара", ErrInvalidInput, channel)
		}
		if submit {
			price := v.OzonPrice
			if channel == "wb" {
				price = v.WBPrice
			}
			n, e := strconv.ParseFloat(strings.ReplaceAll(price, ",", "."), 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 || n > 1e12 {
				return fmt.Errorf("%w: дождитесь расчёта цены %s или задайте её вручную", ErrInvalidInput, channel)
			}
			var dimensions bool
			if e = tx.QueryRow(ctx, `SELECT COALESCE(shipping_package_dimension($1,'package_length_cm'),0)>0 AND COALESCE(shipping_package_dimension($1,'package_width_cm'),0)>0 AND COALESCE(shipping_package_dimension($1,'package_height_cm'),0)>0 AND COALESCE(variant_numeric_attribute($1,'package_weight_grams'),0)>0`, v.VariantID).Scan(&dimensions); e != nil {
				return e
			}
			if !dimensions {
				return fmt.Errorf("%w: заполните вес и размеры выбранного сезона упаковки", ErrInvalidInput)
			}
		}
		if channel == "wb" && submit {
			if err := validateWBCreationDictionaries(ctx, tx, ch, v.Marketplace, mode); err != nil {
				return err
			}
		}
		schema, e := editorSchema(ctx, tx, channel, ch, mode)
		if e != nil {
			return e
		}
		for _, a := range schema {
			if a.Role(channel) == "vat" || channel == "wb" && a.Role(channel) == "brand" {
				continue
			}
			raw := ch.Attributes[strconv.FormatInt(a.Key(), 10)]
			if code := ce.SiteAttributeCode(a); code != "" {
				raw = content.SiteAttributes[code]
			}
			if a.Role(channel) != "" {
				raw = ce.CommonValue(a, v.Marketplace, ch, channel, name, description)
			}
			values, e := ce.AttributeValues(a, raw, channel)
			if e != nil {
				return fmt.Errorf("%w: %s: %v", ErrInvalidInput, channel, e)
			}
			if channel == "ozon" && a.DictionaryID > 0 && a.Role(channel) != "type" {
				for _, value := range values {
					var exists bool
					// Values must have actually been offered for this category/type/attribute.
					if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_editor_references r CROSS JOIN LATERAL jsonb_array_elements(COALESCE(r.payload->'result','[]')) item WHERE channel='ozon' AND kind=$4 AND scope LIKE $1 AND fetched_at>NOW()-INTERVAL '24 hours' AND item->>'id'=$2 AND item->>'value'=$3)`, fmt.Sprintf("%s:%d:%d:%%", ch.Category.ID, ch.Category.TypeID, a.ID), strconv.FormatInt(value.DictionaryID, 10), value.Value, editorReferenceKind(mode, "values")).Scan(&exists); e != nil {
						return e
					}
					if !exists {
						return fmt.Errorf("%w: %s: заново выберите «%s» из справочника", ErrInvalidInput, channel, a.Name)
					}
				}
			}
		}
	}
	return nil
}

// A correctly formatted code is not necessarily allowed for this WB subject.
// Only trust values from the same subject's recently fetched vendor dictionaries.
func validateWBCreationDictionaries(ctx context.Context, tx pgx.Tx, ch EditorChannel, market EditorMarketplace, mode string) error {
	subjectID, err := strconv.ParseInt(ch.Category.ID, 10, 64)
	if err != nil || subjectID <= 0 {
		return fmt.Errorf("%w: Wildberries: выберите категорию из справочника", ErrInvalidInput)
	}
	scope := fmt.Sprintf("%d:%d:0:%%", subjectID, ch.Category.TypeID)
	for _, field := range []struct{ kind, array, key, value, label string }{
		{"brand", "brands", "name", ch.WBBrand(market), "бренд"},
		{"tnved", "data", "tnved", strings.TrimSpace(ch.WBTNVED(market)), "ТН ВЭД"},
	} {
		if field.value == "" {
			continue
		}
		if field.kind == "tnved" {
			code, err := ce.TNVEDCode(field.value)
			if err != nil {
				return fmt.Errorf("%w: Wildberries: %v", ErrInvalidInput, err)
			}
			field.value = code
		}
		var available bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM catalog_editor_references r
			CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(r.payload->$3::text)='array' THEN r.payload->$3::text ELSE '[]'::jsonb END) item
			WHERE r.channel='wb' AND r.kind=$1 AND r.scope LIKE $2 AND r.fetched_at>NOW()-INTERVAL '24 hours'
			AND item->>$4::text=$5
		)`, editorReferenceKind(mode, field.kind), scope, field.array, field.key, field.value).Scan(&available); err != nil {
			return err
		}
		if !available {
			return fmt.Errorf("%w: Wildberries: %s «%s» не подтверждён для выбранной категории. Выберите значение из справочника Wildberries", ErrInvalidInput, field.label, field.value)
		}
	}
	return nil
}

func (r *PostgresRepository) flowwowEditorSchema(ctx context.Context, tx pgx.Tx, category string) ([]integration.FlowwowField, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT payload FROM catalog_editor_references WHERE channel='flowwow' AND kind='attributes' AND scope=$1 AND fetched_at>NOW()-INTERVAL '24 hours'`, ce.FlowwowReferenceScope(r.editorPublicationMode, r.editorFlowwowShop, category)).Scan(&raw)
	if err == pgx.ErrNoRows {
		return nil, fmt.Errorf("%w: загрузите характеристики выбранной подкатегории Flowwow", ErrInvalidInput)
	}
	if err != nil {
		return nil, err
	}
	return integration.ParseFlowwowFields(raw)
}

func (r *PostgresRepository) validateFlowwowCreation(ctx context.Context, tx pgx.Tx, productID int64, v EditorVariantPlan, content ce.Request) error {
	fields, err := r.flowwowEditorSchema(ctx, tx, v.Flowwow.Category.ID)
	if err != nil {
		return err
	}
	content.Channel = v.Flowwow
	switch {
	case v.PhotoOrder != nil:
		content.Images = *v.publicationGallery("flowwow", v.Flowwow)
	case v.VariantPhotosOnly:
		content.Images, err = editorFlowwowGallery(ctx, tx, productID, v.VariantID)
	case v.Flowwow.Gallery != nil:
		content.Images = *v.Flowwow.Gallery
	default:
		content.Images, err = editorSitePhotos(ctx, tx, productID, v.VariantID, r.editorSiteURL, ce.FlowwowGalleryLimit)
	}
	if err != nil {
		return err
	}
	if err := integration.ValidateFlowwowEditorCreation(fields, content); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return nil
}

// Linked cards retain remote values that the manager did not edit. Read the
// category rules only when an edit explicitly supplies an empty value.
func (r *PostgresRepository) validateLinkedRequiredEdits(ctx context.Context, tx pgx.Tx, channel string, ch EditorChannel, site map[string]any) error {
	if ch.Name != nil && strings.TrimSpace(*ch.Name) == "" {
		return fmt.Errorf("%w: %s: заполните название товара", ErrInvalidInput, channel)
	}
	if ch.Category.ID == "" {
		return nil
	}
	clear := ch.Description != nil && strings.TrimSpace(*ch.Description) == ""
	for _, v := range ch.Attributes {
		if channel == "flowwow" {
			clear = clear || !integration.FlowwowEditorValuePresent(v)
		} else {
			clear = clear || len(ce.Values(v)) == 0
		}
	}
	if !clear {
		return nil
	}
	if channel == "flowwow" {
		fields, err := r.flowwowEditorSchema(ctx, tx, ch.Category.ID)
		if err != nil {
			return err
		}
		if err := integration.ValidateFlowwowRequiredEdits(fields, ch, site); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		return nil
	}
	fields, err := editorSchema(ctx, tx, channel, ch, r.editorPublicationMode)
	if err != nil {
		return err
	}
	for _, f := range fields {
		if !f.Mandatory() {
			continue
		}
		raw, edited := ch.Attributes[strconv.FormatInt(f.Key(), 10)]
		switch f.Role(channel) {
		case "description":
			if ch.Description == nil {
				continue
			}
			raw, edited = *ch.Description, true
		case "":
			if code := ce.SiteAttributeCode(f); code != "" && site[code] != nil {
				raw = site[code]
			}
		default:
			continue
		}
		if edited && len(ce.Values(raw)) == 0 {
			return fmt.Errorf("%w: %s: заполните «%s»", ErrInvalidInput, channel, f.Name)
		}
	}
	return nil
}
