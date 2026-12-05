package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

const flowwowPageLimit = 2 << 20

var flowwowProductPath = regexp.MustCompile(`^/(?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_-]+/?$`)

func storefrontProductURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Opaque != "" || u.RawPath != "" || u.Path == "" || (u.Host != "" && u.Scheme != "https") || (u.Scheme != "" && (u.Host != "flowwow.com" || u.Scheme != "https")) {
		return nil
	}
	if u.Host == "" && !strings.Contains(u.Path, "/") {
		u.Path = "/flowers/" + u.Path
	}
	if !strings.HasPrefix(u.Path, "/") {
		u.Path = "/" + u.Path
	}
	for _, segment := range strings.Split(strings.ToLower(u.Path), "/") {
		switch segment {
		case "captcha", "challenge", "login", "auth", "security":
			return nil
		}
	}
	if !flowwowProductPath.MatchString(u.Path) {
		return nil
	}
	return &url.URL{Scheme: "https", Host: "flowwow.com", Path: strings.TrimRight(u.Path, "/") + "/"}
}

func storefrontImage(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !isFlowwowPhotoURL(raw) || !strings.HasPrefix(u.Path, "/data/flowers/") {
		return ""
	}
	return raw
}

// Requests use a separate, cookie-free client. Redirects can only canonicalize
// the same product on the same origin. A challenge or missing identity is inconclusive.
func (c *FlowwowClient) storefrontGallery(ctx context.Context, card *FlowwowProduct) []string {
	if card == nil || strings.TrimSpace(card.Name) == "" {
		return nil
	}
	target := storefrontProductURL(card.URL)
	if target == nil {
		return nil
	}
	client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		canonical := storefrontProductURL(req.URL.String())
		if len(via) > 2 || canonical == nil || req.URL.RawQuery != "" || path.Base(canonical.Path) != path.Base(target.Path) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	if c.storefrontClient != nil {
		client.Transport = c.storefrontClient.Transport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "text/html")
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK || kind != "text/html" || res.ContentLength > flowwowPageLimit {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, flowwowPageLimit+1))
	if err != nil || len(body) > flowwowPageLimit {
		return nil
	}
	return parseStorefrontGallery(body, target, card)
}

func storefrontWords(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ")
}

func parseStorefrontGallery(body []byte, target *url.URL, card *FlowwowProduct) []string {
	slug := path.Base(target.Path)
	samePage := func(raw string) bool { u := storefrontProductURL(raw); return u != nil && path.Base(u.Path) == slug }
	name := storefrontWords(card.Name)
	sameName := func(title string) bool {
		return name != "" && strings.Contains(" "+storefrontWords(title)+" ", " "+name+" ")
	}
	var title, cover, pageType string
	var gallery []string
	var canonical bool
	z := html.NewTokenizer(bytes.NewReader(body))
	inHead, headComplete := false, false
	for {
		token := z.Next()
		if token == html.ErrorToken {
			if z.Err() != io.EOF {
				return nil
			}
			break
		}
		if token == html.EndTagToken {
			if t := z.Token(); t.Data == "head" && inHead {
				headComplete = true
				inHead = false
			}
			continue
		}
		if token != html.StartTagToken && token != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		if t.Data == "body" && inHead {
			inHead = false
			headComplete = true
		}
		if t.Data == "head" {
			inHead = true
			continue
		}
		attr := func(key string) string {
			for _, a := range t.Attr {
				if a.Key == key {
					return a.Val
				}
			}
			return ""
		}
		if t.Data == "iframe" && (strings.Contains(strings.ToLower(attr("src")), "captcha") || strings.HasPrefix(attr("src"), "https://challenges.cloudflare.com/")) {
			return nil
		}
		if t.Data == "form" && strings.Contains(strings.ToLower(attr("action")), "captcha") {
			return nil
		}
		if inHead && t.Data == "title" && z.Next() == html.TextToken {
			text := strings.ToLower(string(z.Text()))
			if strings.Contains(text, "captcha") || strings.Contains(text, "just a moment") || strings.Contains(text, "проверка безопасности") {
				return nil
			}
		}
		if inHead && t.Data == "link" && slices.Contains(strings.Fields(strings.ToLower(attr("rel"))), "canonical") {
			if !samePage(attr("href")) {
				return nil
			}
			canonical = true
		}
		if inHead && t.Data == "meta" {
			switch strings.ToLower(attr("property")) {
			case "og:url":
				if !samePage(attr("content")) {
					return nil
				}
				canonical = true
			case "og:type":
				pageType = strings.ToLower(attr("content"))
			case "og:title":
				if title != "" && title != attr("content") {
					return nil
				}
				title = attr("content")
			case "og:image":
				if cover == "" {
					cover = attr("content")
				}
			}
		}
		if t.Data == "script" && strings.EqualFold(attr("type"), "application/ld+json") && z.Next() == html.TextToken {
			var value any
			if json.Unmarshal(z.Text(), &value) != nil {
				continue
			}
			for _, p := range storefrontProductEntities(value) {
				productName, _ := p["name"].(string)
				if !sameName(productName) {
					continue
				}
				if raw, ok := p["url"].(string); ok {
					if !samePage(raw) {
						continue
					}
					canonical = true
				} else if !canonical || storefrontWords(productName) != name {
					continue
				}
				// Ignore recommended products with different identities; conflicting
				// galleries for two matching entities cannot identify the cover.
				if imgs := storefrontProductImages(p["image"]); len(imgs) > 0 {
					if len(gallery) > 0 && !slices.Equal(gallery, imgs) {
						return nil
					}
					gallery = imgs
				}
			}
		}
	}
	if !canonical || !headComplete || title != "" && !sameName(title) || pageType != "" && pageType != "product" && pageType != "product.item" {
		return nil
	}
	if cover != "" && sameName(title) {
		cover = storefrontImage(cover)
		if cover == "" {
			return nil
		}
		if len(gallery) == 0 {
			return []string{cover}
		}
		// Social previews can use a different CDN size of the same original.
		a, _ := url.Parse(cover)
		b, _ := url.Parse(gallery[0])
		if path.Base(a.Path) != path.Base(b.Path) || path.Base(path.Dir(a.Path)) != path.Base(path.Dir(b.Path)) {
			return nil
		}
	}
	return gallery
}

func storefrontProductEntities(value any) []map[string]any {
	var result []map[string]any
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			result = append(result, storefrontProductEntities(item)...)
		}
	case map[string]any:
		if v["@type"] == "Product" {
			result = append(result, v)
		}
		if graph, ok := v["@graph"].([]any); ok {
			result = append(result, storefrontProductEntities(graph)...)
		}
	}
	return result
}

func storefrontProductImages(value any) []string {
	items, ok := value.([]any)
	if !ok {
		items = []any{value}
	}
	if len(items) > 32 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		var src string
		switch v := item.(type) {
		case string:
			src = v
		case map[string]any:
			src, _ = v["contentUrl"].(string)
			if src == "" {
				src, _ = v["url"].(string)
			}
		}
		if storefrontImage(src) == "" || slices.Contains(out, src) {
			return nil
		}
		out = append(out, src)
	}
	return out
}
