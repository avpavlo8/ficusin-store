package integration

import (
	"encoding/json"
	"errors"
	"strings"
)

// Verified readonly on native card1101 (2026-11-13), matching the official
// WNCCards/Blocks/DescriptionEditor JsonML value passed to RichEditor.
const sabyEditorDescriptionVersion = "2"

func sabyEditorDescription(text string) (json.RawMessage, error) {
	if sabyEditorDescriptionVersion == "" {
		return nil, errors.New("Формат описания СБИС ещё не подтверждён; карточка не отправлена")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return json.RawMessage(`[]`), nil
	}
	paragraphs := []any{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		paragraphs = append(paragraphs, []any{"p", map[string]string{"version": sabyEditorDescriptionVersion}, line})
	}
	return json.Marshal(paragraphs)
}

// Saby can reserialize the same description with inline nodes, paragraph
// metadata and empty paragraphs. Compare the readable text before escalating.
func sabyEditorDescriptionMatches(actual, expected json.RawMessage) bool {
	if sabyEditorJSONEqual(actual, expected) {
		return true
	}

	got, ok := sabyDescriptionText(actual)
	want, valid := sabyDescriptionText(expected)
	return ok && valid && got == want
}

func appendSabyDescriptionText(text *strings.Builder, value any) bool {
	switch node := value.(type) {
	case nil:
		return true
	case string:
		text.WriteString(node)
	case []any:
		if len(node) == 0 {
			return true
		}
		start := 0
		var block bool
		if tag, ok := node[0].(string); ok {
			switch strings.ToLower(tag) {
			case "p", "div", "br", "li", "ul", "ol", "body", "html", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6":
				block = true
				text.WriteByte(' ')
			case "span", "strong", "b", "em", "i", "u", "a", "s", "strike", "sub", "sup":
			default:
				return false
			}
			start = 1
			if len(node) > 1 {
				if _, ok := node[1].(map[string]any); ok {
					start++
				}
			}
		}
		for _, child := range node[start:] {
			if !appendSabyDescriptionText(text, child) {
				return false
			}
		}
		if block {
			text.WriteByte(' ')
		}
	default:
		return false
	}
	return true
}

func sabyDescriptionText(raw json.RawMessage) (string, bool) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	if encoded, ok := value.(string); ok {
		var nested any
		if json.Unmarshal([]byte(encoded), &nested) == nil {
			if _, ok := nested.([]any); ok {
				value = nested
			}
		}
	}
	var text strings.Builder
	if !appendSabyDescriptionText(&text, value) {
		return "", false
	}
	rendered := strings.Map(func(r rune) rune {
		switch r {
		case '\u00ad', '\u200b', '\ufeff':
			return -1 // Rich-editor formatting and empty-line markers.
		}
		return r
	}, text.String())
	return strings.Join(strings.Fields(rendered), " "), true
}
