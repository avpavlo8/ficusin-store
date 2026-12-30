package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/avpavlo8/ficusin-store/backend/internal/catalog"
)

// Адреса, которые приложение рисует в браузере. Сервер знает о них ровно
// затем, чтобы отвечать «404» на выдуманный адрес и не отвечать им на
// настоящий: раньше любой набор букв возвращал «200 ОК», и поисковики
// заводили в индекс пустые страницы, которых у магазина нет.
var appRoutes = map[string]bool{
	"/certificates":          true,
	"/discounts":             true,
	"/care":                  true,
	"/care/mealybug":         true,
	"/care/spider-mite":      true,
	"/care/yellow-leaves":    true,
	"/care/root-problems":    true,
	"/":                      true,
	"/login":                 true,
	"/register":              true,
	"/account":               true,
	"/account/profile":       true,
	"/account/favorites":     true,
	"/account/reviews":       true,
	"/account/chat":          true,
	"/admin":                 true,
	"/cart":                  true,
	"/checkout":              true,
	"/favorites":             true,
	"/offer":                 true,
	"/privacy":               true,
	"/personal-data-consent": true,
	"/requisites":            true,
	"/delivery-and-returns":  true,
	"/contacts":              true,
	"/chat":                  true,
}

func knownAppRoute(path string) bool {
	if appRoutes[path] {
		return true
	}
	// Карточка товара и отдельный заказ — адреса с переменной частью.
	return productSlug(path) != "" || strings.HasPrefix(path, "/account/orders/") || landingSlug(path, "/catalog/") != "" || landingSlug(path, "/collections/") != ""
}

func landingSlug(path, prefix string) string {
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	slug := strings.TrimPrefix(path, prefix)
	if slug == "" || strings.Contains(slug, "/") {
		return ""
	}
	if decoded, err := url.PathUnescape(slug); err == nil {
		return decoded
	}
	return ""
}

type sitemapCatalog interface {
	ListAvailable(context.Context) ([]catalog.Product, error)
	ListCategories(context.Context) ([]catalog.Category, error)
}

type sitemapCollections interface {
	ListCollections(context.Context) ([]catalog.Collection, error)
}

type sitemapURL struct {
	Location   string `xml:"loc"`
	Changefreq string `xml:"changefreq,omitempty"`
	Priority   string `xml:"priority,omitempty"`
}

type sitemapSet struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

// Карта сайта собирается на лету. Файл, который надо обновлять руками,
// устареет к пятнице: каталог приезжает из Saby каждый день.
//
// Пустой каталог — не повод отдавать ошибку: статические страницы магазина
// существуют независимо от того, ответила ли база.
func sitemapHandler(logger *slog.Logger, repository sitemapCatalog, collections sitemapCollections, configuredBase string) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		base := canonicalBase(configuredBase)
		set := sitemapSet{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9"}
		for _, path := range []string{"/", "/certificates", "/discounts", "/delivery-and-returns", "/contacts", "/offer", "/privacy", "/personal-data-consent", "/requisites", "/care", "/care/mealybug", "/care/spider-mite", "/care/yellow-leaves", "/care/root-problems"} {
			set.URLs = append(set.URLs, sitemapURL{
				Location: base + path, Changefreq: "weekly", Priority: "0.8",
			})
		}
		if repository != nil {
			products, err := repository.ListAvailable(request.Context())
			if err != nil {
				logger.Error("sitemap catalog failed", "error", err)
			}
			for _, product := range products {
				set.URLs = append(set.URLs, sitemapURL{
					Location: base + "/product/" + url.PathEscape(product.ID), Changefreq: "daily", Priority: "0.6",
				})
			}
			categories, categoryErr := repository.ListCategories(request.Context())
			if categoryErr != nil {
				logger.Error("sitemap categories failed", "error", categoryErr)
			} else {
				parents := make(map[int64]*int64, len(categories))
				visible := make(map[int64]bool)
				for _, category := range categories {
					parents[category.ID] = category.ParentID
				}
				for _, product := range products {
					current := product.CategoryID
					for current != nil && !visible[*current] {
						visible[*current] = true
						current = parents[*current]
					}
				}
				for _, category := range categories {
					if visible[category.ID] {
						set.URLs = append(set.URLs, sitemapURL{Location: base + "/catalog/" + url.PathEscape(category.Slug), Changefreq: "daily", Priority: "0.7"})
					}
				}
			}
		}
		if collections != nil {
			items, err := collections.ListCollections(request.Context())
			if err != nil {
				logger.Error("sitemap collections failed", "error", err)
			} else {
				for _, item := range items {
					set.URLs = append(set.URLs, sitemapURL{Location: base + "/collections/" + url.PathEscape(item.Slug), Changefreq: "daily", Priority: "0.7"})
				}
			}
		}
		response.Header().Set("Content-Type", "application/xml; charset=utf-8")
		response.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = response.Write([]byte(xml.Header))
		_ = xml.NewEncoder(response).Encode(set)
	})
}

