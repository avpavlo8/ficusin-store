import { editContent, editorContent } from "./variantContent";
import { stageEditorPhoto } from "./editorPhotoUpload";
import { ProductFlowwow } from "./ProductFlowwow";
import { flowwowPlan, blankFlowwow, type FlowwowChannel } from "./flowwowTypes";
import {
  mergeMarketplaceCards,
  replaceMarketplaceCard,
  type RemoteMarketplaceCard,
} from "./marketplaceAutofill";
import { useCallback, useEffect, useEffectEvent, useRef, useState, type ReactNode } from "react";
import { api, money } from "./adminShared";
import { useFlowwowRetailQuote } from "./useFlowwowRetailQuote";
import { useProductMarketplacePricing } from "./useProductMarketplacePricing";
import { EditorMergeCards } from "./EditorMergeCards";
import { EditorPriceConfirmation, type EditorPricePreview } from "./EditorPriceConfirmation";
import { NumericInput } from "./NumericInput";
import { AutoTextarea } from "./AutoTextarea";
import { categoryVariantName } from "./variantNaming";
import { CategoryPicker } from "./CategoryPicker";
import { rootCategory } from "./adminCatalogLogic";
import { plantEditorSchema } from "./plantCharacteristicSchema";
import { PlantCharacteristicsEditor } from "./PlantCharacteristicsEditor";
import { ProductPackagingEditor } from "./ProductPackagingEditor";
import { PlantWarningsEditor } from "./PlantWarningsEditor";
import { CareFieldDisclosure } from "./CareFieldDisclosure";
import { PlantCareEditor } from "./PlantCareEditor";
import { ProductCollectionsEditor } from "./ProductCollectionsEditor";
import { AttributeFields } from "./AdminCatalogDialogs";
import { ProductPhotoGallery } from "./ProductPhotoGallery";
import {
  appendGalleryMedia,
  replaceVariantGallery,
  selectGalleryCover,
  variantGallery,
  variantMediaToPersist,
  commonCover,
} from "./galleryOrder";
import { MarketplaceEditor } from "./MarketplaceEditor";
import { SabyEditorFields } from "./SabyEditorFields";
import { SabyEditorPrice } from "./SabyEditorPrice";
import { mergeSabyEditor } from "./sabyEditorHydration";
import {
  marketplaceOf,
  sabyOf,
  marketplaceMissing,
  blankCategory,
  type MarketplaceCommon,
  type SabyEditorConfig,
  type SabyEditorField,
  type SabyReadLink,
} from "./catalogEditorChannels";
import type { Category, CategoryAttribute, Product } from "./adminTypes";
import type { AdminVariant } from "./AdminPim";
import type { ProductMedia } from "./adminTypes";
import {
  draftStorageKey,
  loadProductDraft,
  loadEditorDraft,
  saveProductDraft,
  emptyProductDraft,
  saveDraftMedia,
  type PendingEditorSave,
  deleteDraftMedia,
  type ProductCreationDraft,
  type DraftVariant,
  type DraftMedia,
} from "./productCreationDraft";
import { productToDraft, variantToDraft, seedVariant, attributeDelta } from "./productEditorModel";
import "./styles/product-creation.css";

const packageDimensionCodes = [
  "package_length_cm",
  "package_width_cm",
  "package_height_cm",
  "package_winter_length_cm",
  "package_winter_width_cm",
  "package_winter_height_cm",
];

// Native controls inherit disabled; inert also covers custom focus, pointer and
// drag controls. Saving may update the draft internally without admitting edits.
function EditorSaveLock({
  saving,
  blocked,
  dialogs,
  children,
}: {
  saving: boolean;
  blocked: boolean;
  dialogs: ReactNode;
  children: ReactNode;
}) {
  return (
    <>
      {saving && (
        <span className="editor-save-announcement" role="status">
          Сохраняем товар…
        </span>
      )}
      <fieldset
        className="product-creation-page editor-page"
        aria-label="Редактор товара"
        aria-busy={saving}
        disabled={saving}
        inert={saving}
        data-refresh-blocked={blocked ? "true" : undefined}
      >
        {children}
      </fieldset>
      {dialogs}
    </>
  );
}

