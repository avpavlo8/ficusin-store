import { ProductImage } from "./ProductImage";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { StoreHeader, type HeaderMenuItem, useStoreUser } from "./StoreHeader";
import { ProductGallery } from "./product/ProductGallery";
import { ProductPurchasePanel } from "./product/ProductPurchasePanel";
import { PurchaseReviewSummary } from "./product/PurchaseReviewSummary";
import { PlantAbout, PlantCareGuide, PlantQuestions } from "./product/PlantCareGuide";
import type { ProductDetail } from "./product/types";
import { attributeValue, displayAttributeValue, money, selectedAttributes } from "./product/types";
import { useSharedCart } from "./lib/cart";
import { orderStorefrontCategories } from "./lib/category-order";
import { track } from "./lib/analytics";
import { useFavorites } from "./lib/favorites";

const ProductReviews = lazy(() =>
  import("./product/ProductReviews").then((module) => ({ default: module.ProductReviews })),
);
const ReviewComposer = lazy(() =>
  import("./product/ProductReviews").then((module) => ({ default: module.ReviewComposer })),
);

const plantOnlyAttributeCodes = new Set([
  "plant_type",
  "height_cm",
  "pot_diameter_cm",
  "light_level",
  "watering",
  "humidity",
  "care_level",
  "toxicity",
  "pet_safety",
  "placement",
  "growth_habit",
  "height_class",
  "flowering",
]);
const PdpAdminTools = lazy(() =>
  import("./PdpAdminTools").then((module) => ({ default: module.PdpAdminTools })),
);

type ProductTab = "about" | "care" | "characteristics" | "reviews" | "questions";
function linkedProductTab(hash: string, product: ProductDetail): ProductTab | null {
  if (hash === "#reviews" || hash === "#write-review") return "reviews";
  if (product.catalogSection !== "plants")
    return hash === "#characteristics" ? "characteristics" : null;
  if (hash.startsWith("#plant-about")) return "about";
  if (hash.startsWith("#plant-")) return "care";
  if (
    hash === "#questions" &&
    product.passport.faq?.some((item) => item.question.trim() && item.answer.trim())
  )
    return "questions";
  return null;
}

function normalizeProduct(item: ProductDetail): ProductDetail {
  return {
    ...item,
    passport: item.passport || {},
    importantWarnings: item.importantWarnings || [],
    attributes: item.attributes || [],
    images: item.images || [],
    recommendations: item.recommendations || [],
    variants: (item.variants || [])
      .map((variant) => ({
        ...variant,
        images: variant.images || [],
        attributes: variant.attributes || [],
      }))
      .sort(
        (a, b) =>
          (a.potDiameterCm ||
            Number(a.label.match(/\d+(?:[.,]\d+)?/)?.[0]?.replace(",", ".")) ||
            Infinity) -
          (b.potDiameterCm ||
            Number(b.label.match(/\d+(?:[.,]\d+)?/)?.[0]?.replace(",", ".")) ||
            Infinity),
      ),
    reviews: (item.reviews || []).map((review) => ({
      ...review,
      photos: review.photos || [],
      media: review.media || [],
    })),
    rating: Number(item.rating) || 0,
    reviewsCount: Number(item.reviewsCount) || 0,
  };
}

function readInitialProduct(slug: string): ProductDetail | null {
  const data = document.getElementById("initial-product")?.textContent;
  if (!data) return null;
  try {
    const product = JSON.parse(data) as ProductDetail | null;
    return product?.id === slug ? normalizeProduct(product) : null;
  } catch {
    return null;
  }
}

function initialProductTab(product: ProductDetail): ProductTab {
  return (
    linkedProductTab(window.location.hash, product) ??
    (product.catalogSection === "plants" ? "about" : "characteristics")
  );
}