// За обратным прокси Timeweb схема приходит заголовком, иначе ссылки в карте
// сайта уедут на http и поисковик посчитает их отдельными страницами.
func canonicalBase(configured string) string {
	configured = strings.TrimSpace(configured)
	parsed, err := url.Parse(configured)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "https://ficusin.ru"
	}
	return strings.TrimRight(parsed.Scheme+"://"+parsed.Host, "/")
}

// canonicalHostRedirect unifies the public www/non-www copies without
// breaking Timeweb's technical hostname and health checks.
func canonicalHostRedirect(configured string, next http.Handler) http.Handler {
	base := canonicalBase(configured)
	parsed, _ := url.Parse(base)
	canonicalHost := strings.ToLower(parsed.Host)
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		host := strings.ToLower(request.Host)
		forwardedProto := strings.ToLower(strings.TrimSpace(strings.Split(request.Header.Get("X-Forwarded-Proto"), ",")[0]))
		isHTTP := forwardedProto == "http" || (forwardedProto == "" && request.TLS == nil)
		if host == "www."+canonicalHost || (host == canonicalHost && isHTTP && parsed.Scheme == "https") {
			target := base + request.URL.RequestURI()
			http.Redirect(response, request, target, http.StatusPermanentRedirect)
			return
		}
		next.ServeHTTP(response, request)
	})
}

// ——— Заголовки карточки товара ———
//
// Страница собирается в браузере, поэтому в HTML у всех адресов лежал один
// заголовок на весь магазин: карточка фикуса в выдаче выглядела так же, как
// главная. Поисковику этого хватает, чтобы не показать товар по запросу с его
// названием. Здесь сервер подменяет заголовок, описание и добавляет разметку
// с ценой и наличием — по ней цену показывают прямо в результатах поиска.

type productMetaCatalog interface {
	DetailBySlug(context.Context, string) (catalog.ProductDetail, error)
}

var (
	titlePattern       = regexp.MustCompile(`(?s)<title>.*?</title>`)
	descriptionPattern = regexp.MustCompile(`(?is)<meta\s+name=["']description["']\s+content=["'][^"']*["']\s*/?>`)
)

type routeMeta struct {
	Title, Description string
	Index              bool
}

const (
	brandLogoPath       = "/assets/brand/graphite-v1/wordmark-graphite.png"
	brandShareImagePath = "/assets/brand/graphite-v1/og.png"
)

