package admin

import (
	"slices"
	"testing"
)

func TestOzonExcludeOnlyTwoWBSlidesPreservingSelectedCover(t *testing.T) {
	const base = "https://s3.twcstorage.ru/ficusin-photos/products/"
	const cover = base + "abcdef1234567890-card.jpg"
	const keep = base + "aeef859a70403ddf2-large.jpg"
	const other = "https://other.example/ficusin-photos/products/aeef859a70403ddf-large.jpg"
	urls := []string{keep, base + "aeef859a70403ddf-large.jpg", base + "c8b64259dfa17db4-card.jpg?rev=1", cover, base + "aeef859a70403ddf-card.jpg", base + "c8b64259dfa17db4-large.jpg", other}
	orig := slices.Clone(urls)
	v := EditorVariantPlan{PhotoCovers: map[string]string{"ozon": cover}}
	ch := EditorChannel{Gallery: &urls}
	out := v.publicationGallery("ozon", ch)
	if out == nil || !slices.Equal(*out, []string{cover, keep, other}) {
		t.Fatal("wrong Ozon gallery", out)
	}
	for _, c := range []string{"wb", "flowwow"} {
		if !slices.Equal(*v.publicationGallery(c, ch), orig) {
			t.Fatalf("changed %s", c)
		}
	}
}
