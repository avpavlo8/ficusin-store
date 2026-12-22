package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func flowwowPresent(v any) bool {
	if v == nil {
		return false
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) != ""
	}
	if a, ok := v.([]any); ok {
		return len(a) > 0
	}
	return true
}

var errFlowwowMissingStock = errors.New("Flowwow: ожидаем подтверждённый остаток для обновления карточки")

func ValidateFlowwowFields(fields []FlowwowField, item map[string]any) error {
	// Round-trip normalizes Go integers and browser JSON values alike.
	raw, _ := json.Marshal(item)
	var values map[string]any
	if json.Unmarshal(raw, &values) != nil {
		return fmt.Errorf("Flowwow: некорректные свойства")
	}
	for _, f := range fields {
		value := values[f.Field]
		present := flowwowPresent(value)
		alternative := false
		for _, dep := range f.DependsOn {
			if flowwowPresent(values[dep]) {
				alternative = true
			}
		}
		if present && alternative {
			return fmt.Errorf("Flowwow: «%s» нельзя передавать вместе с %s", f.Name, strings.Join(f.DependsOn, ", "))
		}
		if !present {
			if f.Required && !alternative {
				if f.Field == "stock" {
					return errFlowwowMissingStock
				}
				return fmt.Errorf("Flowwow: заполните «%s»", f.Name)
			}
			continue
		}
		invalid := func() error { return fmt.Errorf("Flowwow: проверьте значение «%s»", f.Name) }
		selected := func(v any) bool {
			for _, x := range f.Values {
				if fmt.Sprint(v) == fmt.Sprint(x.ID) {
					return true
				}
			}
			return false
		}
		unit := func(v any) bool {
			n, ok := v.(float64)
			if !ok {
				return false
			}
			for _, x := range f.Measure {
				if n == float64(x.ID) {
					return true
				}
			}
			return false
		}
		switch f.Type {
		case "compliance_documents":
			docs, ok := value.([]any)
			if !ok || len(docs) == 0 || f.MaxItems > 0 && len(docs) > f.MaxItems {
				return invalid()
			}
			for _, raw := range docs {
				doc, ok := raw.(map[string]any)
				if !ok || !selected(doc["type"]) {
					return invalid()
				}
				link, hasLink := doc["link"]
				if hasLink && link != nil {
					text, ok := link.(string)
					if !ok || len([]rune(text)) > 255 {
						return invalid()
					}
				}
			}
		case "text":
			if _, ok := value.(string); !ok {
				return invalid()
			}
		case "bool":
			if _, ok := value.(bool); !ok {
				return invalid()
			}
		case "decimal":
			if f.Field == "price" || f.Field == "discount" {
				if text, ok := value.(string); ok {
					n, err := strconv.ParseFloat(text, 64)
					if err != nil {
						return invalid()
					}
					value = n
				}
			}
			if !flowwowNumber(value, f.Min, f.Max, f.Decimals) {
				return invalid()
			}
		case "measure":
			m, ok := value.(map[string]any)
			if !ok || !flowwowNumber(m["val"], f.Min, f.Max, f.Decimals) || !unit(m["measure"]) {
				return invalid()
			}
			for _, u := range f.Measure {
				if m["measure"] == float64(u.ID) && !flowwowNumber(m["val"], u.Min, u.Max, u.Decimals) {
					return invalid()
				}
			}
		case "select":
			if !selected(value) {
				return invalid()
			}
		case "multiselect", "multitext", "image", "consist":
			a, ok := value.([]any)
			if !ok || len(a) == 0 || f.MaxItems > 0 && len(a) > f.MaxItems {
				return invalid()
			}
			for _, v := range a {
				switch f.Type {
				case "multiselect":
					if !selected(v) {
						return invalid()
					}
				case "multitext", "image":
					s, ok := v.(string)
					if !ok || strings.TrimSpace(s) == "" {
						return invalid()
					}
					if f.Type == "image" && !publicFlowwowImage(s) {
						return invalid()
					}
				case "consist":
					m, ok := v.(map[string]any)
					if !ok || !flowwowPresent(m["name"]) || !unit(m["measure"]) {
						return invalid()
					}
					n, ok := m["quantity"].(float64)
					if !ok || n < 1 || math.Trunc(n) != n {
						return invalid()
					}
				}
			}
		default:
			return fmt.Errorf("Flowwow: неподдерживаемый тип поля «%s»", f.Name)
		}
	}
	return nil
}
func flowwowNumber(v any, minValue, maxValue *float64, places *int) bool {
	n, ok := v.(float64)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) || minValue != nil && n < *minValue || maxValue != nil && n > *maxValue {
		return false
	}
	if places != nil && *places >= 0 && *places < 16 {
		m := math.Pow10(*places)
		return math.Abs(n*m-math.Round(n*m)) <= 0.000001
	}
	return true
}

func publicFlowwowImage(s string) bool {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return false
	}
	return true
}

// A seller read can include the legacy type alongside the full document.
// Keep the full record (including its link) only when the type is redundant.
// Inconsistent or malformed records must still fail validation.
func flowwowDocumentMirror(docs, legacy any) bool {
	if !flowwowPresent(legacy) {
		return false
	}
	raw, err := json.Marshal(docs)
	var records []struct {
		Type any `json:"type"`
	}
	return err == nil && json.Unmarshal(raw, &records) == nil && len(records) == 1 && records[0].Type != nil && fmt.Sprint(records[0].Type) == fmt.Sprint(legacy)
}

func normalizeFlowwowDocuments(item map[string]any) {
	if flowwowDocumentMirror(item["complianceDocuments"], item["complianceDocumentType"]) {
		delete(item, "complianceDocumentType")
	}
}

// The no-document choice is returned either as type 4 or as a document
// with an absent, empty, or null link. Never equate a linked certificate.
func flowwowExemption(values map[string]any) bool {
	legacy := values["complianceDocumentType"]
	if flowwowPresent(legacy) && fmt.Sprint(legacy) != "4" {
		return false
	}
	docs := values["complianceDocuments"]
	if !flowwowPresent(docs) {
		return fmt.Sprint(legacy) == "4"
	}
	raw, err := json.Marshal(docs)
	var records []map[string]any
	if err != nil || json.Unmarshal(raw, &records) != nil || len(records) != 1 || fmt.Sprint(records[0]["type"]) != "4" {
		return false
	}
	for k, v := range records[0] {
		if k != "type" && (k != "link" || flowwowPresent(v)) {
			return false
		}
	}
	return true
}
