package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"

	ce "github.com/avpavlo8/ficusin-store/backend/internal/catalogeditor"
)

var errFlowwowPostalPackaging = errors.New("Flowwow: габариты упаковки недоступны для почтовой доставки этой карточки")

func flowwowPostalMeasurements(schema []FlowwowField, pack ce.Packaging) map[string]any {
	// Flowwow documents unit 3 as centimetres and unit 2 as grams.
	requested := []struct {
		field string
		value float64
		unit  int64
	}{
		{"postLength", pack.Length, 3},
		{"postWidth", pack.Width, 3},
		{"postHeight", pack.Height, 3},
		{"postWeight", pack.Weight, 2},
	}
	fields := make(map[string]any, len(requested))
	for _, target := range requested {
		if target.value <= 0 {
			return nil
		}
		for _, field := range schema {
			if field.Field != target.field || field.Type != "measure" {
				continue
			}
			for _, allowed := range field.Measure {
				if allowed.ID == target.unit {
					fields[target.field] = map[string]any{"val": target.value, "measure": target.unit}
					break
				}
			}
		}
	}
	if len(fields) != len(requested) {
		return nil
	}
	return fields
}

func applyFlowwowPostalMeasurements(schema []FlowwowField, pack ce.Packaging, item map[string]any) map[string]any {
	fields := flowwowPostalMeasurements(schema, pack)
	if len(fields) > 0 {
		delete(item, "approximateWeight")
		for field, value := range fields {
			item[field] = value
		}
	}
	return fields
}

func (c *FlowwowClient) flowwowPackagingReadback(ctx context.Context, request ce.Request, progress ce.Progress, card *FlowwowProduct) (bool, error) {
	if card == nil || card.IsArchived || strconv.FormatInt(card.ProductID, 10) != progress.IDs.ProductID || !card.IsPostDelivery {
		return false, nil
	}
	var wanted map[string]any
	if len(progress.Native) != 0 {
		if err := json.Unmarshal(progress.Native, &wanted); err != nil {
			return false, err
		}
	} else {
		// A worker may have stopped after the vendor accepted the request.
		// Read the current schema and verify without repeating the update.
		schema, err := c.readFlowwowFields(ctx, strconv.FormatInt(card.SubCategoryID, 10))
		if err != nil {
			return false, err
		}
		wanted = flowwowPostalMeasurements(schema, request.Packaging)
	}
	for field, expected := range wanted {
		actual, _ := json.Marshal(card.Properties[field])
		value, _ := json.Marshal(expected)
		if !bytes.Equal(actual, value) {
			return false, nil
		}
	}
	return len(wanted) == 4, nil
}