export function ProductCreationPage({
  onClose,
  product,
  accountId,
  onSaved,
  mergeCandidates,
  onMerged,
  canManage,
}: {
  onClose: () => void;
  product?: Product;
  mergeCandidates?: Product[];
  onMerged?: () => void;
  accountId: number;
  onSaved: (product: Product, message: string) => void;
  canManage: boolean;
}) {
  const productId = product?.id;
  const storageKey = product
    ? `ficusin:product-edit-draft:v2:${accountId}:${product.id}`
    : draftStorageKey;
  const [initial] = useState(() => {
    if (!product) return loadProductDraft(storageKey, emptyProductDraft());
    return loadEditorDraft(
      storageKey,
      productToDraft(product),
      product.editorRevision!,
      product.id,
    );
  });

  const [conflict, setConflict] = useState<number>();
  const [draft, setDraft] = useState<ProductCreationDraft>(() => {
    const recovered = initial.draft;
    return {
      ...recovered,
      passport: { ...product?.passport, ...recovered.passport },
      variants: recovered.variants?.length ? recovered.variants : [seedVariant(recovered)],
    };
  });
  const [tab, setTab] = useState<"product" | "channels" | "faq">(() => {
    const params = new URLSearchParams(location.search);
    const requested = params.get("editor");
    if (requested === "media" || requested === "product") return "product";
    if (requested === "faq" || requested === "channels") return requested;
    if (
      ["ozon", "wb", "saby", "relationships"].includes(
        params.get("step") || params.get("tab") || "",
      )
    )
      return "channels";
    return initial.draft.editorTab || "product";
  });
  const [saveError, setSaveError] = useState(initial.error);
  const [migrationBlocked, setMigrationBlocked] = useState(Boolean(initial.blocked));
  const writeBlocked = useRef(Boolean(initial.blocked));
  const pendingRef = useRef(
    initial.draft.pendingSave?.accountId === accountId ? initial.draft.pendingSave : undefined,
  );
  const [pending, setPending] = useState(pendingRef.current);
  const [planState, setPlanState] = useState<"loading" | "ready" | "failed">(
    product ? "loading" : "ready",
  );
  const retrySaveAfterPlan = useRef(false);
  const [categories, setCategories] = useState<Category[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(true);
  const [catalogRevision, setCatalogRevision] = useState(0);
  const [schemaCategoryId, setSchemaCategoryId] = useState<number>();
  const [schemaRevision, setSchemaRevision] = useState(0);
  const [schema, setSchema] = useState<CategoryAttribute[]>([]);
  const [catalogError, setCatalogError] = useState("");
  const [schemaError, setSchemaError] = useState("");
  const [remoteError, setRemoteError] = useState("");
  const [loading, setLoading] = useState(Boolean(product));
  const [remoteLoaded, setRemoteLoaded] = useState(!product);
  useEffect(() => {
    if (!remoteLoaded || new URLSearchParams(location.search).get("editor") !== "media") return;
    const gallery = document.getElementById("product-media");
    gallery?.focus({ preventScroll: true });
    gallery?.scrollIntoView({ block: "start" });
  }, [remoteLoaded]);
  const [remoteRevision, setRemoteRevision] = useState(0);
  const [collectionsRevision, setCollectionsRevision] = useState(0);
  const [retryingPublication, setRetryingPublication] = useState(false);
  const [publicationRetryError, setPublicationRetryError] = useState<{
    variantId: number;
    channel: string;
    message: string;
  }>();
  const [publicationRevision, setPublicationRevision] = useState(0);
  const [channelStatuses, setChannelStatuses] = useState<
    Array<{
      variantId: number;
      channel: string;
      status: string;
      message: string;
      canRetryRead?: boolean;
      canRestorePhotoOrder?: boolean;
      externalIds?: { productId: string; offerId?: string };
    }>
  >([]);
  const [channelLinks, setChannelLinks] = useState<
    Record<string, Partial<Record<"wb" | "ozon" | "flowwow", string>>>
  >({});
  const editedConflictArticles = useRef(new Map<string, string>());
  const [articleCandidates, setArticleCandidates] = useState<
    Record<string, Partial<Record<"wb" | "ozon", string[]>>>
  >({});
  const [sabyLinks, setSabyLinks] = useState<Record<string, SabyReadLink>>({});
  const [marketplaceCardError, setMarketplaceCardError] = useState("");
  const [marketplaceCardBusy, setMarketplaceCardBusy] = useState(false);
  const [marketplaceCardRevision, setMarketplaceCardRevision] = useState(0);
  type VerifiedArticles = Partial<Record<"wb" | "ozon", string>>;
  type CardCheck = { key: string; articles: VerifiedArticles; recoveredWB: boolean };
  const loadedMarketplaceCards = useRef(new Map<string, CardCheck>());
  const [verifiedCards, setVerifiedCards] = useState<CardCheck>();
  const [publicationMode, setPublicationMode] = useState<string>();
  useEffect(() => {
    if (productId || tab !== "channels" || publicationMode) return;
    const controller = new AbortController();
    void api<{ publicationMode?: string }>("/api/v1/admin/catalog-editor/settings", {
      signal: controller.signal,
    })
      .then((settings) => {
        if (!controller.signal.aborted) setPublicationMode(settings.publicationMode);
      })
      .catch(() => {
        // Only a confirmed server mode can describe whether outbound writes are enabled.
      });
    return () => controller.abort();
  }, [productId, tab, publicationMode]);
  const [channelBarcodes, setChannelBarcodes] = useState<Record<string, string>>({});
  const [mergeOpen, setMergeOpen] = useState(false);
  const [priceChecksByVariant, setPriceChecksByVariant] = useState<
    Record<string, Record<string, { sellerMinor?: number; targetMinor?: number; status?: string }>>
  >({});
  const [priceCheckMessages, setPriceCheckMessages] = useState<
    Record<string, Record<string, string>>
  >({});
  const [pricePreview, setPricePreview] = useState<EditorPricePreview>();
  const [saving, setSaving] = useState(false);
  const [mediaBusy, setMediaBusy] = useState(false);
  const [mediaError, setMediaError] = useState("");
  const latest = useRef(draft);
  const original = useRef(product);
  const serverVariants = useRef<AdminVariant[]>([]);
  const serverMedia = useRef<ProductMedia[]>([]);
  const serverVariantMedia = useRef(new Map<number, ProductMedia[]>());
  const update = useCallback(
    (patch: Partial<ProductCreationDraft>) => {
      if (writeBlocked.current || pendingRef.current) return false;
      const next = { ...latest.current, ...patch, updatedAt: new Date().toISOString() };
      const previousRevision = latest.current.baseRevision;
      const previousSaveId = latest.current.pendingSave?.saveId;
      latest.current = next;
      setDraft(next);
      try {
        if (previousRevision !== undefined) {
          const raw = localStorage.getItem(storageKey);
          if (raw) {
            const stored = JSON.parse(raw);
            if (
              stored.baseRevision !== previousRevision ||
              (stored.pendingSave && stored.pendingSave.saveId !== previousSaveId)
            )
              return false;
          }
        }
        saveProductDraft(next, storageKey);
        setSaveError("");
        return true;
      } catch {
        setSaveError("Черновик не сохранён: хранилище браузера заполнено или недоступно.");
        return false;
      }
    },
    [storageKey],
  );
  useEffect(() => {
    const receive = (event: StorageEvent) => {
      if (productId) return; // Open tabs keep the version and values they actually read.
      if (event.key !== storageKey || !event.newValue) return;
      const data = loadProductDraft(storageKey);
      if (data.error) {
        writeBlocked.current = true;
        setMigrationBlocked(true);
        setSaveError(data.error);
        return;
      }
      latest.current = data.draft;
      setDraft(data.draft);
    };
    window.addEventListener("storage", receive);
    return () => window.removeEventListener("storage", receive);
  }, [storageKey, productId]);
  useEffect(() => {
    let active = true;
    api<{ categories: Category[] }>("/api/v1/admin/categories", {
      signal: AbortSignal.timeout(15000),
    })
      .then((data) => {
        if (active) setCategories(data.categories || []);
      })
      .catch(() => {
        if (active)
          setCatalogError(
            "Не удалось загрузить категории. Черновик сохранён. Перед сохранением товара повторите загрузку.",
          );
      })
      .finally(() => {
        if (active) setCatalogLoading(false);
      });
    return () => {
      active = false;
    };
  }, [catalogRevision]);
  useEffect(() => {
    if (!productId) return;
    let active = true;
    const controller = new AbortController();
    Promise.all([
      api<{ variants: AdminVariant[] }>(`/api/v1/admin/products/${productId}/variants`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
      }),
      api<{ media: ProductMedia[] }>(`/api/v1/admin/products/${productId}/media`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
      }),
    ])
      .then(async ([rows, media]) => {
        const mediaEntries: Array<[number, ProductMedia[]]> = [];
        const productPhotos = media.media || [];
        // Older APIs returned an aggregate gallery without ownership. Read all
        // variant galleries in that case, so archive-only photos stay private.
        const mediaHasOwners = productPhotos.every((photo) => photo.variantId !== undefined);
        const galleryVariants = (rows.variants || []).filter(
          (row) => !row.archived || !mediaHasOwners,
        );
        for (let offset = 0; offset < galleryVariants.length; offset += 2) {
          if (!active) return;
          const chunk = await Promise.all(
            galleryVariants.slice(offset, offset + 2).map(async (row) => {
              const data = await api<{ media: ProductMedia[] }>(
                `/api/v1/admin/variants/${row.id}/media`,
                { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]) },
              );
              return [row.id, data.media || []] as [number, ProductMedia[]];
            }),
          );
          mediaEntries.push(...chunk);
        }

        if (!active) return;
        serverVariants.current = rows.variants || [];
        serverVariantMedia.current = new Map(mediaEntries);
        const ownedIds = new Set(mediaEntries.flatMap(([, items]) => items.map((item) => item.id)));
        for (const photo of productPhotos) if (photo.variantId) ownedIds.add(photo.id);
        serverMedia.current = productPhotos.filter((item) => !ownedIds.has(item.id));
        const asDraft = (items: ProductMedia[]): DraftMedia[] =>
          [...items]
            .sort((a, b) => a.sortOrder - b.sortOrder || a.id - b.id)
            .map((item) => ({
              id: `server-${item.id}`,
              serverId: item.id,
              source: item.url,
              name: "Фото варианта",
              type: "image/jpeg",
            }));
        if (!latest.current.remoteInitialized) {
          const placeholder = latest.current.variants?.find((item) => item.id === "first");
          const variants = serverVariants.current.map((row, index) => {
            const next = variantToDraft(row);
            if (index !== 0 || !placeholder) return next;
            return {
              ...next,
              ...(placeholder.price !== String(original.current?.price)
                ? { price: placeholder.price }
                : {}),
              ...(placeholder.label !== "Основной вариант" ? { label: placeholder.label } : {}),
              sabyEditor:
                placeholder.sabyEditorTouched ||
                placeholder.sabyEditor.category.id ||
                placeholder.sabyEditor.folder.id ||
                placeholder.sabyEditor.existingCode
                  ? placeholder.sabyEditor
                  : next.sabyEditor,
              marketplace: placeholder.marketplaceInitialized
                ? placeholder.marketplace
                : next.marketplace,
              marketplaceInitialized: placeholder.marketplaceInitialized,
              sabyEditorTouched: placeholder.sabyEditorTouched,
              ozon: placeholder.ozon,
              wb: placeholder.wb,
            };
          });
          const newVariants =
            latest.current.variants?.filter((item) => !item.serverId && item.id !== "first") || [];
          const localMedia = latest.current.media.filter((item) => !item.source);

          update({
            remoteInitialized: true,
            ...(variants.length
              ? {
                  variants: [...variants, ...newVariants],
                  selectedVariantId:
                    variants.find((v) => v.id === latest.current.selectedVariantId)?.id ||
                    variants[0].id,
                }
              : {}),
            ...(serverMedia.current.length
              ? {
                  cover: asDraft(serverMedia.current.filter((row) => row.primary))[0],
                  media: [...asDraft(serverMedia.current), ...localMedia],
                }
              : {}),
          });
        }
        update({
          media: latest.current.media.filter(
            (item) => !item.serverId || !ownedIds.has(item.serverId),
          ),
          variants: latest.current.variants?.map((item) =>
            item.serverId && !item.mediaInitialized
              ? {
                  ...item,
                  media: [
                    ...asDraft(serverVariantMedia.current.get(item.serverId) || []),
                    ...(item.media || []).filter((photo) => !photo.source),
                  ],
                  mediaInitialized: true,
                }
              : item,
          ),
        });
        setLoading(false);
        setRemoteLoaded(true);
        setRemoteError("");
      })
      .catch((cause) => {
        if (active) {
          setLoading(false);
          setRemoteLoaded(false);
          setRemoteError(
            (cause as Error).name === "TimeoutError"
              ? "Тестовый сервер не ответил за 15 секунд при загрузке вариантов или фотографий. Черновик сохранён. Повторите загрузку."
              : `Не удалось загрузить варианты или фотографии: ${(cause as Error).message}`,
          );
        }
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [productId, initial.draft.updatedAt, update, remoteRevision]);
  useEffect(() => {
    if (!draft.categoryId) return;
    let active = true;
    api<{ attributes: CategoryAttribute[] }>(
      `/api/v1/admin/categories/${draft.categoryId}/attributes`,
      { signal: AbortSignal.timeout(15000) },
    )
      .then((data) => {
        if (active) {
          setSchema(data.attributes || []);
          setSchemaCategoryId(draft.categoryId);
          setSchemaError("");
        }
      })
      .catch(() => {
        if (active) setSchemaError("Не удалось загрузить характеристики категории.");
      });
    return () => {
      active = false;
    };
  }, [draft.categoryId, schemaRevision]);
  useEffect(() => {
    if (!saveError && !mediaBusy && !saving) return;
    const protect = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", protect);
    return () => window.removeEventListener("beforeunload", protect);
  }, [saveError, mediaBusy, saving]);
  useEffect(() => {
    if (!productId || !remoteLoaded) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const read = () =>
      api<{
        config: {
          variants: Array<{
            variantId: number;
            priceMode?: "auto" | "manual";
            priceSyncExcluded?: string[];
            ozonPrice: string;
            wbPrice: string;
            saby: SabyEditorConfig;
            flowwow?: FlowwowChannel;
            marketplace: MarketplaceCommon;
          }>;
        };
        publications: Array<{
          variantId: number;
          channel: string;
          status: string;
          message: string;
          canRetryRead?: boolean;
          canRestorePhotoOrder?: boolean;
          externalIds?: { productId: string; offerId?: string };
        }>;
        links: Record<string, Partial<Record<"wb" | "ozon" | "flowwow", string>>>;
        articleCandidates?: Record<string, Partial<Record<"wb" | "ozon", string[]>>>;
        articles?: Record<string, Partial<Record<"wb" | "ozon", string>>>;
        priceChecks?: typeof priceChecksByVariant;
        priceCheckMessages?: Record<string, Record<string, string>>;
        sabyLinks?: Record<string, SabyReadLink>;
        publicationMode: string;
        barcodes: Record<string, string>;
      }>(`/api/v1/admin/products/${productId}/editor-plan`)
        .then((data) => {
          if (!active) return;
          setPlanState("ready");
          setPriceChecksByVariant(data.priceChecks || {});
          setPriceCheckMessages(data.priceCheckMessages || {});
          setChannelLinks(data.links || {});
          setArticleCandidates(data.articleCandidates || {});
          setSabyLinks(data.sabyLinks || {});
          setPublicationMode(data.publicationMode);
          setChannelStatuses(data.publications || []);
          setChannelBarcodes(data.barcodes || {});
          const current = latest.current;
          const hydrated = current.variants?.map((row) => {
            const saved = data.config?.variants?.find((v) => v.variantId === row.serverId);
            const linked =
              data.sabyLinks?.[String(row.serverId)] ||
              (row.sabyId
                ? {
                    id: row.sabyId,
                    code: "",
                    category: blankCategory(),
                    folder: blankCategory(),
                  }
                : undefined);
            const sabyEditor = mergeSabyEditor({
              local: row.sabyEditor,
              saved: saved?.saby,
              linked,
              touched: row.sabyEditorTouched,
            });
            const localMarketplace = row.marketplaceInitialized
              ? row.marketplace
              : saved?.marketplace || row.marketplace;
            const marketplace = { ...localMarketplace };
            for (const channel of ["ozon", "wb"] as const) {
              const ch = { ...localMarketplace[channel] };
              const ids = (Array.isArray(row.externalIds) ? row.externalIds : [])
                .filter(
                  (id) =>
                    id.provider === (channel === "wb" ? "wildberries" : "ozon") &&
                    id.type === (channel === "wb" ? "vendor_code" : "offer_id"),
                )
                .map((id) => id.externalId);
              const link = data.links?.[String(row.serverId)]?.[channel];
              if (
                link === "!ambiguous" &&
                !editedConflictArticles.current.has(`${productId}/${row.serverId}/${channel}`)
              ) {
                ch.article = "";
                ch.linkedArticle = "";
                ch.staleLinkId = undefined;
                ch.existingId = "";
                ch.mode = "create";
                ch.enabled = false;
                ch.replaceLink = false;
                ch.articleCheck = undefined;
                ch.confirmedNewArticle = undefined;
                ch.updateLinkedContent = undefined;
                ch.publicationPaused = saved?.marketplace?.[channel]?.publicationPaused;
              }
              const article =
                link &&
                link !== "!ambiguous" &&
                (data.articles?.[String(row.serverId)]?.[channel] ||
                  (new Set(ids).size === 1 ? ids[0] : channel === "ozon" ? link : ""));
              if (
                article &&
                !ch.publicationPaused &&
                (!row.marketplaceInitialized || !ch.articleCheck || !ch.replaceLink)
              ) {
                ch.replaceLink = false;
                ch.article = article;
                ch.linkedArticle = article;
                if (!row.marketplaceInitialized) ch.existingId = link || "";
              }
              marketplace[channel] = ch;
            }
            const savedPriceMode = saved?.priceMode;
            // Formula previews may have filled a fresh draft before the plan
            // arrives. Later polls must preserve local edits, including zero.
            const restoreManualPrices =
              row.marketplacePriceMode === undefined && savedPriceMode === "manual";
            const next = {
              ...row,
              ...(restoreManualPrices && typeof saved?.ozonPrice === "string"
                ? { ozon: { ...row.ozon, price: saved.ozonPrice } }
                : {}),
              ...(restoreManualPrices && typeof saved?.wbPrice === "string"
                ? { wb: { ...row.wb, price: saved.wbPrice } }
                : {}),
              marketplacePriceMode: row.marketplacePriceMode ?? savedPriceMode,
              priceSyncExcluded: row.priceSyncExcluded ?? saved?.priceSyncExcluded,
              marketplace,
              marketplaceInitialized: row.marketplaceInitialized || Boolean(saved?.marketplace),
              flowwow: (() => {
                const current = row.flowwow;
                const hasLocalChoice =
                  current &&
                  (current.article !== undefined ||
                    current.enabled ||
                    current.existingId ||
                    current.category.id ||
                    current.publicationPaused ||
                    Object.keys(current.attributes || {}).length > 0);
                const local = hasLocalChoice ? current : saved?.flowwow || current;
                const article = data.links?.[String(row.serverId)]?.flowwow;
                return article && !local?.publicationPaused && !local?.articleCheck
                  ? { ...(local || blankFlowwow()), article, replaceLink: false }
                  : local;
              })(),

              sabyEditor,
            };
            return JSON.stringify(next) === JSON.stringify(row) ? row : next;
          });
          if (hydrated?.some((row, index) => row !== current.variants?.[index]))
            update({ variants: hydrated });
          if (
            data.publications?.some(
              (p) => p.status === "prepared" || p.status === "queued" || p.status === "processing",
            )
          )
            timer = setTimeout(() => void read(), 3000);
        })
        .catch(() => {
          if (active) {
            retrySaveAfterPlan.current = false;
            setPlanState("failed");
            setRemoteError(
              "Не удалось загрузить настройки площадок. Нажмите «Сохранить», чтобы попробовать снова.",
            );
          }
        });
    void read();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [productId, update, remoteLoaded, collectionsRevision, publicationRevision]);
  async function retryPublication(
    variantId: number,
    channel: string,
    action?: "restore-photo-order",
  ) {
    setRetryingPublication(true);
    setPublicationRetryError(undefined);
    try {
      await api(`/api/v1/admin/products/${productId}/editor-publications/${channel}/retry`, {
        method: "POST",
        body: JSON.stringify({ variantId, action }),
      });
      setChannelStatuses((rows) =>
        rows.map((row) =>
          row.variantId === variantId && row.channel === channel
            ? {
                ...row,
                status: "queued",
                canRetryRead: false,
                canRestorePhotoOrder: false,
                message: "Обновление поставлено в очередь.",
              }
            : row,
        ),
      );
    } catch (error) {
      setPublicationRetryError({ variantId, channel, message: (error as Error).message });
    } finally {
      setRetryingPublication(false);
      setPublicationRevision((revision) => revision + 1);
    }
  }
  const categorySection =
    rootCategory(categories, draft.categoryId)?.slug || product?.catalogSection;
  const plant = categorySection === "plants";
  const categoryLoadMessage =
    catalogError ||
    (!catalogLoading && draft.categoryId && !rootCategory(categories, draft.categoryId)
      ? "Выбранная категория недоступна. Выберите другую или повторите загрузку категорий."
      : "");
  const metadataReady = Boolean(
    !catalogLoading &&
      !catalogError &&
      draft.categoryId &&
      rootCategory(categories, draft.categoryId)?.slug &&
      schemaCategoryId === draft.categoryId &&
      !schemaError,
  );
  const submissionSection = () => {
    const current = latest.current;
    const section = rootCategory(categories, current.categoryId)?.slug;
    if (
      catalogLoading ||
      catalogError ||
      !section ||
      schemaCategoryId !== current.categoryId ||
      schemaError
    ) {
      setRemoteError(
        categoryLoadMessage ||
          schemaError ||
          "Дождитесь загрузки категории и её полей. Черновик сохранён.",
      );
      return;
    }
    return section;
  };
  const variants = (draft.variants?.length ? draft.variants : [seedVariant(draft)]).map((item) => ({
    ...item,
    label: categoryVariantName(item, categorySection),
  }));
  const variant =
    variants.find((item) => item.id === draft.selectedVariantId && !item.archived) ||
    variants.find((item) => !item.archived) ||
    seedVariant(draft);
  const content = editorContent(draft, variant);
  const editDraft = (patch: Partial<ProductCreationDraft>) =>
    update({ ...patch, hasUserChanges: true });
  const changeContent = (patch: Partial<ProductCreationDraft>) =>
    editDraft(editContent(latest.current, variant, patch));
  const marketplaceLinkKey = JSON.stringify(channelLinks[String(variant.serverId)] || {});
  const variantLinks = channelLinks[String(variant.serverId)];
  const variantCandidates = articleCandidates[String(variant.serverId)];
  const ambiguousChannels = (["ozon", "wb"] as const)
    .filter((channel) => variantLinks?.[channel] === "!ambiguous")
    .join(",");
  const candidateKey = (["ozon", "wb"] as const)
    .filter((channel) => variantCandidates?.[channel]?.length)
    .join(",");
  const cardReadKey = JSON.stringify([
    productId,
    variant.serverId,
    marketplaceLinkKey,
    candidateKey,
    marketplaceCardRevision,
  ]);
  useEffect(() => {
    const variantId = variant.serverId;
    if (!variantId || !productId || !remoteLoaded || marketplaceLinkKey === "{}") {
      const reset = setTimeout(() => {
        setMarketplaceCardBusy(false);
        setMarketplaceCardError("");
      }, 0);
      return () => clearTimeout(reset);
    }
    const key = cardReadKey;
    const cached = loadedMarketplaceCards.current.get(key);
    if (cached) {
      const reset = setTimeout(() => {
        setVerifiedCards(cached);
        setMarketplaceCardBusy(false);
        setMarketplaceCardError("");
      }, 0);
      return () => clearTimeout(reset);
    }
    let active = true;
    const timer = setTimeout(() => {
      setVerifiedCards(undefined);
      setMarketplaceCardBusy(true);
      setMarketplaceCardError("");
      api<{
        cards: Partial<Record<"wb" | "ozon", RemoteMarketplaceCard>>;
        errors: Record<string, string>;
        staleLinks?: {
          wb?: { previousId: string; article: string; status: "missing" | "replaced" };
        };
      }>(`/api/v1/admin/products/${productId}/marketplace-cards?variantId=${variantId}`)
        .then((data) => {
          if (!active) return;
          const current = latest.current;
          const rows = current.variants || [];
          const row = rows.find((item) => item.serverId === variantId);
          if (!row) return;
          const value = row.marketplace;
          const verified: VerifiedArticles = {};
          const cards = { ...data.cards };
          const links: Record<string, string> = JSON.parse(marketplaceLinkKey);
          const stale = data.staleLinks?.wb;
          const wb = value.wb;
          const recovering = !!(
            stale &&
            !data.errors.wb &&
            stale.previousId === links.wb &&
            stale.article &&
            stale.article === wb.linkedArticle &&
            stale.article === wb.article?.trim() &&
            !wb.publicationPaused &&
            (!wb.replaceLink || wb.staleLinkId === stale.previousId) &&
            (stale.status === "missing" ? !cards.wb : stale.status === "replaced" && cards.wb)
          );
          for (const channel of ["wb", "ozon"] as const) {
            if (ambiguousChannels.includes(channel)) {
              delete cards[channel];
              if (
                candidateKey.includes(channel) &&
                data.errors[channel] === "Найдено несколько связей. Уточните соответствие карточки."
              )
                delete data.errors[channel];
              continue;
            }
            const card = cards[channel];
            if (!card) continue;
            const expected = value[channel].linkedArticle;
            if (
              data.errors[channel] ||
              !card.card?.channel ||
              !card.externalIds?.productId ||
              !card.externalIds.offerId ||
              (expected && card.externalIds.offerId !== expected) ||
              (channel === "wb" &&
                /^\d+$/.test(links.wb) &&
                card.externalIds.productId !== links.wb &&
                !(recovering && stale.status === "replaced"))
            ) {
              delete cards[channel];
              data.errors[channel] ||=
                "Ответ площадки не соответствует сохранённому артикулу варианта.";
              continue;
            }
            verified[channel] = card.externalIds.offerId;
          }
          const selectedContent = editorContent(current, row);
          const initialContent = serverVariants.current.find(
            (item) => item.id === variantId,
          )?.contentOverrides;
          const merged = mergeMarketplaceCards(value, cards, {
            name: selectedContent.name,
            description: selectedContent.description,
            originalName: initialContent?.name ?? original.current?.name,
            originalDescription: initialContent?.description ?? original.current?.description,
            sku: row.sku,
          });
          const recoveredWB =
            recovering && (stale.status === "missing" || verified.wb === stale.article);
          if (recoveredWB) {
            merged.wb = {
              ...merged.wb,
              article: stale.article,
              linkedArticle: stale.article,
              enabled: true,
              replaceLink: true,
              staleLinkId: stale.previousId,
              articleCheck: stale.status === "missing" ? "absent" : "found",
              mode: stale.status === "missing" ? "create" : "link",
              existingId: cards.wb?.externalIds.productId || "",
            };
          } else if (
            wb.staleLinkId &&
            verified.wb &&
            cards.wb?.externalIds.productId === links.wb
          ) {
            merged.wb = {
              ...merged.wb,
              existingId: links.wb,
              staleLinkId: undefined,
              articleCheck: "found",
            };
          }
          if (JSON.stringify(merged) !== JSON.stringify(value))
            update({
              variants: rows.map((item) =>
                item.serverId === variantId
                  ? { ...item, marketplace: merged, marketplaceInitialized: true }
                  : item,
              ),
            });
          const check = { key, articles: verified, recoveredWB };
          setVerifiedCards(check);
          if (Object.keys(data.errors).length === 0) loadedMarketplaceCards.current.set(key, check);
          setMarketplaceCardError(
            Object.entries(data.errors)
              .map(([channel, error]) => `${channel === "wb" ? "Wildberries" : "Ozon"}: ${error}`)
              .join(" "),
          );
        })
        .catch((e) => {
          if (active) setMarketplaceCardError((e as Error).message);
        })
        .finally(() => {
          if (active) setMarketplaceCardBusy(false);
        });
    }, 0);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [
    variant.serverId,
    productId,
    remoteLoaded,
    marketplaceLinkKey,
    ambiguousChannels,
    candidateKey,
    marketplaceCardRevision,
    cardReadKey,
    update,
  ]);
  const creatingFlowwowCard =
    variant.flowwow?.enabled &&
    variant.flowwow.mode === "create" &&
    variant.flowwow.articleCheck === "absent" &&
    !variant.flowwow.publicationPaused;
  const flowwowCategory = variant.flowwow?.category.id || "";
  const flowwowQuote = useFlowwowRetailQuote(
    remoteLoaded ? flowwowCategory : "",
    variant.price,
    Boolean(creatingFlowwowCard),
  );
  const manualMarketplacePrices = variant.marketplacePriceMode === "manual";
  const pricingKey = JSON.stringify({
    id: variant.id,
    price: variant.price,
    attributes: Object.fromEntries(
      packageDimensionCodes.map((code) => [code, variant.attributes[code] ?? null]),
    ),
  });
  const applyCalculatedPrices = useCallback(
    (key: string, prices: { wb: string; ozon: string }) => {
      const input = JSON.parse(key);
      const current = latest.current;
      const row = current.variants?.find((item) => item.id === input.id);
      if (
        !row ||
        row.marketplacePriceMode === "manual" ||
        row.removePending ||
        row.price !== input.price ||
        Object.entries(input.attributes).some(
          ([code, value]) => (row.attributes[code] ?? null) !== value,
        )
      )
        return;
      if (row.wb.price === prices.wb && row.ozon.price === prices.ozon) return;
      update({
        variants: current.variants?.map((item) =>
          item.id === row.id
            ? {
                ...item,
                wb: { ...item.wb, price: prices.wb },
                ozon: { ...item.ozon, price: prices.ozon },
              }
            : item,
        ),
      });
    },
    [update],
  );
  const marketplacePricing = useProductMarketplacePricing(
    pricingKey,
    remoteLoaded &&
      variants.some((row) => !row.archived) &&
      !manualMarketplacePrices &&
      !variant.removePending &&
      !variant.archived,
    applyCalculatedPrices,
  );
  const changeVariant = (patch: Partial<DraftVariant>) =>
    editDraft({
      variants: (latest.current.variants || variants).map((item) =>
        item.id === variant.id ? { ...item, ...patch } : item,
      ),
    });
  const changeAttributes = (code: string, value: string | number | boolean | string[] | null) =>
    changeVariant({ attributes: { ...variant.attributes, [code]: value } });
  const editorSchema = plant && draft.categoryId ? plantEditorSchema(schema) : schema;
  const productSchema = editorSchema.filter((item) => item.scope === "product");
  const variantSchema = schema.filter(
    (item) => item.scope === "variant" && !/^(package_|shipping_)/.test(item.code),
  );
  const packagingSchema = schema.filter(
    (item) => item.scope === "variant" && /^(package_|shipping_)/.test(item.code),
  );
  const ownGallery = Boolean(variant.mediaCustomized || variant.media?.length);
  const gallery = variantGallery(draft, variant.id);
  const changeGallery = (media: DraftMedia[]) =>
    editDraft(replaceVariantGallery(latest.current, variant.id, media));
  const selectTab = (value: "product" | "channels" | "faq") => {
    setTab(value);
    update({ editorTab: value });
    const url = new URL(location.href);
    url.searchParams.set("editor", value);
    url.searchParams.delete("step");
    history.replaceState(null, "", url.pathname + url.search);
  };
  const close = () => {
    if (mediaBusy || saving) return;
    if (update({})) onClose();
  };
  const upload = async (files: FileList | null) => {
    if (!files?.length) return;
    setMediaBusy(true);
    setMediaError("");
    try {
      for (const file of Array.from(files)) {
        if (!file.type.startsWith("image/") && !file.type.startsWith("video/")) {
          setMediaError("Добавляйте изображения или видео.");
          continue;
        }
        const id = crypto.randomUUID();
        await saveDraftMedia(id, file);
        const photo: DraftMedia = { id, name: file.name, type: file.type };
        editDraft(appendGalleryMedia(latest.current, variant.id, photo));
      }
    } catch {
      setMediaError("Не удалось сохранить файл. Проверьте свободное место в браузере.");
    } finally {
      setMediaBusy(false);
    }
  };
  const removeMedia = (id: string) => {
    const currentGallery = variantGallery(latest.current, variant.id);
    const item = currentGallery.find((photo) => photo.id === id);
    if (!item) return;
    if (!canManage && item.serverId) return;
    const media = currentGallery.filter((photo) => photo.id !== id);
    const saved = editDraft(replaceVariantGallery(latest.current, variant.id, media));
    if (!saved) return;
    const retained =
      latest.current.media.some((photo) => photo.id === id) ||
      latest.current.variants?.some((row) => row.media?.some((photo) => photo.id === id));
    if (!item.source && !retained)
      void deleteDraftMedia(id).catch(() =>
        setMediaError("Не удалось освободить место в браузере."),
      );
  };
  const addVariant = () => {
    const next: DraftVariant = {
      ...seedVariant({ ...draft, price: variant.price }),
      id: crypto.randomUUID(),
      label: `Вариант ${variants.filter((row) => !row.archived).length + 1}`,
      attributes: {},
      media: [],
      mediaInitialized: true,
      mediaCustomized: true,
      price: variant.price,
      active: false,
      ozon: emptyProductDraft().ozon,
      wb: emptyProductDraft().wb,
    };
    editDraft({ variants: [...variants, next], selectedVariantId: next.id });
  };
  type Receipt = {
    product: Product;
    saveId: string;
    warnings?: string[];
    variantIds: Record<string, number>;
    archived: number[] | null;
  };
  const completeSave = useCallback(
    (command: PendingEditorSave, receipt: Receipt) => {
      if (pendingRef.current?.saveId !== command.saveId) return;
      if (
        receipt.saveId !== command.saveId ||
        receipt.product.id !== command.productId ||
        !Number.isSafeInteger(receipt.product.editorRevision)
      )
        throw new Error("Сервер не подтвердил сохранение карточки.");
      const current =
        product &&
        initial.draft.pendingSave &&
        product.editorRevision !== initial.draft.baseRevision &&
        product.editorRevision !== receipt.product.editorRevision
          ? product
          : receipt.product;
      const stored = loadProductDraft(storageKey).draft;
      try {
        if (stored.pendingSave?.saveId === command.saveId) {
          const selected = command.selectedVariant;
          const selectedId = selected && (selected > 0 ? selected : receipt.variantIds[selected]);
          const clean = productToDraft(current);
          const selectedDraft =
            selectedId &&
            latest.current.variants?.find((row) => row.id === latest.current.selectedVariantId);
          if (selectedId && selectedDraft)
            clean.variants = [
              {
                ...selectedDraft,
                id: `variant-${selectedId}`,
                serverId: selectedId,
                media: [],
                mediaInitialized: false,
              },
            ];
          saveProductDraft(
            {
              ...clean,
              baseRevision: current.editorRevision,
              remoteInitialized: false,
              selectedVariantId: selectedId ? `variant-${selectedId}` : undefined,
              editorTab: product ? latest.current.editorTab : "product",
            },
            `ficusin:product-edit-draft:v2:${accountId}:${command.productId}`,
          );
          if (!product) localStorage.removeItem(storageKey);
        }
      } catch {
        // Already committed. A remaining local command can still replay its receipt.
      }
      pendingRef.current = undefined;
      const archived = command.removed.filter((row) => receipt.archived?.includes(row.id));
      const deleted = command.removed.length - archived.length;
      const message = [
        "Сохранено на сайте.",
        ...new Set([...(command.priceWarnings || []), ...(receipt.warnings || [])]),
        deleted ? `Удалено вариантов: ${deleted}.` : "",
        archived.length
          ? `В архиве из-за связей: ${archived.map((row) => row.label).join(", ")}.`
          : "",
      ]
        .filter(Boolean)
        .join(" ");
      onSaved(current, message);
    },
    [storageKey, accountId, onSaved, product, initial.draft],
  );
  const submitPending = async (command: PendingEditorSave) => {
    setSaving(true);
    try {
      const receipt = await api<Receipt>(
        `/api/v1/admin/products/${command.productId}/editor-commit`,
        { method: "POST", body: command.body, signal: AbortSignal.timeout(90000) },
      );
      completeSave(command, receipt);
    } catch (cause) {
      if (pendingRef.current?.saveId !== command.saveId) return;
      const { status, userMessage } = cause as { status?: number; userMessage?: string };
      if (status && status >= 400 && status < 500 && status !== 408 && status !== 429) {
        pendingRef.current = undefined;
        setPending(undefined);
        if (status === 409 && userMessage === "Карточка уже изменилась") {
          writeBlocked.current = true;
          if (loadProductDraft(storageKey).draft.pendingSave?.saveId === command.saveId)
            localStorage.removeItem(storageKey);
          setConflict(command.productId);
        } else {
          update({
            pendingSave: undefined,
            ...(userMessage?.toLowerCase().includes("загруз") && { preparedPhotos: undefined }),
          });
          setRemoteError((cause as Error).message);
        }
      } else {
        setRemoteError("Сервер не подтвердил сохранение. Нажмите «Сохранить» ещё раз.");
        setPending(command);
      }
    } finally {
      setSaving(false);
    }
  };
  useEffect(() => {
    const command = initial.draft.pendingSave;
    if (!command || command.accountId !== accountId) return;
    let active = true;
    const controller = new AbortController();
    api<Receipt>(`/api/v1/admin/products/${command.productId}/editor-commits/${command.saveId}`, {
      signal: controller.signal,
    })
      .then((receipt) => {
        if (active && pendingRef.current?.saveId === command.saveId) completeSave(command, receipt);
      })
      .catch(() => {
        /* The Save button replays the original request when there is no receipt. */
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [initial, accountId, completeSave]);
  const apply = async (created?: Product, approvedPrices?: EditorPricePreview) => {
    const targetProduct = created || product;
    const section = submissionSection();
    if (!section) return;
    const plant = section === "plants";
    const archivedIds = new Set(
      serverVariants.current.filter((row) => row.archived).map((row) => row.id),
    );
    const variants = (latest.current.variants || [])
      .filter((row) => !row.archived && !archivedIds.has(row.serverId ?? 0))
      .map((row) => ({ ...row, label: categoryVariantName(row, section) }));
    const variant =
      variants.find((row) => row.id === latest.current.selectedVariantId && !row.removePending) ||
      variants.find((row) => !row.removePending);
    if (!targetProduct || saving || loading || !remoteLoaded || mediaBusy) return;
    if (!variant) {
      setRemoteError("Для сохранения нужен хотя бы один рабочий вариант товара.");
      return;
    }
    if (!canManage) {
      const removesSavedPhoto = (wanted: DraftMedia[], known: ProductMedia[]) =>
        known.some((photo) => !wanted.some((item) => item.serverId === photo.id));
      if (
        variants.some((item) => item.removePending) ||
        removesSavedPhoto(latest.current.media, serverMedia.current) ||
        variants.some(
          (item) =>
            item.serverId &&
            item.mediaInitialized &&
            removesSavedPhoto(
              variantMediaToPersist(latest.current, item.id),
              serverVariantMedia.current.get(item.serverId) || [],
            ),
        )
      ) {
        setRemoteError(
          "Удаление сохранённых вариантов и фотографий доступно владельцу. Восстановите их в черновике перед сохранением.",
        );
        return;
      }
    }
    const activeContent = variants
      .filter((row) => !row.archived && !row.removePending)
      .map((row) => editorContent(draft, row));
    if (!draft.name.trim() || !draft.categoryId || activeContent.some((row) => !row.name.trim())) {
      setRemoteError("Укажите название и категорию товара.");
      return;
    }
    if (
      activeContent.some(
        (row) => (row.warnings || "").split("\n").filter((value) => value.trim()).length > 4,
      )
    ) {
      setRemoteError("Оставьте не более четырёх предупреждений для каждого варианта.");
      return;
    }
    if (
      activeContent.some((row) =>
        row.faq.some((item) => !item.question.trim() || !item.answer.trim()),
      )
    ) {
      setRemoteError("Заполните вопрос и ответ в каждой строке FAQ.");
      return;
    }
    if (plant && variants.some((item) => !item.removePending && !item.archived && !item.label)) {
      setRemoteError("Укажите диаметр горшка для каждого варианта в характеристиках.");
      return;
    }
    if (
      variants.some(
        (item) =>
          !item.removePending &&
          !item.archived &&
          (!item.label.trim() ||
            !item.price.trim() ||
            !Number.isFinite(Number(item.price)) ||
            Number(item.price) < 0 ||
            !Number.isInteger(Number(item.wholesaleMinQty)) ||
            Number(item.wholesaleMinQty) < 1),
      )
    ) {
      setRemoteError("Проверьте названия вариантов, цены и оптовый минимум.");
      return;
    }
    setSaving(true);
    setRemoteError("");
    try {
      let priceApproval = approvedPrices?.fingerprint;
      let priceWarnings = approvedPrices?.warnings;
      if (!created && canManage && !priceApproval) {
        const priceChecks = variants.flatMap((item) => {
          const old = serverVariants.current.find((row) => row.id === item.serverId);
          if (!old || item.removePending || item.archived) return [];
          const sitePriceMinor = Math.round(Number(item.price) * 100);
          const retailChanged = sitePriceMinor !== Math.round(old.price * 100);
          const excludedChannels = (["wb", "ozon", "flowwow"] as const).filter((ch) => {
            const config = ch === "flowwow" ? item.flowwow : item.marketplace[ch];
            return (
              config?.publicationPaused ||
              config?.replaceLink ||
              (item.marketplacePriceMode !== "manual" && item.priceSyncExcluded?.includes(ch)) ||
              (item.marketplacePriceMode === "manual" && (ch !== "wb" || !item.manualWBPriceEdited))
            );
          });
          const wbLink = channelLinks[String(old.id)]?.wb;
          const wb = item.marketplace.wb;
          const wbRecovery =
            wb.staleLinkId &&
            wb.staleLinkId === wbLink &&
            wb.article?.trim() &&
            !wb.publicationPaused &&
            wb.replaceLink &&
            (wb.articleCheck === "absent" || (wb.articleCheck === "found" && wb.existingId))
              ? {
                  previousId: wb.staleLinkId,
                  article: wb.article.trim(),
                  ...(wb.articleCheck === "found" && { targetId: wb.existingId }),
                }
              : undefined;
          const linkedWB =
            !!wbLink &&
            wbLink !== "!ambiguous" &&
            (!excludedChannels.includes("wb") || !!wbRecovery);
          if (!retailChanged && !linkedWB) return [];
          let wbPriceMinor: number | undefined;
          if (linkedWB && item.marketplacePriceMode === "manual") {
            wbPriceMinor = Math.round(Number(item.wb.price) * 100);
            if (!Number.isSafeInteger(wbPriceMinor) || wbPriceMinor <= 0)
              throw new Error(`Укажите положительную цену Wildberries для варианта ${item.label}.`);
          }
          const attributes = Object.fromEntries(
            packageDimensionCodes
              .filter((code) => (item.attributes[code] ?? null) !== (old.attributes[code] ?? null))
              .map((code) => [code, item.attributes[code] ?? null]),
          );
          return [
            {
              variantId: old.id,
              sitePriceMinor,
              excludedChannels,
              ...((!retailChanged || wbRecovery) && { checkWBPrice: true }),
              ...(wbRecovery && { wbRecovery }),
              ...(wbPriceMinor !== undefined && { wbPriceMinor }),
              ...(Object.keys(attributes).length && { attributes }),
            },
          ];
        });
        if (priceChecks.length) {
          let preview: EditorPricePreview;
          try {
            preview = await api<EditorPricePreview>(
              `/api/v1/admin/products/${targetProduct.id}/editor-price-preview`,
              {
                method: "POST",
                body: JSON.stringify({ variants: priceChecks }),
                signal: AbortSignal.timeout(30000),
              },
            );
          } catch (error) {
            throw new Error("Не удалось сверить цены продавца. " + (error as Error).message);
          }
          if (!Array.isArray(preview.prices) || (preview.prices.length && !preview.fingerprint))
            throw new Error("Площадка не подтвердила расчёт цен. Сохраните ещё раз.");
          if (preview.prices.length && priceChecks.some((check) => check.wbRecovery)) {
            setPricePreview(preview);
            return;
          }
          priceApproval = preview.fingerprint;
          priceWarnings = preview.warnings;
        }
      }
      const base = original.current!;
      const body: Record<string, unknown> = {};
      if (draft.name !== base.name) body.name = draft.name.trim();
      if (draft.description !== base.description) body.description = draft.description;
      if (draft.categoryId !== base.categoryId) {
        body.categoryId = draft.categoryId;
        body.catalogSection = section;
      }
      if (plant) {
        if (draft.latinName !== base.latinName) body.latinName = draft.latinName;
        if (draft.care !== base.careInstructions) body.careInstructions = draft.care;
        const warnings = (draft.warnings || "")
          .split("\n")
          .map((item) => item.trim())
          .filter(Boolean);
        if (warnings.length > 4) throw new Error("Оставьте не более четырёх предупреждений.");
        if (JSON.stringify(warnings) !== JSON.stringify(base.importantWarnings || []))
          body.importantWarnings = warnings;
      }
      const faq = draft.faq.map(({ question, answer }) => ({ question, answer }));
      const passport = { ...base.passport, ...(plant ? draft.passport : {}), faq };
      if (JSON.stringify(passport) !== JSON.stringify(base.passport || {}))
        body.passport = passport;
      const attrs = attributeDelta(productSchema, draft.attributes, base.attributes || {});
      if (Object.keys(attrs).length) body.attributes = attrs;
      const removed = variants.filter((item) => item.removePending && item.serverId);
      const variantIds = new Map(
        variants.map((row, index) => [row.id, row.serverId ?? -(index + 1)]),
      );
      const edits = [];
      for (const item of variants) {
        if (item.removePending) continue;
        const old = serverVariants.current.find((row) => row.id === item.serverId);
        if (!old) {
          if (item.serverId)
            throw new Error("Список вариантов изменился. Откройте карточку заново.");
          if (!canManage) throw new Error("Создание вариантов доступно владельцу.");
          edits.push({
            id: variantIds.get(item.id)!,
            label: item.label,
            priceMinor: Math.round(Number(item.price) * 100),
            wholesaleMinQty: Number(item.wholesaleMinQty),
            active: item.active,
            attributes: attributeDelta(
              schema.filter((field) => field.scope === "variant"),
              item.attributes,
              {},
            ),
            externalIds: [],
          });
          continue;
        }
        const attributes = attributeDelta(
          schema.filter((field) => field.scope === "variant"),
          item.attributes,
          old.attributes,
        );
        const contentChanged =
          JSON.stringify(item.contentOverrides || {}) !==
          JSON.stringify(old.contentOverrides || {});
        if (
          !contentChanged &&
          item.label === old.label &&
          Number(item.price) === old.price &&
          Number(item.wholesaleMinQty) === old.wholesaleMinQty &&
          item.active === old.active &&
          item.archived === old.archived &&
          !Object.keys(attributes).length
        )
          continue;
        edits.push(
          canManage
            ? {
                id: item.serverId,
                ...(contentChanged && { contentOverrides: item.contentOverrides || {} }),
                label: item.label,
                ...(Number(item.price) !== old.price && {
                  priceMinor: Math.round(Number(item.price) * 100),
                }),
                wholesaleMinQty: Number(item.wholesaleMinQty),
                active: item.active,
                archived: item.archived,
                attributes,
              }
            : {
                id: item.serverId,
                label: item.label,
                attributes,
                ...(contentChanged && { contentOverrides: item.contentOverrides || {} }),
              },
        );
      }
      if (edits.length) body.variants = edits;
      type PhotoRef =
        | { mediaId: number; source?: string; primary?: boolean }
        | { upload: string; primary?: boolean };
      const galleries: { variantId: number; before: number[]; photos: PhotoRef[] }[] = [];
      const prepareGallery = async (
        variantId: number,
        items: DraftMedia[],
        known: ProductMedia[],
      ) => {
        const cover = variantId === 0 ? commonCover(latest.current) : undefined;
        const isCover = (photo: DraftMedia) =>
          cover
            ? photo.id === cover.id || Boolean(cover.source && cover.source === photo.source)
            : Boolean(known.find((row) => row.id === photo.serverId)?.primary);
        if (
          items.length === known.length &&
          items.every(
            (photo, i) =>
              photo.serverId === known[i].id &&
              (variantId !== 0 || known[i].primary === isCover(photo)),
          )
        )
          return;
        const photos: PhotoRef[] = [];
        for (const item of items) {
          const all = [
            ...known,
            ...serverMedia.current,
            ...[...serverVariantMedia.current.values()].flat(),
          ];
          const byId = item.serverId && all.find((photo) => photo.id === item.serverId);
          if (byId) {
            photos.push({
              mediaId: byId.id,
              source: byId.url,
              ...(isCover(item) && { primary: true }),
            });
            continue;
          }
          if (item.source) {
            const source = all.find((row) => row.url === item.source);
            const mediaId = source?.id || item.serverId;
            if (!mediaId)
              throw new Error(`Фото «${item.name}» отсутствует в карточке. Выберите его заново.`);
            photos.push({ mediaId, source: item.source, ...(isCover(item) && { primary: true }) });
            continue;
          }
          const prepared = latest.current.preparedPhotos?.[item.id];
          let token =
            prepared?.productId === targetProduct.id &&
            prepared.accountId === accountId &&
            prepared.expiresAt > Date.now()
              ? prepared.token
              : undefined;
          if (!token) {
            token = await stageEditorPhoto(targetProduct.id, item);
            if (
              !update({
                preparedPhotos: {
                  ...latest.current.preparedPhotos,
                  [item.id]: {
                    token,
                    productId: targetProduct.id,
                    accountId,
                    expiresAt: Date.now() + 29 * 86400000,
                  },
                },
              })
            )
              throw new Error("Не удалось записать подготовленное фото в черновик.");
          }
          photos.push({ upload: token, ...(isCover(item) && { primary: true }) });
        }
        galleries.push({ variantId, before: known.map((row) => row.id), photos });
      };
      await prepareGallery(0, latest.current.media, serverMedia.current);
      for (const row of variants) {
        if (!row.mediaInitialized || row.archived || row.removePending) continue;
        await prepareGallery(
          variantIds.get(row.id)!,
          variantMediaToPersist(latest.current, row.id),
          serverVariantMedia.current.get(row.serverId ?? 0) ?? [],
        );
      }
      const planVariants = variants
        .filter((row) => !row.archived && !row.removePending)
        .map((row) => ({
          variantId: variantIds.get(row.id)!,
          priceMode: row.marketplacePriceMode || "auto",
          priceSyncExcluded: row.priceSyncExcluded,
          saby: sabyOf(row),
          marketplace: marketplaceOf(row),
          articleSelections: Object.fromEntries(
            (["ozon", "wb"] as const).flatMap((channel) => {
              const ch = row.marketplace[channel];
              const entered = editedConflictArticles.current.get(
                `${productId}/${row.serverId}/${channel}`,
              );
              if (
                channelLinks[String(row.serverId)]?.[channel] !== "!ambiguous" ||
                !entered ||
                entered !== ch.article?.trim()
              )
                return [];
              if (ch.articleCheck === "found" && ch.existingId) return [[channel, ch.existingId]];
              if (ch.articleCheck === "absent" && ch.confirmedNewArticle === entered)
                return [[channel, "new:" + entered]];
              return [];
            }),
          ),
          ozonPrice: row.ozon.price,
          wbPrice: row.wb.price,
          flowwow: flowwowPlan(row.flowwow || blankFlowwow()),
        }));
      const baseRevision = latest.current.baseRevision ?? created?.editorRevision;
      if (!Number.isSafeInteger(baseRevision))
        throw new Error("Не удалось получить версию карточки.");
      const saveId = crypto.randomUUID();
      const command = {
        productId: targetProduct.id,
        priceWarnings,
        saveId,
        accountId,
        selectedVariant: variantIds.get(variant.id),
        removed: removed.map((row) => ({ id: row.serverId!, label: row.label })),
        body: JSON.stringify({
          saveId,
          baseRevision,
          ...(priceApproval && { priceApproval }),
          preserveManualWB: variants
            .filter(
              (item) =>
                item.serverId &&
                item.marketplacePriceMode === "manual" &&
                !item.manualWBPriceEdited,
            )
            .map((item) => item.serverId),
          product: body,
          remove: removed.map((row) => row.serverId),
          galleries,
          collections: latest.current.collectionMemberships || {},
          ...(canManage && { config: { variants: planVariants } }),
        }),
      };
      if (!update({ pendingSave: command }))
        throw new Error("Не удалось записать попытку сохранения в черновик.");
      pendingRef.current = command;
      await submitPending(command);
    } catch (cause) {
      const connection =
        cause instanceof TypeError ||
        (cause instanceof DOMException && cause.name === "TimeoutError");
      setRemoteError(
        connection
          ? "Не удалось подготовить все фотографии. Черновик сохранён. Нажмите «Сохранить» ещё раз."
          : (cause as Error).message,
      );
    } finally {
      setSaving(false);
    }
  };
  const createProduct = async () => {
    if (saving || mediaBusy) return;
    const current = latest.current;
    if (!current.name.trim() || !current.categoryId) {
      setRemoteError("Укажите название и категорию товара.");
      return;
    }
    const section = submissionSection();
    if (!section) return;
    const currentVariants = (current.variants || []).filter(
      (row) => !row.removePending && !row.archived,
    );
    for (const row of currentVariants) {
      const saby = sabyOf(row);
      if (saby.mode === "link" ? !saby.existingCode.trim() : !saby.category.id || !saby.folder.id) {
        setRemoteError("Выберите категорию и раздел СБИС или укажите код уже созданного товара.");
        return;
      }
    }
    // Persist identity before the first request. If its response is lost, the
    // same draft replays the server receipt instead of creating another card.
    const creationId = current.creationId || crypto.randomUUID();
    if (!current.creationId && !update({ creationId })) {
      setRemoteError(
        "Не удалось сохранить ключ создания. Освободите хранилище браузера и повторите.",
      );
      return;
    }
    setSaving(true);
    setRemoteError("");
    try {
      let created: Product;
      if (current.remoteCreatedProductId) {
        const result = await api<{ products: Product[] }>(
          `/api/v1/admin/products?id=${current.remoteCreatedProductId}`,
        );
        const found = result.products.find((p) => p.id === current.remoteCreatedProductId);
        if (!found) throw new Error("Созданная карточка не найдена");
        created = found;
      } else {
        const first = currentVariants[0];
        if (!first) throw new Error("Добавьте вариант товара");
        const result = await api<{ product: Product }>("/api/v1/admin/products", {
          method: "POST",
          body: JSON.stringify({
            creationId,
            name: current.name,
            description: current.description,
            latinName: current.latinName,
            categoryId: current.categoryId,
            catalogSection: section,
            priceMinor: Math.round(Number(first.price) * 100),
            attributes: current.attributes,
            variantAttributes: first.attributes,
          }),
        });
        created = result.product;
        update({ remoteCreatedProductId: created.id, baseRevision: created.editorRevision });
      }
      original.current = created;
      const rows = await api<{ variants: AdminVariant[] }>(
        `/api/v1/admin/products/${created.id}/variants`,
      );
      serverVariants.current = rows.variants;
      update({
        variants: latest.current.variants?.map((row, i) => ({
          ...row,
          ...(row.serverId || i === 0 ? { serverId: row.serverId || rows.variants[0]?.id } : {}),
        })),
      });
      setSaving(false);
      await apply(created);
    } catch (error) {
      setRemoteError((error as Error).message);
      setSaving(false);
    }
  };
  function submitEditor() {
    const missing = canManage
      ? variants
          .filter((row) => !row.removePending && !row.archived)
          .flatMap((row) => {
            const pending = [row.marketplace.wb, row.marketplace.ozon, row.flowwow].find(
              (c) => c?.articleCheck === "pending" || c?.articleCheck === "failed",
            );
            if (pending) return [`проверка артикула «${pending.article}»`];
            const m = marketplaceOf(row),
              links = channelLinks[String(row.serverId)] || {};
            return marketplaceMissing(m, links);
          })
      : [];
    if (missing.length) {
      setRemoteError(`Заполните: ${[...new Set(missing)].join(", ")}.`);
      return;
    }
    const invalidPrice = variants.find(
      (item) =>
        !item.archived &&
        !item.removePending &&
        (!item.price.trim() || !Number.isFinite(Number(item.price)) || Number(item.price) < 0),
    );
    if (invalidPrice) {
      setRemoteError(
        `Укажите цену на сайте для варианта «${invalidPrice.label || "Диаметр не указан"}».`,
      );
      return;
    }
    if (product) void apply();
    else void createProduct();
  }
  const saveDisabled =
    loading ||
    !remoteLoaded ||
    saving ||
    mediaBusy ||
    !metadataReady ||
    (Boolean(product) && canManage && planState === "loading");
  const resumeSave = useEffectEvent(submitEditor);
  useEffect(() => {
    if (retrySaveAfterPlan.current && !saveDisabled && planState === "ready") {
      retrySaveAfterPlan.current = false;
      resumeSave();
    }
  }, [planState, saveDisabled]);
  const marketplace = variant.marketplace;
  const linkedMarketplaces = channelLinks[String(variant.serverId)] || {};
  const sabyEditor = sabyOf(variant);
  const changeMarketplace = (value: MarketplaceCommon) => {
    changeVariant({ marketplace: value, marketplaceInitialized: true });
    setRemoteError((message) => (message.startsWith("Заполните:") ? "" : message));
  };
  const changeSaby = (value: SabyEditorConfig, field: SabyEditorField) => {
    const current = latest.current;
    editDraft({
      sabyDefaults: {
        ...current.sabyDefaults,
        ...(field === "category" ? { category: value.category } : {}),
        ...(field === "folder" ? { folder: value.folder } : {}),
      },
      variants: (current.variants || variants).map((row) =>
        row.id === variant.id
          ? {
              ...row,
              sabyEditor: {
                ...sabyOf(row),
                ...(field === "existingCode" && {
                  mode: value.mode,
                  category: blankCategory(),
                  folder: blankCategory(),
                }),
                [field]: value[field],
              },
              sabyEditorTouched: {
                ...row.sabyEditorTouched,
                ...(field === "existingCode" && { category: true, folder: true, mode: true }),
                [field]: true,
              },
            }
          : row,
      ),
    });
  };
  const marketplacePriceField = (provider: "wb" | "ozon", label: string) => {
    return (
      <label>
        {label}
        <NumericInput
          readOnly={
            !manualMarketplacePrices || !canManage || variant.removePending || variant.archived
          }
          min="0"
          step="0.01"
          value={
            manualMarketplacePrices || variant.removePending || variant.archived
              ? (variant[provider] || draft[provider]).price
              : marketplacePricing.result?.[provider] || ""
          }
          placeholder={
            manualMarketplacePrices
              ? "Укажите цену"
              : marketplacePricing.result
                ? "Нет расчёта"
                : "Рассчитываем…"
          }
          onChange={(event) =>
            changeVariant({
              ...(provider === "wb" && { manualWBPriceEdited: true }),
              [provider]: { ...(variant[provider] || draft[provider]), price: event.target.value },
            })
          }
        />
      </label>
    );
  };
  const priceField = (
    <label>
      Цена на сайте, ₽ *
      <NumericInput
        required
        disabled={Boolean(product) && !canManage}
        min="0"
        step="0.01"
        value={variant.price}
        onChange={(event) => {
          changeVariant({ price: event.target.value });
          if (
            event.target.value.trim() &&
            Number.isFinite(Number(event.target.value)) &&
            Number(event.target.value) >= 0
          )
            setRemoteError((message) =>
              message.startsWith("Укажите цену на сайте") ? "" : message,
            );
        }}
      />
    </label>
  );
  if (conflict)
    return (
      <div className="product-creation-page">
        <p role="alert">Карточка уже изменилась. Откройте актуальную версию.</p>
        <button
          onClick={() =>
            product
              ? location.reload()
              : location.assign(`/admin?section=products&product=${conflict}`)
          }
        >
          Открыть актуальную
        </button>
      </div>
    );
  if (pending)
    return (
      <div className="product-creation-page editor-page">
        <p role="alert">
          {remoteError || "Ожидаем подтверждения сохранения. Можно нажать «Сохранить» ещё раз."}
        </p>
        <button
          type="button"
          className="admin-primary"
          disabled={saving}
          onClick={() => void submitPending(pending)}
        >
          Сохранить
        </button>
        <button type="button" className="admin-action" disabled={saving} onClick={onClose}>
          Закрыть редактор
        </button>
      </div>
    );
  if (migrationBlocked)
    return (
      <div className="product-creation-page editor-page">
        <p role="alert">{saveError || initial.error}</p>
        <button type="button" className="admin-action" onClick={onClose}>
          Закрыть редактор
        </button>
      </div>
    );
  if (remoteLoaded && variants.every((row) => row.archived))
    return (
      <div className="product-creation-page editor-page">
        <h1>{draft.name}</h1>
        <p>У товара нет рабочих вариантов.</p>
        {canManage && (
          <button type="button" className="admin-primary" onClick={addVariant}>
            Добавить вариант
          </button>
        )}
        <button type="button" className="admin-action" onClick={onClose}>
          Закрыть редактор
        </button>
      </div>
    );
  return (
    <EditorSaveLock
      saving={saving}
      blocked={saving || mediaBusy || !!saveError || !!pricePreview || mergeOpen}
      dialogs={
        <>
          {mergeOpen && product && mergeCandidates && onMerged && (
            <EditorMergeCards
              target={product}
              candidates={mergeCandidates}
              onClose={() => setMergeOpen(false)}
              onMerged={onMerged}
            />
          )}
          {pricePreview && (
            <EditorPriceConfirmation
              preview={pricePreview}
              labels={new Map(variants.map((row) => [row.serverId || 0, row.label]))}
              onCancel={() => setPricePreview(undefined)}
              onConfirm={() => {
                setPricePreview(undefined);
                void apply(undefined, pricePreview);
              }}
            />
          )}
        </>
      }
    >
      <header className="editor-heading">
        <div>
          <h1>{product ? draft.name || "Редактирование товара" : "Новый товар"}</h1>
          <p>
            {product
              ? `Артикул ${variant.sku || product.sku} · ${product.status === "published" ? "Опубликован" : product.status === "archived" ? "В архиве" : "Черновик"}`
              : "Черновик · ещё не опубликован"}
          </p>
        </div>
        <div className="editor-heading-actions">
          <span role="status">
            {saveError
              ? "Не сохранено"
              : mediaBusy
                ? "Сохраняем файлы…"
                : draft.updatedAt
                  ? "Черновик сохранён"
                  : "Автосохранение включено"}
          </span>
          <button
            type="button"
            className="editor-close"
            aria-label="Закрыть редактор"
            disabled={mediaBusy || saving}
            onClick={close}
          >
            <svg
              width="22"
              height="22"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.8"
              strokeLinecap="round"
              aria-hidden="true"
            >
              <path d="m6 6 12 12M18 6 6 18" />
            </svg>
          </button>
        </div>
      </header>
      {(saveError || remoteError) && (
        <p role="alert" className="editor-alert">
          {saveError || remoteError}
          {product && !remoteLoaded && !loading && (
            <button
              type="button"
              className="admin-action"
              onClick={() => {
                setLoading(true);
                setRemoteError("");
                setRemoteRevision((value) => value + 1);
              }}
            >
              Повторить загрузку
            </button>
          )}
        </p>
      )}
      <div className="editor-tabs" role="tablist" aria-label="Разделы товара">
        <button
          type="button"
          role="tab"
          aria-selected={tab === "product"}
          onClick={() => selectTab("product")}
        >
          Товар
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "channels"}
          onClick={() => selectTab("channels")}
        >
          Маркетплейсы
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "faq"}
          onClick={() => selectTab("faq")}
        >
          Вопросы и ответы
        </button>
      </div>
      <section className="editor-variants" aria-label="Варианты товара">
        <div>
          <h2>
            Варианты товара <span>{variants.filter((row) => !row.archived).length}</span>
          </h2>
          <span>Размер, фасовка или исполнение</span>
        </div>
        <fieldset
          className="editor-protected-fields editor-variant-buttons"
          disabled={!remoteLoaded}
        >
          {variants
            .filter((item) => !item.archived)
            .map((item) => (
              <div
                className="editor-variant-card"
                key={item.id}
                data-removable={
                  (canManage &&
                    !item.archived &&
                    (Boolean(item.serverId) || variants.length > 1)) ||
                  undefined
                }
              >
                <button
                  type="button"
                  aria-pressed={variant.id === item.id}
                  onClick={() => update({ selectedVariantId: item.id })}
                >
                  <strong>
                    {item.label || "Диаметр не указан"}
                    {item.removePending
                      ? " · будет удалён или архивирован"
                      : item.archived
                        ? " · архив"
                        : ""}
                  </strong>
                  <small>
                    {money.format(Number(item.price) || 0)}
                    {item.sku ? ` · ${item.sku}` : ""}
                  </small>
                </button>
                {canManage && !item.archived && (Boolean(item.serverId) || variants.length > 1) && (
                  <button
                    type="button"
                    className="editor-remove-variant"
                    aria-label={`${item.removePending ? "Отменить удаление варианта" : "Удалить вариант"} ${item.label || "без названия"}`}
                    title={
                      item.removePending
                        ? "Отменить удаление"
                        : "Удалить или архивировать при сохранении"
                    }
                    disabled={saving || mediaBusy}
                    onClick={() =>
                      editDraft({
                        variants: item.serverId
                          ? variants.map((row) =>
                              row.id === item.id
                                ? { ...row, removePending: !row.removePending }
                                : row,
                            )
                          : variants.filter((row) => row.id !== item.id),
                        selectedVariantId:
                          variant.id === item.id
                            ? variants.find(
                                (row) => row.id !== item.id && !row.removePending && !row.archived,
                              )?.id || item.id
                            : variant.id,
                      })
                    }
                  >
                    {item.removePending ? (
                      <svg
                        width="16"
                        height="16"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="2"
                        strokeLinecap="round"
                        strokeLinejoin="round"
                        aria-hidden="true"
                      >
                        <path d="M9 10H4V5m0 5 4-4a7 7 0 1 1-1 11" />
                      </svg>
                    ) : (
                      <svg
                        width="16"
                        height="16"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="2"
                        strokeLinecap="round"
                        aria-hidden="true"
                      >
                        <path d="m6 6 12 12M18 6 6 18" />
                      </svg>
                    )}
                  </button>
                )}
              </div>
            ))}
          <button
            type="button"
            className="editor-add-variant"
            disabled={Boolean(product) && !canManage}
            onClick={addVariant}
          >
            + Добавить вариант
          </button>
          {product && mergeCandidates && product.status !== "archived" && (
            <button
              type="button"
              className="editor-add-variant"
              disabled={!remoteLoaded}
              onClick={() => {
                if (latest.current.hasUserChanges) {
                  setRemoteError("Сохраните изменения перед объединением карточек.");
                  return;
                }
                setMergeOpen(true);
              }}
            >
              Объединить с карточкой
            </button>
          )}
        </fieldset>
      </section>
      <div className="editor-layout" data-tab={tab}>
        {tab === "product" && (
          <ProductPhotoGallery
            items={gallery}
            cover={commonCover(draft)}
            variantLabel={variant.label || "Диаметр не указан"}
            inherited={!ownGallery && gallery.length > 0}
            busy={mediaBusy || saving}
            disabled={loading || (Boolean(product) && !remoteLoaded)}
            canRemove={(item) => canManage || !item.serverId}
            error={mediaError}
            onChange={changeGallery}
            onCover={(item) => editDraft(selectGalleryCover(latest.current, item))}
            onRemove={removeMedia}
            onUpload={(files) => void upload(files)}
          />
        )}
        <div
          className="editor-information"
          key={tab}
          role="tabpanel"
          aria-label={
            tab === "product" ? "Товар" : tab === "faq" ? "Вопросы и ответы" : "Маркетплейсы"
          }
        >
          {tab === "product" ? (
            <>
              <section className="editor-section">
                <h2>Основное</h2>
                <div className="editor-product-basics">
                  <div className="editor-fields editor-main-fields">
                    <label className="wide">
                      Название товара *
                      <input
                        className="editor-product-name"
                        value={content.name}
                        onChange={(event) => changeContent({ name: event.target.value })}
                        placeholder="Название товара"
                      />
                    </label>
                    <div className="wide admin-field">
                      <span className="admin-field-label">Категория на сайте *</span>
                      {categoryLoadMessage && (
                        <p role="alert">
                          {categoryLoadMessage}{" "}
                          <button
                            type="button"
                            className="admin-action"
                            onClick={() => {
                              setCatalogLoading(true);
                              setCatalogError("");
                              setRemoteError("");
                              setCatalogRevision((value) => value + 1);
                            }}
                          >
                            Повторить загрузку категорий
                          </button>
                        </p>
                      )}
                      <CategoryPicker
                        categories={categories}
                        value={draft.categoryId}
                        onChange={(categoryId) => {
                          if (categoryId === draft.categoryId) return;
                          setSchema([]);
                          setSchemaCategoryId(undefined);
                          setSchemaError("");
                          editDraft({ categoryId });
                        }}
                      />
                    </div>
                    <label className="wide">
                      {plant ? "О растении" : "Описание"}
                      <AutoTextarea
                        rows={5}
                        value={content.description}
                        onChange={(event) => changeContent({ description: event.target.value })}
                      />
                    </label>
                    {plant && (
                      <label>
                        Латинское название
                        <input
                          value={content.latinName}
                          onChange={(event) => changeContent({ latinName: event.target.value })}
                        />
                      </label>
                    )}
                  </div>
                  <section className="editor-saby-panel" aria-labelledby="editor-saby-title">
                    <h3 id="editor-saby-title">СБИС</h3>
                    {product && !remoteLoaded ? (
                      <div className="editor-saby-fields" role="status" aria-busy={loading}>
                        <p className="editor-secondary">
                          {loading
                            ? "Загружаем данные связи СБИС…"
                            : "Данные связи СБИС пока не загружены."}
                        </p>
                      </div>
                    ) : (
                      <fieldset
                        className="editor-protected-fields"
                        disabled={!canManage}
                        aria-label="Связь с СБИС"
                      >
                        <SabyEditorFields
                          key={variant.id}
                          productId={productId}
                          variantId={variant.serverId}
                          onMatch={(code, category, folder) => {
                            const current = latest.current.variants || [];
                            const row = current.find((r) => r.id === variant.id);
                            if (
                              !row ||
                              row.sabyEditor.existingCode.trim().toUpperCase() !==
                                code.toUpperCase()
                            )
                              return;
                            const config = {
                              ...row.sabyEditor,
                              ...(category?.id && { category }),
                              ...(folder?.id && { folder }),
                            };
                            if (JSON.stringify(config) !== JSON.stringify(row.sabyEditor))
                              update({
                                variants: current.map((r) =>
                                  r.id === row.id ? { ...r, sabyEditor: config } : r,
                                ),
                              });
                          }}
                          value={sabyEditor}
                          onChange={changeSaby}
                          linked={
                            sabyLinks[String(variant.serverId)] ||
                            (variant.sabyId ? { id: variant.sabyId, code: "" } : undefined)
                          }
                          barcode={channelBarcodes[String(variant.serverId)]}
                        />
                        {canManage &&
                          productId &&
                          variant.serverId &&
                          !variant.removePending &&
                          sabyLinks[String(variant.serverId)]?.code &&
                          (!sabyEditor.existingCode ||
                            sabyEditor.existingCode.trim().toUpperCase() ===
                              sabyLinks[String(variant.serverId)].code.toUpperCase()) && (
                            <SabyEditorPrice
                              key={variant.serverId}
                              productId={productId}
                              variantId={variant.serverId}
                              code={sabyLinks[String(variant.serverId)].code}
                              sitePriceMinor={Math.round(Number(variant.price) * 100)}
                            />
                          )}
                      </fieldset>
                    )}
                  </section>
                </div>
              </section>
              <section className="editor-section">
                <h2>Цены</h2>
                <fieldset
                  className="editor-protected-fields editor-fields"
                  disabled={!remoteLoaded}
                >
                  <div className="wide editor-site-price">{priceField}</div>
                  <div className="wide editor-channel-prices">
                    {marketplacePriceField("ozon", "Цена Ozon, ₽")}
                    {marketplacePriceField("wb", "Цена Wildberries, ₽")}
                    <label>
                      Цена Flowwow, ₽
                      <NumericInput
                        readOnly
                        aria-label="Цена Flowwow, ₽"
                        title={
                          creatingFlowwowCard ? "При создании карточки" : "Расчёт по цене сайта"
                        }
                        value={flowwowQuote.price}
                        placeholder={flowwowQuote.placeholder}
                      />
                      {creatingFlowwowCard && (
                        <small className="editor-secondary">При создании карточки</small>
                      )}
                    </label>
                  </div>
                  <div
                    className="editor-marketplace-price-mode"
                    role="group"
                    aria-label="Режим цен маркетплейсов"
                  >
                    {(
                      [
                        ["auto", "Авто"],
                        ["manual", "Вручную"],
                      ] as const
                    ).map(([mode, label]) => (
                      <button
                        type="button"
                        key={mode}
                        disabled={!canManage}
                        aria-pressed={(variant.marketplacePriceMode || "auto") === mode}
                        onClick={() =>
                          changeVariant({
                            marketplacePriceMode: mode,
                            ...(variant.marketplacePriceMode !== mode && {
                              manualWBPriceEdited: false,
                            }),
                          })
                        }
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                  {!manualMarketplacePrices && (
                    <fieldset className="editor-price-sync-channels" disabled={!canManage}>
                      <legend>Автоматически обновлять цену</legend>
                      {(
                        [
                          ["ozon", "Ozon"],
                          ["wb", "Wildberries"],
                          ["flowwow", "Flowwow"],
                        ] as const
                      ).map(([channel, label]) => (
                        <label key={channel}>
                          <input
                            type="checkbox"
                            checked={!variant.priceSyncExcluded?.includes(channel)}
                            onChange={({ target }) =>
                              changeVariant({
                                priceSyncExcluded: target.checked
                                  ? (variant.priceSyncExcluded || []).filter((c) => c !== channel)
                                  : [...(variant.priceSyncExcluded || []), channel],
                              })
                            }
                          />
                          {label}
                        </label>
                      ))}
                    </fieldset>
                  )}
                  {Object.entries(priceChecksByVariant[String(variant.serverId)] || {}).map(
                    ([channel, check]) => (
                      <p className="editor-secondary" key={channel}>
                        {{ wb: "Wildberries", ozon: "Ozon", flowwow: "Flowwow" }[channel] ||
                          channel}{" "}
                        · По расчёту{" "}
                        {check.targetMinor
                          ? (check.targetMinor / 100).toLocaleString("ru-RU") + " ₽"
                          : "—"}{" "}
                        · Цена продавца{" "}
                        {check.sellerMinor === undefined
                          ? "—"
                          : (check.sellerMinor / 100).toLocaleString("ru-RU") + " ₽"}{" "}
                        ·{" "}
                        {check.status === "matches"
                          ? "Цена подтверждена"
                          : check.status === "queued"
                            ? "Ожидает подтверждения площадки"
                            : "Требует проверки"}
                      </p>
                    ),
                  )}
                  {Object.entries(priceCheckMessages[String(variant.serverId)] || {}).map(
                    ([channel, message]) => (
                      <p className="editor-secondary" key={channel}>
                        {channel.toUpperCase()} · {message}
                      </p>
                    ),
                  )}
                  <div className="editor-marketplace-pricing-status" role="status">
                    {variant.removePending ? (
                      "Вариант будет удалён или архивирован после сохранения"
                    ) : variant.archived ? (
                      "Вариант в архиве"
                    ) : manualMarketplacePrices ? (
                      "Цены заданы вручную"
                    ) : marketplacePricing.result ? (
                      <>
                        {marketplacePricing.result.notes.map((note) => (
                          <p key={note}>{note}</p>
                        ))}
                        {marketplacePricing.result.error && (
                          <p>{marketplacePricing.result.error}</p>
                        )}
                        {(marketplacePricing.result.error ||
                          !marketplacePricing.result.wb ||
                          !marketplacePricing.result.ozon) && (
                          <button
                            className="admin-action"
                            type="button"
                            onClick={marketplacePricing.retry}
                          >
                            Повторить расчёт
                          </button>
                        )}
                      </>
                    ) : (
                      "Рассчитываем цены WB и Ozon…"
                    )}
                  </div>
                </fieldset>
              </section>
              <details className="editor-variant-settings">
                <summary>Настройки варианта</summary>
                <fieldset
                  className="editor-protected-fields editor-fields"
                  disabled={!remoteLoaded}
                >
                  {!plant && (
                    <label>
                      Название варианта
                      <input
                        value={variant.label}
                        onChange={(event) => changeVariant({ label: event.target.value })}
                        placeholder="Например, пакет 5 л"
                      />
                    </label>
                  )}
                  <label>
                    Оптовый минимум, шт.
                    <NumericInput
                      disabled={!canManage}
                      min="1"
                      step="1"
                      value={variant.wholesaleMinQty}
                      onChange={(event) => changeVariant({ wholesaleMinQty: event.target.value })}
                    />
                  </label>
                </fieldset>
              </details>
              <section className="editor-section">
                <h2>Габариты упаковки</h2>
                {!remoteLoaded ? (
                  <p role="status">Загружаем данные размера…</p>
                ) : packagingSchema.length ? (
                  <ProductPackagingEditor
                    schema={packagingSchema}
                    values={variant.attributes}
                    onChange={changeAttributes}
                  />
                ) : (
                  <p className="editor-secondary">Поля упаковки появятся после выбора категории.</p>
                )}
              </section>
              <section className="editor-section">
                <h2>{plant ? "Характеристики растения" : "Характеристики"}</h2>
                {!remoteLoaded ? (
                  <p role="status">Загружаем характеристики размера…</p>
                ) : !draft.categoryId ? (
                  <p className="editor-secondary">
                    Выберите категорию, чтобы появились характеристики товара.
                  </p>
                ) : schemaError ? (
                  <p role="alert" className="editor-alert">
                    {schemaError}{" "}
                    <button
                      type="button"
                      className="admin-action"
                      onClick={() => {
                        setSchemaCategoryId(undefined);
                        setSchemaError("");
                        setRemoteError("");
                        setSchemaRevision((value) => value + 1);
                      }}
                    >
                      Повторить загрузку характеристик
                    </button>
                  </p>
                ) : plant ? (
                  <PlantCharacteristicsEditor
                    schema={editorSchema}
                    values={Object.fromEntries(
                      editorSchema.map((field) => [
                        field.code,
                        field.scope === "variant"
                          ? variant.attributes[field.code]
                          : content.attributes[field.code],
                      ]),
                    )}
                    onChange={(code, value) =>
                      editorSchema.find((field) => field.code === code)?.scope === "variant"
                        ? changeAttributes(code, value)
                        : changeContent({ attributes: { ...content.attributes, [code]: value } })
                    }
                  />
                ) : (
                  <AttributeFields
                    schema={[...productSchema, ...variantSchema]}
                    values={{ ...content.attributes, ...variant.attributes }}
                    onChange={(code, value) =>
                      variantSchema.some((item) => item.code === code)
                        ? changeAttributes(code, value)
                        : changeContent({ attributes: { ...content.attributes, [code]: value } })
                    }
                  />
                )}
              </section>
              {plant && (
                <section className="editor-section">
                  <h2>Уход</h2>
                  <PlantCareEditor
                    passport={content.passport || {}}
                    onChange={(passport) => changeContent({ passport })}
                  />
                  <div className="editor-fields">
                    <CareFieldDisclosure title="На заметку" filled={Boolean(content.care.trim())}>
                      <AutoTextarea
                        aria-label="На заметку"
                        rows={6}
                        value={content.care}
                        onChange={(event) => changeContent({ care: event.target.value })}
                      />
                    </CareFieldDisclosure>
                    <CareFieldDisclosure
                      title="Важно перед началом"
                      filled={Boolean((content.warnings || "").replace(/[•●▪\s]/g, ""))}
                    >
                      <PlantWarningsEditor
                        value={content.warnings || ""}
                        onChange={(warnings) => changeContent({ warnings })}
                      />
                    </CareFieldDisclosure>
                  </div>
                </section>
              )}
              <section className="editor-section">
                <h2>Подборки</h2>
                <ProductCollectionsEditor
                  productId={productId}
                  membership={draft.collectionMemberships || {}}
                  onChange={(collectionMemberships) => editDraft({ collectionMemberships })}
                  revision={collectionsRevision}
                  disabled={saving}
                />
              </section>
            </>
          ) : tab === "faq" ? (
            <section className="editor-section">
              <h2>Вопросы и ответы</h2>
              {content.faq.map((item, i) => (
                <fieldset className="editor-faq" key={item.id}>
                  <legend>Вопрос {i + 1}</legend>
                  <label>
                    Вопрос
                    <input
                      value={item.question}
                      onChange={(event) =>
                        changeContent({
                          faq: content.faq.map((row) =>
                            row.id === item.id ? { ...row, question: event.target.value } : row,
                          ),
                        })
                      }
                    />
                  </label>
                  <label>
                    Ответ
                    <AutoTextarea
                      rows={3}
                      value={item.answer}
                      onChange={(event) =>
                        changeContent({
                          faq: content.faq.map((row) =>
                            row.id === item.id ? { ...row, answer: event.target.value } : row,
                          ),
                        })
                      }
                    />
                  </label>
                  <button
                    type="button"
                    aria-label={`Удалить вопрос ${i + 1}`}
                    title="Удалить вопрос"
                    onClick={() =>
                      changeContent({ faq: content.faq.filter((row) => row.id !== item.id) })
                    }
                  >
                    <svg
                      width="20"
                      height="20"
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2.5"
                      strokeLinecap="round"
                      aria-hidden="true"
                    >
                      <path d="m6 6 12 12M18 6 6 18" />
                    </svg>
                  </button>
                </fieldset>
              ))}
              <button
                type="button"
                className="admin-action"
                onClick={() =>
                  changeContent({
                    faq: [...content.faq, { id: crypto.randomUUID(), question: "", answer: "" }],
                  })
                }
              >
                Добавить вопрос
              </button>
            </section>
          ) : (
            <>
              {(publicationMode === "disabled" || publicationMode === "mock") && (
                <p className="editor-publication-mode" role="status">
                  {publicationMode === "mock"
                    ? "Локальная проверка API. Реальные товары на площадках не создаются."
                    : "Отправка на площадки отключена. Данные сохраняются для подготовки."}
                </p>
              )}
              {marketplaceCardBusy && (
                <p className="editor-secondary" role="status">
                  Загружаем данные карточек площадок…
                </p>
              )}
              {marketplaceCardError && (
                <div className="editor-secondary" role="alert">
                  {marketplaceCardError}{" "}
                  <button
                    type="button"
                    className="admin-action"
                    onClick={() => setMarketplaceCardRevision((value) => value + 1)}
                  >
                    Повторить загрузку
                  </button>
                </div>
              )}
              {!canManage && (
                <p className="editor-secondary">Цены и связи площадок изменяет владелец.</p>
              )}
              <fieldset
                className="editor-protected-fields"
                disabled={
                  !canManage || !remoteLoaded || planState !== "ready" || marketplaceCardBusy
                }
                aria-label="Настройки маркетплейсов"
              >
                <MarketplaceEditor
                  verifiedArticles={
                    verifiedCards?.key === cardReadKey ? verifiedCards.articles : {}
                  }
                  productId={productId || undefined}
                  variantId={variant.serverId}
                  linked={linkedMarketplaces}
                  candidates={articleCandidates[String(variant.serverId)]}
                  value={marketplace}
                  onArticleInput={(channel, article) => {
                    if (linkedMarketplaces[channel] === "!ambiguous")
                      editedConflictArticles.current.set(
                        `${productId}/${variant.serverId}/${channel}`,
                        article.trim(),
                      );
                  }}
                  onChange={changeMarketplace}
                  onCardResolved={(channel, remote) => {
                    const current = latest.current;
                    const rows = current.variants || [];
                    const row = rows.find((item) => item.id === variant.id);
                    if (!row) return;
                    const value = row.marketplace;
                    const replacement = replaceMarketplaceCard(value, channel, remote);
                    if (replacement === value) return;
                    update({
                      variants: rows.map((item) =>
                        item.id === row.id
                          ? { ...item, marketplace: replacement, marketplaceInitialized: true }
                          : item,
                      ),
                    });
                  }}
                  name={content.name}
                  description={content.description}
                  flowwow={
                    <ProductFlowwow
                      key={variant.id}
                      productId={productId || undefined}
                      variantId={variant.serverId}
                      siteName={content.name}
                      siteDescription={content.description}
                      value={variant.flowwow || blankFlowwow()}
                      linked={linkedMarketplaces.flowwow}
                      stock={
                        serverVariants.current.find((row) => row.id === variant.serverId)?.stock ??
                        0
                      }
                      onChange={(flowwow) => changeVariant({ flowwow })}
                    />
                  }
                />
              </fieldset>
              {channelStatuses
                .filter(
                  (status) =>
                    status.variantId === variant.serverId &&
                    !(
                      status.channel === "wb" &&
                      verifiedCards?.key === cardReadKey &&
                      verifiedCards.recoveredWB &&
                      status.message === "связанная карточка не найдена на площадке"
                    ),
                )
                .map((status) => (
                  <p className="editor-secondary" role="status" key={status.channel}>
                    {status.channel === "wb"
                      ? "Wildberries"
                      : status.channel === "ozon"
                        ? "Ozon"
                        : status.channel === "flowwow"
                          ? "Flowwow"
                          : "СБИС"}
                    : {status.message}
                    {status.channel === "saby"
                      ? status.externalIds?.offerId && <> · Код {status.externalIds.offerId}</>
                      : status.externalIds?.productId && <> · ID {status.externalIds.productId}</>}
                    {canManage &&
                      publicationMode === "live" &&
                      ((status.canRetryRead &&
                        (status.channel === "flowwow" || status.channel === "wb")) ||
                        (status.channel === "saby" &&
                          status.status === "needs_attention" &&
                          status.externalIds?.productId &&
                          status.externalIds.productId ===
                            sabyLinks[String(status.variantId)]?.id) ||
                        (status.channel === "wb" &&
                          status.status === "failed" &&
                          linkedMarketplaces.wb &&
                          status.externalIds?.productId === linkedMarketplaces.wb) ||
                        (status.channel === "ozon" &&
                          (status.status === "failed" || status.status === "needs_attention") &&
                          linkedMarketplaces.ozon &&
                          (status.externalIds?.offerId === linkedMarketplaces.ozon ||
                            (!status.externalIds?.offerId &&
                              status.message === "для ozon допустимо максимум 15 фото")))) && (
                        <>
                          {" "}
                          <button
                            type="button"
                            className="admin-action"
                            disabled={retryingPublication || saving}
                            onClick={() => void retryPublication(status.variantId, status.channel)}
                          >
                            {status.channel === "saby"
                              ? "Повторить обмен с СБИС"
                              : "Повторить проверку"}
                          </button>
                        </>
                      )}
                    {canManage &&
                      publicationMode === "live" &&
                      status.channel === "flowwow" &&
                      status.canRestorePhotoOrder && (
                        <>
                          {" "}
                          <button
                            type="button"
                            className="admin-action"
                            disabled={saving || retryingPublication}
                            onClick={() =>
                              void retryPublication(
                                status.variantId,
                                "flowwow",
                                "restore-photo-order",
                              )
                            }
                          >
                            Восстановить порядок фото Flowwow
                          </button>
                        </>
                      )}
                    {publicationRetryError?.channel === status.channel &&
                      publicationRetryError.variantId === status.variantId && (
                        <span role="alert"> {publicationRetryError.message}</span>
                      )}
                  </p>
                ))}
            </>
          )}
        </div>
      </div>
      <footer className="editor-save-actions">
        {!metadataReady && !categoryLoadMessage && !schemaError && draft.categoryId && (
          <span className="editor-secondary" role="status">
            Готовим поля выбранной категории…
          </span>
        )}
        {canManage && !product && (
          <div className="editor-destinations" role="group" aria-label="Где создать товар">
            <label>
              <input type="checkbox" checked disabled />
              Сайт
            </label>
            <label>
              <input type="checkbox" checked disabled />
              СБИС
            </label>
          </div>
        )}
        <button
          type="button"
          className="admin-primary"
          disabled={saveDisabled}
          onClick={() => {
            if (product && canManage && planState === "failed") {
              retrySaveAfterPlan.current = true;
              setPlanState("loading");
              setRemoteError("");
              setCollectionsRevision((v) => v + 1);
              return;
            }
            submitEditor();
          }}
        >
          {saving ? "Сохраняем…" : product ? "Сохранить" : "Создать товар"}
        </button>
      </footer>
    </EditorSaveLock>
  );
}