export default function ProductPage({ slug }: { slug: string }) {
  const [categories, setCategories] = useState<
    Array<{ id: number; parentId: number | null; name: string; slug: string; sortOrder: number }>
  >([]);
  const [initialProduct] = useState(() => readInitialProduct(slug));
  const [fetchedProduct, setFetchedProduct] = useState<ProductDetail | null>(null);
  const baseProduct = initialProduct ?? fetchedProduct;
  const [selectedID, setSelectedID] = useState<number | null>(null);
  const [requestedSKU] = useState(() => new URLSearchParams(window.location.search).get("sku"));
  const requestedVariant =
    baseProduct?.variants.find((item) => item.sku === requestedSKU) ?? baseProduct?.variants[0];
  const variant = baseProduct?.variants.find((item) => item.id === selectedID) ?? requestedVariant;
  const product = useMemo(() => {
    const content = variant?.contentOverrides;
    if (!baseProduct || !content) return baseProduct;
    return {
      ...baseProduct,
      ...content,
      latin: content.latinName ?? baseProduct.latin,
      importantWarnings:
        ("importantWarnings" in content
          ? content.importantWarnings
          : baseProduct.importantWarnings) || [],
      passport: { ...baseProduct.passport, ...content.passport },
    };
  }, [baseProduct, variant]);
  const [activeImage, setActiveImage] = useState(0);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [quantity, setQuantity] = useState(1);
  const [reviewOpen, setReviewOpen] = useState(() => window.location.hash === "#write-review");

  const [activeTab, setActiveTab] = useState<ProductTab>(() =>
    initialProduct ? initialProductTab(initialProduct) : "about",
  );
  const linkedCareTarget = useRef<string | null>(null);
  const relatedTrack = useRef<HTMLDivElement>(null);
  const [relatedEdges, setRelatedEdges] = useState({ start: true, end: false });
  useEffect(() => {
    const track = relatedTrack.current;
    if (!track) return;
    const update = () =>
      setRelatedEdges({
        start: track.scrollLeft < 2,
        end: track.scrollLeft + track.clientWidth >= track.scrollWidth - 2,
      });
    update();
    const observer = new ResizeObserver(update);
    observer.observe(track);
    track.addEventListener("scroll", update, { passive: true });
    return () => {
      observer.disconnect();
      track.removeEventListener("scroll", update);
    };
  }, [product]);
  const adminUser = useStoreUser();
  const [favorites, setFavorites] = useFavorites();
  const [cart, setCart] = useSharedCart();
  const cartCount = Object.values(cart).reduce((sum, value) => sum + value, 0);

  useEffect(() => {
    if (initialProduct) return;
    const controller = new AbortController();
    fetch(`/api/v1/products/${encodeURIComponent(slug)}`, {
      cache: "no-store",
      signal: controller.signal,
    })
      .then(async (response) => {
        const body = (await response.json()) as { product?: ProductDetail; error?: string };
        if (!response.ok || !body.product) throw new Error(body.error || "Товар не найден");
        return body.product;
      })
      .then((item) => {
        if (controller.signal.aborted) return;
        const normalized = normalizeProduct(item);
        setFetchedProduct(normalized);
        setReviewOpen(window.location.hash === "#write-review");
        setActiveTab(initialProductTab(normalized));
      })
      .catch((reason) => {
        if (!controller.signal.aborted) {
          setError(reason instanceof Error ? reason.message : "Не удалось загрузить товар");
        }
      });
    return () => controller.abort();
  }, [initialProduct, slug]);

  useEffect(() => {
    fetch("/api/v1/categories")
      .then((response) => response.json())
      .then((body: { categories?: typeof categories }) => setCategories(body.categories || []))
      .catch(() => setCategories([]));
  }, []);

  const headerMenus = useMemo(() => {
    const children = new Map<number | null, typeof categories>();
    categories.forEach((item) =>
      children.set(item.parentId, [...(children.get(item.parentId) || []), item]),
    );
    const order = orderStorefrontCategories<(typeof categories)[number]>;
    const branch = (item: (typeof categories)[number]): HeaderMenuItem => ({
      id: item.id,
      label: item.name,
      slug: item.slug,
      children: order(children.get(item.id) || []).map(branch),
    });
    return order(children.get(null) || []).map(branch);
  }, [categories]);

  useEffect(() => {
    if (!baseProduct) return;
    track("view_item", {
      productCode: baseProduct.id,
      sku: requestedVariant?.sku,
      value: requestedVariant?.price,
      properties: { name: baseProduct.name, category: baseProduct.catalogSection },
    });
  }, [baseProduct, requestedVariant]);

  useEffect(() => {
    if (!variant) return;
    const stored = cart[variant.sku];
    if (!stored) return;
    const timer = window.setTimeout(() => setQuantity(stored), 0);
    return () => window.clearTimeout(timer);
  }, [cart, variant]);

  useEffect(() => {
    if (!product) return;
    const followLinkedSection = () => {
      const tab = linkedProductTab(window.location.hash, product);
      if (!tab) return;
      if (window.location.hash === "#write-review") setReviewOpen(true);
      try {
        linkedCareTarget.current =
          window.location.hash === "#write-review"
            ? "reviews"
            : decodeURIComponent(window.location.hash.slice(1));
      } catch {
        return;
      }
      setActiveTab(tab);
      const target = document.getElementById(linkedCareTarget.current);
      if (target && !target.closest("[hidden]")) {
        if (target instanceof HTMLDetailsElement) target.open = true;
        // Deep links restore a position, rather than animate a gesture. WebKit
        // can interrupt a smooth scroll while the product finishes mounting.
        target.scrollIntoView({ block: "start", behavior: "instant" });
        linkedCareTarget.current = null;
      }
    };
    const frame = requestAnimationFrame(followLinkedSection);
    window.addEventListener("hashchange", followLinkedSection);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("hashchange", followLinkedSection);
    };
  }, [product]);

  useEffect(() => {
    if (!linkedCareTarget.current) return;
    const frame = requestAnimationFrame(() => {
      if (!linkedCareTarget.current) return;
      const target =
        document.getElementById(linkedCareTarget.current) ||
        document.getElementById(`pdp-panel-${activeTab}`);
      if (target && !target.closest("[hidden]")) {
        if (target instanceof HTMLDetailsElement) target.open = true;
        // Deep links restore a position, rather than animate a gesture. WebKit
        // can interrupt a smooth scroll while the product finishes mounting.
        target.scrollIntoView({ block: "start", behavior: "instant" });
        linkedCareTarget.current = null;
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [activeTab, product]);

  const toggleFavorite = () => {
    if (!product) return;
    setFavorites((current) => {
      const next = new Set(current);
      if (next.has(product.id)) next.delete(product.id);
      else next.add(product.id);
      return next;
    });
  };

  const toggleCart = () => {
    if (!variant) return;
    if (cart[variant.sku]) {
      track("remove_from_cart", {
        productCode: product?.id,
        sku: variant.sku,
        value: variant.price,
        quantity: cart[variant.sku],
        properties: { name: product?.name, category: product?.catalogSection },
      });
      setCart((current) => {
        const next = { ...current };
        delete next[variant.sku];
        return next;
      });
      setNotice("Товар удалён из корзины");
      window.setTimeout(() => setNotice(""), 1800);
      return;
    }
    track("add_to_cart", {
      productCode: product?.id,
      sku: variant.sku,
      value: variant.price,
      quantity,
      properties: { name: product?.name, category: product?.catalogSection },
    });
    setCart((current) => ({
      ...current,
      [variant.sku]: variant.stock > 0 ? Math.min(variant.stock, quantity) : quantity,
    }));
    setNotice("Товар добавлен в корзину");
    window.setTimeout(() => setNotice(""), 1800);
  };
  const changeQuantity = (value: number) => {
    setQuantity(value);
    if (!variant || !cart[variant.sku]) return;
    setCart((current) => ({ ...current, [variant.sku]: value }));
  };

  if (error)
    return (
      <main className="product-page">
        <StoreHeader cartCount={cartCount} favoritesCount={favorites.size} />
        <section className="pdp-error">
          <h1>{error}</h1>
          <a href="/#catalog">Вернуться в каталог</a>
        </section>
      </main>
    );
  if (!product)
    return (
      <main className="product-page">
        <StoreHeader cartCount={cartCount} favoritesCount={favorites.size} />
        <nav className="breadcrumbs pdp-loading-breadcrumb" aria-label="Хлебные крошки">
          <span />
        </nav>
        <section
          className="pdp-main pdp-loading-main"
          aria-label="Загружаем карточку товара"
          aria-busy="true"
        >
          <div className="pdp-loading-gallery" />
          <div className="pdp-loading-summary">
            <span />
            <span />
            <span />
            <span />
            <span />
          </div>
        </section>
      </main>
    );

  const customerAttributes = selectedAttributes(product, variant).filter(
    (item) =>
      item.showInCharacteristics !== false &&
      (product.catalogSection === "plants" || !plantOnlyAttributeCodes.has(item.code)),
  );
  const category = categories.find((item) => item.id === product.categoryId);
  const images = variant?.images?.length ? variant.images : product.images;
  const gallery = product.cover
    ? [
        product.cover,
        ...images.filter(
          (url) => url !== product.cover && url !== "/assets/product-photo-pending-graphite-v1.svg",
        ),
      ]
    : images;
  const isPlant = product.catalogSection === "plants";
  const hasPlantFAQ =
    product.passport.faq?.some((item) => item.question.trim() && item.answer.trim()) ?? false;
  const tabs = isPlant
    ? (
        [
          ["about", "О растении"],
          ["care", "Уход"],
          ["reviews", "Отзывы"],
          ["questions", "Вопросы"],
        ] as const
      ).filter(([id]) => id !== "questions" || hasPlantFAQ)
    : ([
        ["characteristics", "Характеристики"],
        ["reviews", "Отзывы"],
      ] as const);
  const changeTab = (id: ProductTab) => {
    linkedCareTarget.current = null;
    setActiveTab(id);
    history.replaceState(null, "", window.location.pathname + window.location.search);
  };
  const openReviews = () => {
    changeTab("reviews");
    requestAnimationFrame(() =>
      (
        document.getElementById("reviews") || document.getElementById("pdp-panel-reviews")
      )?.scrollIntoView({
        behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches
          ? "instant"
          : "smooth",
        block: "start",
      }),
    );
  };
  const relatedPlants = product.recommendations.length > 0 && (
    <section className="pdp-related">
      <header>
        <div>
          <h2>Похожие растения</h2>
        </div>
      </header>
      <div className="pdp-related-carousel">
        <button
          type="button"
          className="pdp-related-side prev"
          disabled={relatedEdges.start}
          onClick={() =>
            relatedTrack.current?.scrollBy({
              left: -relatedTrack.current.clientWidth * 0.8,
              behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches
                ? "instant"
                : "smooth",
            })
          }
          aria-label="Предыдущие похожие растения"
        >
          ←
        </button>
        <div className="pdp-related-track" ref={relatedTrack}>
          {product.recommendations.map((item) => (
            <a
              className="product-card related-card"
              href={`/product/${encodeURIComponent(item.id)}`}
              onClick={() =>
                track("select_item", {
                  productCode: item.id,
                  value: item.price,
                  properties: { list: "recommendations" },
                })
              }
              key={item.id}
            >
              <div className="product-image">
                <ProductImage src={item.image} alt={item.name} />
              </div>
              <div className="product-info">
                <p className="latin">{item.latin}</p>
                <h3>{item.name}</h3>
                <strong
                  aria-label={
                    item.stock <= 0 ? `Ориентировочная цена: ${money(item.price)}` : undefined
                  }
                >
                  {item.stock <= 0 && "≈ "}
                  {money(item.price)}
                </strong>
              </div>
            </a>
          ))}
        </div>
        <button
          type="button"
          className="pdp-related-side next"
          disabled={relatedEdges.end}
          onClick={() =>
            relatedTrack.current?.scrollBy({
              left: relatedTrack.current.clientWidth * 0.8,
              behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches
                ? "instant"
                : "smooth",
            })
          }
          aria-label="Следующие похожие растения"
        >
          →
        </button>
      </div>
    </section>
  );

  return (
    <main className="product-page">
      <StoreHeader
        cartCount={cartCount}
        favoritesCount={favorites.size}
        catalogMenuItems={headerMenus}
      />
      <nav className="breadcrumbs" aria-label="Хлебные крошки">
        <a href="/">Главная</a>
        <span>/</span>
        <a href="/#catalog">Каталог</a>
        <span>/</span>
        {category && (
          <>
            <a
              href={
                category.slug
                  ? `/catalog/${encodeURIComponent(category.slug)}`
                  : `/?category=${category.id}#catalog`
              }
            >
              {category.name}
            </a>
            <span>/</span>
          </>
        )}
        <b>{product.name}</b>
      </nav>
      {(adminUser?.adminRole === "owner" ||
        adminUser?.adminRole === "administrator" ||
        adminUser?.adminRole === "manager") && (
        <Suspense fallback={null}>
          <PdpAdminTools slug={slug} adminRole={adminUser.adminRole} />
        </Suspense>
      )}
      <section className="pdp-main">
        <ProductGallery
          images={gallery}
          name={product.name}
          active={Math.min(activeImage, Math.max(gallery.length - 1, 0))}
          onSelect={setActiveImage}
        />
        <ProductPurchasePanel
          product={product}
          variant={variant}
          quantity={quantity}
          favorite={favorites.has(product.id)}
          inCart={Boolean(variant && cart[variant.sku])}
          relatedPlants={relatedPlants}
          reviewComposer={
            <Suspense
              fallback={
                <div className="purchase-review">
                  <PurchaseReviewSummary
                    rating={product.rating}
                    count={product.reviewsCount}
                    onOpenReviews={openReviews}
                  />
                </div>
              }
            >
              <ReviewComposer
                slug={slug}
                rating={product.rating}
                count={product.reviewsCount}
                onOpenReviews={openReviews}
                open={reviewOpen}
                onOpenChange={setReviewOpen}
              />
            </Suspense>
          }
          onVariant={(id) => {
            const selected = product.variants.find((item) => item.id === id);
            setSelectedID(id);
            setQuantity(1);
            setActiveImage(0);
            if (selected) {
              const next = new URL(window.location.href);
              next.searchParams.set("sku", selected.sku);
              history.replaceState(null, "", next);
            }
          }}
          onQuantity={changeQuantity}
          onFavorite={toggleFavorite}
          onBuy={toggleCart}
        />
      </section>
      <div className={`pdp-tabs-shell${isPlant ? " plant-tabs-shell" : ""}`}>
        <nav className="pdp-anchor-nav" role="tablist" aria-label="Разделы товара">
          {tabs.map(([id, label]) => (
            <button
              type="button"
              role="tab"
              className={activeTab === id ? "active" : ""}
              onClick={() => changeTab(id)}
              aria-selected={activeTab === id}
              tabIndex={activeTab === id ? 0 : -1}
              onKeyDown={(event) => {
                const index = tabs.findIndex(([tab]) => tab === id);
                const next =
                  event.key === "ArrowRight"
                    ? (index + 1) % tabs.length
                    : event.key === "ArrowLeft"
                      ? (index + tabs.length - 1) % tabs.length
                      : event.key === "Home"
                        ? 0
                        : event.key === "End"
                          ? tabs.length - 1
                          : null;
                if (next === null) return;
                event.preventDefault();
                changeTab(tabs[next][0]);
                document.getElementById(`pdp-tab-${tabs[next][0]}`)?.focus({ preventScroll: true });
              }}
              aria-controls={`pdp-panel-${id}`}
              id={`pdp-tab-${id}`}
              key={id}
            >
              {label}
              {id === "reviews" && product.reviewsCount > 0 && <span>{product.reviewsCount}</span>}
            </button>
          ))}
        </nav>
        <section className="pdp-tab-panel">
          {/* Keep text mounted from the product response; tabs only change visibility. */}
          {isPlant && (
            <div
              hidden={activeTab !== "about"}
              role="tabpanel"
              id="pdp-panel-about"
              aria-labelledby="pdp-tab-about"
            >
              <PlantAbout product={product} />
            </div>
          )}
          {isPlant && (
            <div
              hidden={activeTab !== "care"}
              role="tabpanel"
              id="pdp-panel-care"
              aria-labelledby="pdp-tab-care"
            >
              <PlantCareGuide product={product} />
            </div>
          )}
          {!isPlant && (
            <div
              hidden={activeTab !== "characteristics"}
              role="tabpanel"
              id="pdp-panel-characteristics"
              aria-labelledby="pdp-tab-characteristics"
            >
              <section className="pdp-characteristics-panel pdp-info-card" id="characteristics">
                <header className="pdp-section-heading">
                  <h2>Характеристики</h2>
                  <p>Параметры выбранного варианта и общая информация о товаре</p>
                </header>
                <dl>
                  {customerAttributes.length > 0 ? (
                    customerAttributes.map((item) => (
                      <div key={`${item.code}-${variant?.sku || "product"}`}>
                        <dt>{item.name}</dt>
                        <dd>{displayAttributeValue(item)}</dd>
                      </div>
                    ))
                  ) : (
                    <>
                      <div>
                        <dt>Освещение</dt>
                        <dd>
                          {attributeValue(
                            product.lightLevel || product.passport.lighting || "Не указано",
                          )}
                        </dd>
                      </div>
                      <div>
                        <dt>Полив</dt>
                        <dd>
                          {attributeValue(
                            product.watering || product.passport.watering || "Не указано",
                          )}
                        </dd>
                      </div>
                      <div>
                        <dt>Уровень ухода</dt>
                        <dd>
                          {attributeValue(
                            product.careLevel || product.passport.careDifficulty || "Не указано",
                          )}
                        </dd>
                      </div>
                      <div>
                        <dt>Безопасность для питомцев</dt>
                        <dd>
                          {attributeValue(
                            product.petSafety || product.passport.toxicity || "Не указано",
                          )}
                        </dd>
                      </div>
                    </>
                  )}
                </dl>
              </section>
            </div>
          )}
          <div
            hidden={activeTab !== "reviews"}
            role="tabpanel"
            id="pdp-panel-reviews"
            aria-labelledby="pdp-tab-reviews"
          >
            <Suspense fallback={<p role="status">Загружаем отзывы…</p>}>
              <ProductReviews reviews={product.reviews} onWriteReview={() => setReviewOpen(true)} />
            </Suspense>
          </div>
          {isPlant && hasPlantFAQ && (
            <div
              hidden={activeTab !== "questions"}
              role="tabpanel"
              id="pdp-panel-questions"
              aria-labelledby="pdp-tab-questions"
            >
              <PlantQuestions product={product} />
            </div>
          )}
        </section>
      </div>

      {variant && (
        <div className="pdp-mobile-purchase" aria-label="Быстрая покупка">
          <div>
            <span className="pdp-mobile-name" title={product.name}>
              {product.name}
            </span>
            <strong
              aria-label={
                variant.stock <= 0 ? `Ориентировочная цена: ${money(variant.price)}` : undefined
              }
            >
              {variant.stock <= 0 && "≈ "}
              {money(variant.price)}
            </strong>
            <small className={variant.stock <= 0 ? "stock-out" : undefined}>
              {variant.stock > 0
                ? "В наличии"
                : variant.hasIncomingStock || variant.expectedArrivalDate
                  ? "Нет в наличии"
                  : "Под заказ"}
            </small>
          </div>
          {cart[variant.sku] ? (
            <a href="/cart">В корзину →</a>
          ) : (
            <button type="button" onClick={toggleCart}>
              {variant.stock > 0 ? "В корзину" : "Заказать"}
            </button>
          )}
        </div>
      )}
      {notice && <div className="toast">{notice}</div>}
    </main>
  );
}