var publicRouteMeta = map[string]routeMeta{
	"/personal-data-consent": {"Согласие на обработку персональных данных — Фикусин", "Отдельное согласие пользователя на обработку данных магазина Фикусин.", true},
	"/certificates":          {"Подарочный сертификат на растения — Фикусин", "Выберите сумму и добавьте поздравление. Электронный сертификат или бланк для печати. Можно тратить частями в магазине Фикусин в Рязани.", true},
	"/discounts":             {"Растения со скидкой — Фикусин", "Растения, вернувшиеся после доставки и проходящие восстановление. Индивидуальная скидка с учётом состояния каждого экземпляра. Посмотрите растение в магазине в Рязани.", true},
	"/care":                  {"Помощь комнатным растениям — Фикусин", "Понятные инструкции: мучнистый червец, паутинный клещ, жёлтые листья и проблемы с корнями. Как распознать причину и помочь растению.", true},
	"/care/mealybug":         {"Мучнистый червец на комнатных растениях: что делать — Фикусин", "Как распознать мучнистого червеца, удалить видимых вредителей, выбрать обработку и проверить результат.", true},
	"/care/spider-mite":      {"Паутинный клещ на комнатных растениях: что делать — Фикусин", "Первые признаки паутинного клеща, проверка листьев, план обработки и наблюдение после неё.", true},
	"/care/yellow-leaves":    {"Почему желтеют листья комнатных растений — Фикусин", "Как проверить полив, свет и вредителей, найти причину пожелтения листьев и выбрать подходящее действие.", true},
	"/care/root-problems":    {"Проблемы с корнями: перелив, пересушка и гниль — Фикусин", "Как отличить пересушку от переувлажнения, проверить корни и понять, когда нужна пересадка.", true},
	"/":                      {"Фикусин — комнатные растения в Рязани с доставкой по России", "Комнатные растения, кашпо и всё для ухода. Магазин «Фикусин» в Рязани, доставка по России и самовывоз на Новосёлов, 40А.", true},
	"/delivery-and-returns":  {"Доставка и оплата комнатных растений — Фикусин", "Самовывоз в Рязани и доставка растений СДЭК по России. Условия оплаты, упаковки и получения заказа.", true},
	"/chat":                  {"Чат с Фикусином", "Помощь сотрудника магазина с растениями и заказами.", false},
	"/contacts":              {"Контакты магазина растений Фикусин в Рязани", "Магазин комнатных растений «Фикусин»: Рязань, улица Новосёлов, 40А. Телефон, Telegram и часы работы.", true},
	"/requisites":            {"Реквизиты магазина Фикусин", "Реквизиты интернет-магазина комнатных растений «Фикусин».", true},
	"/offer":                 {"Публичная оферта — Фикусин", "Условия продажи товаров интернет-магазином «Фикусин».", true},
	"/privacy":               {"Политика конфиденциальности — Фикусин", "Политика обработки и защиты персональных данных интернет-магазина «Фикусин».", true},
}

func withRouteMeta(base, path string, shell []byte) []byte {
	if strings.HasPrefix(path, "/product/") || landingSlug(path, "/catalog/") != "" || landingSlug(path, "/collections/") != "" {
		return shell
	}
	meta, public := publicRouteMeta[path]
	if !public {
		meta = routeMeta{Title: "Фикусин", Description: "Интернет-магазин комнатных растений «Фикусин».", Index: false}
	}
	var structured any
	if meta.Index && path != "/" && !strings.HasPrefix(path, "/care/") {
		typ := "WebPage"
		if path == "/contacts" {
			typ = "ContactPage"
		}
		structured = map[string]any{"@context": "https://schema.org", "@type": typ, "url": base + path, "name": meta.Title, "about": map[string]string{"@id": base + "/#organization"}}
	}
	if public && strings.HasPrefix(path, "/care/") {
		structured = map[string]any{
			"@context": "https://schema.org", "@type": "Article",
			"headline": strings.TrimSuffix(meta.Title, " — Фикусин"), "description": meta.Description,
			"url": base + path, "mainEntityOfPage": base + path, "inLanguage": "ru-RU",
			"datePublished": "2026-10-14", "dateModified": "2026-10-14",
			"author": map[string]any{"@type": "Organization", "name": "Фикусин", "url": base, "logo": base + brandLogoPath},
		}
	}
	if meta.Index {
		shell = withPublicIntro(shell, strings.TrimSuffix(meta.Title, " — Фикусин"), meta.Description)
		if path == "/care" {
			var links []navigationLink
			for _, article := range []string{"/care/mealybug", "/care/spider-mite", "/care/yellow-leaves", "/care/root-problems"} {
				links = append(links, navigationLink{article, strings.TrimSuffix(publicRouteMeta[article].Title, " — Фикусин")})
			}
			shell = withNavigation(shell, "Статьи об уходе", links)
		} else if path != "/" {
			shell = withNavigation(shell, "Фикусин", []navigationLink{{"/", "Каталог растений"}, {"/care", "Уход за растениями"}})
		}
	}
	return applyRouteMeta(base, path, shell, meta, structured, "")
}

