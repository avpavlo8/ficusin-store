package integration

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Verified readonly on native card1101 (2026-11-13), matching the official
// WNCCards/Blocks/DescriptionEditor JsonML value passed to RichEditor.
const sabyEditorDescriptionVersion = "2"

func sabyEditorDescription(text string) (json.RawMessage, error) {
	if sabyEditorDescriptionVersion == "" {
		return nil, errors.New("Формат описания СБИС ещё не подтверждён; карточка не отправлена")
	}
	paragraphs := []any{}
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n") {
		paragraphs = append(paragraphs, []any{"p", map[string]string{"version": sabyEditorDescriptionVersion}, line})
	}
	return json.Marshal(paragraphs)
}

func sabyEditorDescriptionMatches(raw, expected json.RawMessage) bool {
	if sabyEditorJSONEqual(raw, expected) {
		return true
	}
	actual, ok := sabyDescriptionParagraphs(raw)
	want, expectedOK := sabyDescriptionParagraphs(expected)
	return ok && expectedOK && slices.Equal(actual, want)
}

// Saby's RichEditor can omit empty paragraphs and change the JSON used for
// formatting. Verify the text of each non-empty paragraph in order. Unknown
// nodes may contain content that we cannot verify and must fail closed.
func sabyDescriptionParagraphs(raw json.RawMessage) ([]string, bool) {
	var nodes [][]any
	if err := json.Unmarshal(raw, &nodes); err != nil {
		return nil, false
	}
	var paragraphs []string
	for _, node := range nodes {
		if len(node) == 0 || node[0] != "p" {
			return nil, false
		}
		children := node[1:]
		if len(children) > 0 {
			if _, attributes := children[0].(map[string]any); attributes {
				children = children[1:]
			}
		}
		var line strings.Builder
		for _, child := range children {
			if tag, ok := child.([]any); ok && len(tag) == 1 && tag[0] == "br" {
				line.WriteByte('\n')
				continue
			}
			text, ok := child.(string)
			if !ok {
				return nil, false
			}
			line.WriteString(text)
		}
		if text := strings.Join(strings.Fields(line.String()), " "); text != "" {
			paragraphs = append(paragraphs, text)
		}
	}
	return paragraphs, true
}
