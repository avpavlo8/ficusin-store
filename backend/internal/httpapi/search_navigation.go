package httpapi

import (
	"bytes"
	"context"
	"html"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
)

type navigationLink struct{ path, name string }

// React replaces the initial public text and links at mount, just as on product pages.
func withPublicIntro(shell []byte, title, description string) []byte {
	body := `<div id="root"><main class="document-page customer-information" data-public-html><article><h1>` +
		html.EscapeString(title) + "</h1><p>" + html.EscapeString(description) + "</p></article></main></div>"
	return bytes.Replace(shell, []byte(`<div id="root"></div>`), []byte(body), 1)
}

// Plain navigation is available without scripts. With JS, React keeps its
// original cards, filters and batch size. No crawler-specific rendering.
func withNavigation(shell []byte, title string, links []navigationLink) []byte {
	if len(links) == 0 {
		return shell
	}
	var b strings.Builder
	b.WriteString("<nav><h2>" + html.EscapeString(title) + "</h2><ul>")
	for _, l := range links {
		b.WriteString(`<li><a href="` + html.EscapeString(l.path) + `">` + html.EscapeString(l.name) + "</a></li>")
	}
	b.WriteString("</ul></nav>")
	const end = "</main></div>"
	if bytes.Contains(shell, []byte(end)) {
		return bytes.Replace(shell, []byte(end), []byte(b.String()+end), 1)
	}
	return bytes.Replace(shell, []byte("</body>"), []byte("<noscript>"+b.String()+"</noscript></body>"), 1)
}

func homeNavigation(ctx context.Context, repo sitemapCatalog, collections sitemapCollections, shell []byte) []byte {
	const title = "Каталог Фикусина"
	r, ok := repo.(*cachedCatalogRepository)
	if !ok {
		return withNavigation(shell, title, buildHomeLinks(ctx, repo, collections))
	}
	r.mu.RLock()
	links, expiry, generation := r.homeLinks, r.homeExpiry, r.navGeneration
	r.mu.RUnlock()
	if time.Now().Before(expiry) {
		return withNavigation(shell, title, links)
	}
	value, _, _ := r.navLoads.Do("home", func() (any, error) {
		items := buildHomeLinks(ctx, repo, collections)
		r.mu.Lock()
		if generation == r.navGeneration && ctx.Err() == nil {
			r.homeLinks = items
			r.homeExpiry = time.Now().Add(publicCacheTTL)
		}
		r.mu.Unlock()
		return items, nil
	})
	return withNavigation(shell, title, value.([]navigationLink))
}
func buildHomeLinks(ctx context.Context, repo sitemapCatalog, collections sitemapCollections) []navigationLink {
	var links []navigationLink
	if repo != nil {
		if categories, err := repo.ListCategories(ctx); err == nil {
			for _, c := range categories {
				links = append(links, navigationLink{"/catalog/" + url.PathEscape(c.Slug), c.Name})
			}
		}
	}
	if collections != nil {
		if list, err := collections.ListCollections(ctx); err == nil {
			for _, c := range list {
				if c.Count > 0 {
					links = append(links, navigationLink{"/collections/" + url.PathEscape(c.Slug), c.Title})
				}
			}
		}
	}
	links = append(links, navigationLink{"/certificates", "Подарочные сертификаты"}, navigationLink{"/discounts", "Растения со скидкой"}, navigationLink{"/care", "Уход за растениями"}, navigationLink{"/contacts", "Контакты"}, navigationLink{"/delivery-and-returns", "Доставка и оплата"})
	return links
}

func productLink(product catalog.Product) navigationLink {
	return navigationLink{"/product/" + url.PathEscape(product.ID), product.Name}
}

func landingProducts(ctx context.Context, repo sitemapCatalog, branch *catalog.Category, categories []catalog.Category, collection string) ([]navigationLink, error) {
	var products []catalog.Product
	var err error
	if cached, ok := repo.(*cachedCatalogRepository); ok {
		products, err = cached.navigationProducts(ctx)
	} else {
		products, err = repo.ListAvailable(ctx)
	}
	if err != nil {
		return nil, err
	}
	parents := make(map[int64]*int64, len(categories))
	for _, c := range categories {
		parents[c.ID] = c.ParentID
	}
	var links []navigationLink
	for _, p := range products {
		if branch == nil {
			if collection != "" && slices.Contains(p.Collections, collection) {
				links = append(links, productLink(p))
			}
			continue
		}
		id := p.CategoryID
		for depth := 0; id != nil && depth < len(categories); depth++ {
			if *id == branch.ID {
				links = append(links, productLink(p))
				break
			}
			id = parents[*id]
		}
	}
	return links, nil
}

// Share a compact, read-only snapshot across all category and collection
// pages. Do not retain pictures, filter attributes or pricing data.
func (r *cachedCatalogRepository) navigationProducts(ctx context.Context) ([]catalog.Product, error) {
	r.mu.RLock()
	items, expiry, generation := r.navigation, r.navExpiry, r.navGeneration
	r.mu.RUnlock()
	if time.Now().Before(expiry) {
		return items, nil
	}
	value, err, _ := r.navLoads.Do("products", func() (any, error) {
		products, err := r.source.ListAvailable(ctx)
		if err != nil {
			return nil, err
		}
		items := make([]catalog.Product, 0, len(products))
		for _, p := range products {
			items = append(items, catalog.Product{ID: p.ID, Name: p.Name, CategoryID: p.CategoryID, Collections: p.Collections})
		}
		r.mu.Lock()
		if generation == r.navGeneration {
			r.navigation = items
			r.navExpiry = time.Now().Add(publicCacheTTL)
		}
		r.mu.Unlock()
		return items, nil
	})
	if err != nil {
		return nil, err
	}
	return value.([]catalog.Product), nil
}

func itemList(base string, links []navigationLink) map[string]any {
	list := make([]map[string]any, 0, len(links))
	for i, l := range links {
		list = append(list, map[string]any{"@type": "ListItem", "position": i + 1, "name": l.name, "url": base + l.path})
	}
	return map[string]any{"@type": "ItemList", "itemListElement": list, "numberOfItems": len(list)}
}
