package catalogeditor

import (
	"net/url"
	"slices"
	"strings"
)

// These two promotional slides belong to Wildberries. Restrict the exception
// to their object keys in our bucket, including the mirror's size aliases.
func isOzonExcludedSlide(src string) bool {
	u, err := url.Parse(src)
	if err != nil || !strings.EqualFold(u.Hostname(), "s3.twcstorage.ru") {
		return false
	}
	key, ok := strings.CutPrefix(u.Path, "/ficusin-photos/products/")
	if !ok {
		return false
	}
	id, file, ok := strings.Cut(key, "-")
	if !ok || (id != "aeef859a70403ddf" && id != "c8b64259dfa17db4") {
		return false
	}
	switch file {
	case "large.jpg", "card.jpg", "original.jpg", "original.png", "original.webp", "original.jpeg":
		return true
	}
	return false
}

// OzonPhotos never mutates the editor's shared order or another channel.
func OzonPhotos(images []string) []string {
	return slices.DeleteFunc(slices.Clone(images), isOzonExcludedSlide)
}
