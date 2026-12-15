package catalogeditor

import "testing"

func TestSabyVariantNameWithEmbeddedDiameter(t *testing.T) {
	const want = "Орхидея D12 Микс"
	for _, name := range []string{want, want + " D12"} {
		if got := SabyVariantName(name, "12"); got != want || SabyReadbackName(name) != want {
			t.Fatalf("unexpected name %q", got)
		}
	}
	for _, name := range []string{want + " D13", "Орхидея D13 Микс", "Орхидея D12 Микс белая", "Орхидея D120 Микс"} {
		if SabyReadbackName(name) == want {
			t.Fatalf("different name matched: %q", name)
		}
	}
}