func applyRouteMeta(base, path string, shell []byte, meta routeMeta, structured any, image string) []byte {
	page := titlePattern.ReplaceAllLiteral(shell, []byte("<title>"+html.EscapeString(meta.Title)+"</title>"))
	page = descriptionPattern.ReplaceAllLiteral(page, []byte(`<meta name="description" content="`+html.EscapeString(meta.Description)+`">`))
	head := strings.Builder{}
	if meta.Index {
		head.WriteString(`<link rel="canonical" href="` + html.EscapeString(base+path) + `">` + "\n")
	} else {
		head.WriteString(`<meta name="robots" content="noindex,nofollow">` + "\n")
	}
	head.WriteString(`<meta property="og:type" content="website">` + "\n")
	head.WriteString(`<meta property="og:title" content="` + html.EscapeString(meta.Title) + `">` + "\n")
	head.WriteString(`<meta property="og:description" content="` + html.EscapeString(meta.Description) + `">` + "\n")
	head.WriteString(`<meta property="og:url" content="` + html.EscapeString(base+path) + `">` + "\n")
	writeShareImage(&head, base, image, meta.Title)
	if path == "/" && structured == nil {
		head.WriteString(`<link rel="preload" as="image" fetchpriority="high" href="/assets/redesign/home-hero-4k.webp">` + "\n")
		structured = map[string]any{"@context": "https://schema.org", "@graph": []any{
			map[string]any{"@type": "Store", "@id": base + "/#organization", "name": "Фикусин", "url": base, "telephone": "+79156151100", "logo": base + brandLogoPath, "image": base + "/assets/redesign/home-hero-4k.webp", "address": map[string]any{"@type": "PostalAddress", "streetAddress": "ул. Новосёлов, 40А", "addressLocality": "Рязань", "addressCountry": "RU"}, "openingHoursSpecification": []any{map[string]any{"@type": "OpeningHoursSpecification", "dayOfWeek": []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}, "opens": "08:00", "closes": "20:00"}}, "specialOpeningHoursSpecification": []any{
				map[string]any{"@type": "OpeningHoursSpecification", "validFrom": "2026-12-31", "validThrough": "2026-12-31", "opens": "08:00", "closes": "16:00"},
				map[string]any{"@type": "OpeningHoursSpecification", "validFrom": "2027-01-01", "validThrough": "2027-01-03", "opens": "00:00", "closes": "00:00"},
			}, "sameAs": []string{"https://t.me/ficusin62", "https://vk.ru/ficusin", "https://www.instagram.com/ficusin_62/", "https://max.ru/channel_ficusin"}},
			map[string]any{"@type": "WebSite", "@id": base + "/#website", "name": "Фикусин", "url": base, "publisher": map[string]any{"@id": base + "/#organization"}, "inLanguage": "ru-RU"},
		}}
	}
	if structured != nil {
		if encoded, err := json.Marshal(structured); err == nil {
			head.WriteString(`<script type="application/ld+json">` + string(encoded) + `</script>` + "\n")
		}
	}
	return bytes.Replace(page, []byte("</head>"), []byte(head.String()+"</head>"), 1)
}

func withLandingMeta(ctx context.Context, logger *slog.Logger, repository sitemapCatalog, collections sitemapCollections, base, path string, shell []byte) ([]byte, int) {
	var title, description, image string
	var branch *catalog.Category
	var categories []catalog.Category
	collectionSlug := landingSlug(path, "/collections/")
	if slug := landingSlug(path, "/catalog/"); slug != "" && repository != nil {
		items, err := repository.ListCategories(ctx)
		if err != nil {
			logger.Error("category landing meta failed", "error", err)
			return shell, http.StatusServiceUnavailable
		}
		for _, item := range items {
			if item.Slug == slug {
				branch = &item
				categories = items
				title = item.Name
				description = "Купить " + item.Name + " в магазине «Фикусин»: актуальные цены и наличие, самовывоз в Рязани и доставка по России."
				break
			}
		}
	} else if slug := landingSlug(path, "/collections/"); slug != "" && collections != nil {
		items, err := collections.ListCollections(ctx)
		if err != nil {
			logger.Error("collection landing meta failed", "error", err)
			return shell, http.StatusServiceUnavailable
		}
		for _, item := range items {
			if item.Slug == slug {
				title = item.Title
				description = strings.TrimSpace(item.Note)
				if strings.TrimSpace(item.CoverURL) != "" {
					image = absoluteFeedURL(base, item.CoverURL)
				}
				if description == "" {
					description = "Подборка «" + item.Title + "» от магазина растений «Фикусин». Доставка по Рязани и России."
				}
				break
			}
		}
	}
	if title == "" {
		return shell, http.StatusNotFound
	}
	pageTitle := title
	if collectionSlug != "" {
		pageTitle = "Подборка «" + title + "»"
	}
	meta := routeMeta{Title: pageTitle + " — купить в Рязани с доставкой | Фикусин", Description: description, Index: true}
	page := map[string]any{"@type": "CollectionPage", "@id": base + path + "#page", "name": title, "description": description, "url": base + path, "inLanguage": "ru-RU"}
	structured := map[string]any{"@context": "https://schema.org", "@graph": []any{
		page,
		map[string]any{"@type": "BreadcrumbList", "itemListElement": []any{
			map[string]any{"@type": "ListItem", "position": 1, "name": "Главная", "item": base + "/"},
			map[string]any{"@type": "ListItem", "position": 2, "name": "Каталог", "item": base + "/#catalog"},
			map[string]any{"@type": "ListItem", "position": 3, "name": title, "item": base + path},
		}},
	}}
	shell = withPublicIntro(shell, pageTitle, description)
	if repository != nil {
		items, err := landingProducts(ctx, repository, branch, categories, collectionSlug)
		if err != nil {
			logger.Warn("catalog links unavailable", "error", err)
		} else if len(items) > 0 {
			shell = withNavigation(shell, "Товары", items)
			page["mainEntity"] = itemList(base, items)
		}
	}
	return applyRouteMeta(base, path, shell, meta, structured, image), http.StatusOK
}

