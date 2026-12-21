package admin

import (
	"errors"
	"fmt"
)

// Keep log metadata separate from user-facing errors, which may contain
// free text, URLs or upstream responses. Only use fixed labels and numbers.
type editorValidationError struct {
	error
	reason string
}

func (e *editorValidationError) Unwrap() error { return e.error }

func EditorRejectionReason(err error) string {
	var detail *editorValidationError
	if errors.As(err, &detail) {
		return detail.reason
	}
	return "invalid_input"
}

func editorStage(reason string, err error) error {
	if !errors.Is(err, ErrInvalidInput) || EditorRejectionReason(err) != "invalid_input" {
		return err
	}
	return &editorValidationError{err, reason}
}

func editorInvalid(reason, message string) error {
	return &editorValidationError{fmt.Errorf("%w: %s", ErrInvalidInput, message), reason}
}

func galleryInvalid(variant int64, photo int, reason, message string) error {
	label := "Общая галерея"
	if variant != 0 {
		label = fmt.Sprintf("Галерея варианта №%d", variant)
	}
	reason += fmt.Sprintf(" variant_id=%d", variant)
	if photo > 0 {
		label += fmt.Sprintf(", фото №%d", photo)
		reason += fmt.Sprintf(" photo=%d", photo)
	}
	return editorInvalid(reason, label+": "+message)
}

// Attribute keys come from the client. Only log known schema keys.
func invalidEditorAttribute(scope, code string) error {
	reason := "attribute_invalid scope=" + scope
	switch code {
	case "wintering_type", "fruiting", "leaf_coloring", "growth_habit", "light_level", "pet_safety", "watering", "care_level", "flowering", "humidity", "pot_diameter_cm", "height_cm":
		reason += " attribute=" + code
	}
	return editorInvalid(reason, fmt.Sprintf("атрибут %s не разрешён для %s или имеет неверное значение", code, scope))
}
