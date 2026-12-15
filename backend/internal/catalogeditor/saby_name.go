package catalogeditor

import (
	"regexp"
	"strings"
)

var sabyPotSuffix = regexp.MustCompile(`(?i)\s+[dд]\s*(\d+(?:[.,]\d+)?)(?:\s*см)?$`)
var sabyPotToken = regexp.MustCompile(`(?i)(?:^|\s)[dд]\s*(\d+(?:[.,]\d+)?)(?:\s*см)?(?:\s|$)`)

// SabyVariantName preserves an existing diameter inside the name. Older
// editors appended another D12 to names such as "Орхидея D12 Микс".
func SabyVariantName(name, diameter string) string {
	name = strings.TrimSpace(sabyPotSuffix.ReplaceAllString(strings.TrimSpace(name), ""))
	for _, match := range sabyPotToken.FindAllStringSubmatch(name, -1) {
		if strings.ReplaceAll(match[1], ",", ".") == strings.ReplaceAll(diameter, ",", ".") {
			return name
		}
	}
	return name + " D" + diameter
}

// SabyReadbackName accepts only redundant diameter suffixes and spacing.
// A different diameter or a change to any other word remains a mismatch.
func SabyReadbackName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if match := sabyPotSuffix.FindStringSubmatch(name); match != nil {
		return SabyVariantName(name, match[1])
	}
	return name
}