func writeShareImage(head *strings.Builder, base, image, alt string) {
	head.WriteString(`<meta property="og:locale" content="ru_RU"><meta property="og:site_name" content="Фикусин">` + "\n")
	fallback := image == ""
	if fallback {
		image = base + brandShareImagePath
	}
	head.WriteString(`<meta property="og:image" content="` + html.EscapeString(image) + `">` + "\n")
	if !fallback && alt != "" {
		head.WriteString(`<meta property="og:image:alt" content="` + html.EscapeString(alt) + `">` + "\n")
	}
	if fallback {
		head.WriteString(`<meta property="og:image:width" content="1200">` + "\n")
		head.WriteString(`<meta property="og:image:height" content="630">` + "\n")
		head.WriteString(`<meta property="og:image:alt" content="Фикусин — комнатные растения">` + "\n")
	}
}

// Catalogue responses include a branded placeholder when no photo exists.
// Share cards use the brand image in that case; Product/Offer schema must not
// describe the placeholder as a photograph of the item.
func productMetaImage(base string, images []string) string {
	for _, image := range images {
		image = strings.TrimSpace(image)
		if image == "" {
			continue
		}
		parsed, err := url.Parse(image)
		if err != nil {
			continue
		}
		switch parsed.Path {
		case "/assets/hero-monstera.webp", "/assets/product-photo-pending.svg", "/assets/product-photo-pending-logo-v1.svg", "/assets/product-photo-pending-graphite-v1.svg":
			continue
		}
		return absoluteFeedURL(base, image)
	}
	return ""
}

func productSlug(path string) string {
	if !strings.HasPrefix(path, "/product/") {
		return ""
	}
	slug := strings.TrimPrefix(path, "/product/")
	if slug == "" || strings.Contains(slug, "/") {
		return ""
	}
	if decoded, err := url.PathUnescape(slug); err == nil {
		return decoded
	}
	return slug
}

