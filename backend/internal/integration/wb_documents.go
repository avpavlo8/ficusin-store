package integration

import (
	"errors"
	"strings"
)

// WB lists the legacy permit characteristic IDs under documents.items.type in
// https://dev.wildberries.by/docs/openapi/item-management.
func wbPermitCharacteristic(id int64) bool {
	switch id {
	case 15001135, 15001136, 15001137, 15001138, // certificate/declaration
		62945173, 15000785, 15004302, // state registration
		15001574, 15002355, 15002356, 15002357, // medical device
		15003071, 15003939, // Belarusian registration
		15003924, 15003925, 15003920, 15003921, // pesticides/agrochemicals
		1897013, 15004284: // pharmaceuticals
		return true
	}
	return false
}

func wbHasPermitCharacteristics(attrs []map[string]any) bool {
	for _, attr := range attrs {
		if wbPermitCharacteristic(numberID(attr["id"])) {
			return true
		}
	}
	return false
}

func wbRemoteHasPermit(raw any) bool {
	attrs, _ := raw.([]any)
	for _, entry := range attrs {
		attr, _ := entry.(map[string]any)
		if !wbPermitCharacteristic(numberID(attr["id"])) {
			continue
		}
		switch value := attr["value"].(type) {
		case nil:
			continue
		case string:
			if strings.TrimSpace(value) != "" {
				return true
			}
		case []any:
			for _, item := range value {
				if item != nil && item != "" {
					return true
				}
			}
		default:
			return true
		}
	}
	return false
}

func wbDocumentFlagMatches(want, actual *bool) bool {
	// WB's default for a card without an explicit declaration is false.
	return want == nil || *want == (actual != nil && *actual)
}

// The WB content update replaces the complete documents object. Retain all
// existing items and IDs from the latest card, omitting moderation-only fields.
func wbDocumentsForUpdate(raw any, selected map[string]any) (map[string]any, error) {
	if raw == nil {
		return selected, nil
	}
	current, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("Wildberries вернул неизвестный формат документов. Обновите данные карточки")
	}
	delete(current, "overallVerdict")
	var hasItems bool
	if value := current["items"]; value != nil {
		items, ok := value.([]any)
		if !ok {
			return nil, errors.New("Wildberries вернул неполный список документов")
		}
		hasItems = len(items) != 0
		for _, rawItem := range items {
			item, ok := rawItem.(map[string]any)
			if !ok || item["id"] == nil {
				return nil, errors.New("Wildberries не вернул идентификатор документа. Проверьте карточку")
			}
			delete(item, "verdict")
			delete(item, "createdAt")
		}
	}
	if selected != nil {
		current["excludeDocuments"] = selected["excludeDocuments"]
	}
	if hasItems && current["excludeDocuments"] == true {
		return nil, errors.New("К карточке Wildberries уже приложены документы. Снимите отметку «Документы не требуются», чтобы сохранить их")
	}
	return current, nil
}