// metrikaCounterPattern не пускает опечатку в страницу: номер счётчика —
// это цифры и ничего кроме, поэтому любое другое значение считается ошибкой
// настройки и не должно доехать до браузера в виде кода.
var metrikaCounterPattern = regexp.MustCompile(`^[0-9]{5,12}$`)
var searchVerificationPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,160}$`)

// withAnalytics вставляет счётчик Яндекс.Метрики в оболочку страницы.
//
// Номер живёт в настройках магазина, а не в сборке: владелец меняет его в
// панели без выкладки, и Docker-образ не носит в себе чужой аккаунт. Пустое
// или неверное значение означает отсутствие счётчика — лучше остаться без
// цифр, чем повесить сломанный скрипт на каждую страницу магазина.
// analyticsScript — тело загрузчика счётчика, которое отдаётся с нашего же
// адреса по /analytics.js.
//
// Политика безопасности намеренно запрещает встроенные скрипты: script-src
// разрешает только свой origin и mc.yandex.ru. Официальный сниппет Метрики —
// встроенный, и браузер его отклонял. Добавить ради счётчика unsafe-inline
// значило бы открыть дорогу любому внедрённому скрипту, поэтому загрузчик
// приезжает со своего адреса, а он уже подключает tag.js с разрешённого.
func analyticsScript(counter string) string {
	counter = strings.TrimSpace(counter)
	if !metrikaCounterPattern.MatchString(counter) {
		return ""
	}
	// Официальный сниппет Метрики рассчитан на заглушку ym, объявленную прямо
	// в HTML: tag.js потом её подхватывает. Здесь загрузчик вынесен в отдельный
	// файл, потому что политика безопасности запрещает встроенные скрипты, и в
	// таком виде подхвата не происходит — библиотека грузится, счётчик не
	// создаётся, вызовы копятся в очереди, отчёты пустые. Поэтому счётчик
	// создаётся явно, а накопленная очередь прогоняется через него.
	return `(function(){var w=window,d=document,id=` + counter + `,tag="https://mc.yandex.ru/metrika/tag.js";var options={webvisor:true,clickmap:true,trackLinks:true,accurateTrackBounce:true,ecommerce:"dataLayer"};w.dataLayer=w.dataLayer||[];var queued=[];if(typeof w.ym!=="function"){w.ym=function(){queued.push(arguments)};w.ym.a=queued;w.ym.l=1*new Date()}else if(w.ym.a){queued=w.ym.a}for(var j=0;j<d.scripts.length;j++){if(d.scripts[j].src===tag){return}}var s=d.createElement("script");s.async=1;s.src=tag;s.onload=function(){if(typeof w.ym==="function"&&!w.ym.a){w.ym(id,"init",options);return}if(!w.Ya||!w.Ya.Metrika2){return}var params={id:id};for(var k in options){params[k]=options[k]}var counter=new w.Ya.Metrika2(params);w.ym=function(cid,method){var rest=[].slice.call(arguments,2);if(typeof counter[method]==="function"){counter[method].apply(counter,rest)}};counter.hit(location.pathname+location.search);for(var q=0;q<queued.length;q++){if(queued[q][1]!=="init"){w.ym.apply(null,queued[q])}}queued.length=0};d.head.appendChild(s)})();`
}

// withAnalytics подключает счётчик к оболочке страницы.
//
// Номер живёт в настройках магазина, а не в сборке: владелец меняет его в
// панели без выкладки, и Docker-образ не носит в себе чужой аккаунт. Пустое
// или неверное значение означает отсутствие счётчика — лучше остаться без
// цифр, чем повесить сломанный скрипт на каждую страницу магазина.
func withAnalytics(shell []byte, counter string) []byte {
	counter = strings.TrimSpace(counter)
	if !metrikaCounterPattern.MatchString(counter) {
		return shell
	}
	// The storefront loads the script only after opt-in. No noscript pixel.
	return bytes.Replace(shell, []byte("</head>"), []byte(`<meta name="ficusin-analytics" content="/analytics.js"></head>`), 1)
}

func withSearchVerification(shell []byte, yandex, google string) []byte {
	head := strings.Builder{}
	yandex = strings.TrimSpace(yandex)
	google = strings.TrimSpace(google)
	if searchVerificationPattern.MatchString(yandex) {
		head.WriteString(`<meta name="yandex-verification" content="` + html.EscapeString(yandex) + `">` + "\n")
	}
	if searchVerificationPattern.MatchString(google) {
		head.WriteString(`<meta name="google-site-verification" content="` + html.EscapeString(google) + `">` + "\n")
	}
	if head.Len() == 0 {
		return shell
	}
	return bytes.Replace(shell, []byte("</head>"), []byte(head.String()+"</head>"), 1)
}

// Match the gallery order in ProductPage, including a shared cover before the selected size.
func firstGalleryPhoto(base string, detail catalog.ProductDetail) string {
	images := detail.Images
	if len(detail.Variants) > 0 && len(detail.Variants[0].Images) > 0 {
		images = detail.Variants[0].Images
	}
	photo := productMetaImage(base, append([]string{detail.Cover}, images...))
	if strings.HasPrefix(photo, "https://") {
		return photo
	}
	return ""
}

func withProductMeta(
	ctx context.Context,
	logger *slog.Logger,
	repository productMetaCatalog,
	base, slug string,
	shell []byte,
	requestedSKU ...string,
) ([]byte, string, error) {
	if repository == nil || slug == "" {
		return shell, "", nil
	}
	detail, err := repository.DetailBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			return shell, "", nil
		}
		logger.Error("product meta failed", "slug", slug, "error", err)
		return shell, "", err
	}
	if detail.Name == "" {
		return shell, "", nil
	}
	canonicalSlug := strings.TrimSpace(detail.ID)
	if canonicalSlug == "" {
		canonicalSlug = slug
	}
	canonicalPath := "/product/" + url.PathEscape(canonicalSlug)

	initialDetail := detail
	if len(requestedSKU) > 0 {
		detail = searchSelection(detail, requestedSKU[0])
	}
	title, description := productSearchMeta(detail)
	image := productMetaImage(base, detail.Images)

	offers := make([]map[string]any, 0, len(detail.Variants))
	for _, variant := range detail.Variants {
		availability := "https://schema.org/PreOrder"
		if variant.Stock > 0 {
			availability = "https://schema.org/InStock"
		} else if variant.HasIncomingStock || variant.ExpectedArrivalDate != "" {
			availability = "https://schema.org/OutOfStock"
		}
		offer := map[string]any{"@type": "Offer", "priceCurrency": "RUB", "availability": availability, "url": base + canonicalPath + "?sku=" + url.QueryEscape(variant.SKU), "sku": variant.SKU, "itemCondition": "https://schema.org/NewCondition"}
		offer["seller"] = map[string]string{"@type": "Store", "@id": base + "/#organization", "name": "Фикусин", "url": base}
		if variant.Price > 0 {
			offer["price"] = strconv.FormatFloat(variant.Price, 'f', 2, 64)
		}
		if variantImage := productMetaImage(base, variant.Images); variantImage != "" {
			offer["image"] = variantImage
		}
		offers = append(offers, offer)
	}
	productDescription := strings.TrimSpace(detail.ShortDescription)
	if productDescription == "" {
		productDescription = description
	}
	structured := map[string]any{
		"@context":    "https://schema.org",
		"@type":       "Product",
		"name":        detail.Name,
		"description": productDescription,
		"offers":      offers,
		"productID":   detail.ID,
	}
	structured["url"] = base + canonicalPath
	if len(detail.Variants) == 1 && detail.Variants[0].SKU != "" {
		structured["sku"] = detail.Variants[0].SKU
		if size := plantSize(detail); size != "" {
			structured["size"] = size
		}
		if len(initialDetail.Variants) > 1 {
			structured["url"] = offers[0]["url"]
		}
	}
	if detail.Latin != "" {
		structured["alternateName"] = detail.Latin
	}
	if image != "" {
		structured["image"] = image
	}
	if detail.ReviewsCount > 0 {
		structured["aggregateRating"] = map[string]any{"@type": "AggregateRating", "ratingValue": detail.Rating, "reviewCount": detail.ReviewsCount, "bestRating": 5, "worstRating": 1}
	}
	// Only published reviews from the public product detail may be described here.
	var reviews []map[string]any
	for _, r := range detail.Reviews {
		if r.Rating < 1 || r.Rating > 5 || strings.TrimSpace(r.Author) == "" || strings.TrimSpace(r.Text) == "" {
			continue
		}
		review := map[string]any{"@type": "Review", "author": map[string]any{"@type": "Person", "name": r.Author}, "reviewBody": r.Text, "reviewRating": map[string]any{"@type": "Rating", "ratingValue": r.Rating}}
		if r.Date != "" {
			review["datePublished"] = r.Date
		}
		reviews = append(reviews, review)
	}
	if len(reviews) > 0 {
		structured["review"] = reviews
	}
	if len(detail.Passport.FAQ) > 0 {
		questions := make([]map[string]any, 0, len(detail.Passport.FAQ))
		for _, item := range detail.Passport.FAQ {
			if strings.TrimSpace(item.Question) != "" && strings.TrimSpace(item.Answer) != "" {
				questions = append(questions, map[string]any{"@type": "Question", "name": item.Question, "acceptedAnswer": map[string]any{"@type": "Answer", "text": item.Answer}})
			}
		}
		if len(questions) > 0 {
			structured["subjectOf"] = map[string]any{"@type": "FAQPage", "mainEntity": questions}
		}
	}
	// json.Marshal экранирует «<», поэтому чужое описание не сможет закрыть
	// тег script и подсунуть свой код.
	encoded, err := json.Marshal(structured)
	if err != nil {
		logger.Error("product schema failed", "slug", slug, "error", err)
		encoded = nil
	}

	head := strings.Builder{}
	head.WriteString(`<link rel="canonical" href="` + html.EscapeString(base+canonicalPath) + "\">\n")
	head.WriteString(`<meta property="og:type" content="product">` + "\n")
	head.WriteString(`<meta property="og:title" content="` + html.EscapeString(title) + "\">\n")
	head.WriteString(`<meta property="og:description" content="` + html.EscapeString(description) + "\">\n")
	head.WriteString(`<meta property="og:url" content="` + html.EscapeString(base+canonicalPath) + "\">\n")
	writeShareImage(&head, base, image, detail.Name)
	if photo := firstGalleryPhoto(base, detail); photo != "" {
		head.WriteString(`<link rel="preload" as="image" fetchpriority="high" href="` + html.EscapeString(photo) + `">` + "\n")
	}
	if encoded != nil {
		head.WriteString(`<script type="application/ld+json">` + string(encoded) + "</script>\n")
	}
	// The public product data is already loaded for the HTML and metadata.
	// Marshal escapes HTML-sensitive characters inside the inert data block.
	if initialProduct, err := json.Marshal(initialDetail); err == nil {
		head.WriteString(`<script id="initial-product" type="application/json">` + string(initialProduct) + "</script>\n")
	} else {
		logger.Error("initial product JSON failed", "error", err)
	}

	page := titlePattern.ReplaceAllLiteral(shell, []byte("<title>"+html.EscapeString(title)+"</title>"))
	page = descriptionPattern.ReplaceAllLiteral(
		page, []byte(`<meta name="description" content="`+html.EscapeString(description)+`">`),
	)
	page = bytes.Replace(page, []byte("</head>"), []byte(head.String()+"</head>"), 1)
	// Serve the same public catalogue text to every visitor, without requiring
	// JavaScript or a bot-specific response. React replaces this initial body
	// with the interactive product page using the embedded data.
	page = bytes.Replace(page, []byte(`<div id="root"></div>`), []byte(`<div id="root">`+productHTML(initialDetail)+`</div>`), 1)
	if len(initialDetail.Recommendations) == 0 {
		return page, canonicalSlug, nil
	}
	links := []navigationLink{{"/", "Каталог"}, {"/contacts", "Рязань, Новосёлов, 40А"}, {"/delivery-and-returns", "Доставка и самовывоз"}}
	for _, p := range initialDetail.Recommendations {
		if p.ID != "" && p.ID != canonicalSlug {
			links = append(links, productLink(p))
		}
	}
	return withNavigation(page, "Фикусин", links), canonicalSlug, nil
}

func productHTML(detail catalog.ProductDetail) string {
	var body strings.Builder
	text := func(tag, value string) {
		if strings.TrimSpace(value) != "" {
			body.WriteString("<" + tag + ">" + html.EscapeString(value) + "</" + tag + ">")
		}
	}
	body.WriteString(`<main class="document-page customer-information" data-product-html><article>`)
	text("h1", detail.Name)
	text("p", detail.Latin)
	text("p", detail.ShortDescription)
	text("h2", "О товаре")
	text("p", detail.Description)
	if detail.CatalogSection == "plants" {
		text("h2", "Уход")
		text("p", detail.CareInstructions)
		passport := detail.Passport
		for _, field := range [][2]string{
			{"Происхождение", passport.Origin}, {"Освещение", passport.Lighting},
			{"Полив", passport.Watering}, {"Влажность", passport.Humidity},
			{"Температура", passport.Temperature}, {"Грунт", passport.Soil},
			{"Удобрение", passport.Fertilizer}, {"Пересадка", passport.Repotting},
			{"Сложность ухода", passport.CareDifficulty}, {"Скорость роста", passport.GrowthRate},
			{"Взрослый размер", passport.MatureSize}, {"Токсичность", passport.Toxicity},
			{"Типичные проблемы и решения", passport.Problems}, {"Вредители", passport.Pests},
		} {
			if strings.TrimSpace(field[1]) != "" {
				text("h3", field[0])
				text("p", field[1])
			}
		}
		for _, warning := range detail.ImportantWarnings {
			text("p", warning)
		}
	}
	if len(detail.Passport.FAQ) > 0 {
		text("h2", "Вопросы")
		for _, question := range detail.Passport.FAQ {
			text("h3", question.Question)
			text("p", question.Answer)
		}
	}
	if len(detail.Reviews) > 0 {
		text("h2", "Отзывы")
		for _, review := range detail.Reviews {
			text("h3", review.Author)
			text("p", review.Text)
		}
	}
	body.WriteString("</article></main>")
	return body.String()
}
