import { EditorDraftRecovery } from "./EditorDraftRecovery";
import { ProductFlowwow } from "./ProductFlowwow";
import { blankFlowwow, type FlowwowChannel, type FlowwowField } from "./flowwowTypes";
import {
  mergeMarketplaceCards,
  replaceMarketplaceCard,
  type RemoteMarketplaceCard,
} from "./marketplaceAutofill";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { api, money } from "./adminShared";
import {
  readRetailMarketplacePrices,
  useProductMarketplacePricing,
} from "./useProductMarketplacePricing";
import { EditorPricePublications } from "./EditorPricePublications";
import {
  automaticFlowwowPrice,
  positivePriceMinor,
  priceChannels,
  type MarketplacePriceSelection,
  type PriceConfirmationLine,
} from "./marketplacePriceConfirmation";
import { MarketplacePriceConfirm } from "./MarketplacePriceConfirm";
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
  variantGallery,
  variantMediaToPersist,
  commonCover,
} from "./galleryOrder";
import { MarketplaceEditor } from "./MarketplaceEditor";
import { attributeRole } from "./marketplaceAttributes";
import { SabyEditorFields } from "./SabyEditorFields";
import { mergeSabyEditor } from "./sabyEditorHydration";
import {
  marketplaceOf,
  sabyOf,
  marketplaceMissing,
  blankCategory,
  type MarketplaceCommon,
  type OzonAttribute,
  type SabyEditorConfig,
  type SabyEditorField,
  type SabyReadLink,
} from "./catalogEditorChannels";
import type { Category, CategoryAttribute, EditorSyncSummary, Product } from "./adminTypes";
import type { AdminVariant } from "./AdminPim";
import type { ProductMedia } from "./adminTypes";
import {
  draftStorageKey,
  loadProductDraft,
  saveProductDraft,
  emptyProductDraft,
  saveDraftMedia,
  readDraftMedia,
  deleteDraftMedia,
  type ProductCreationDraft,
  type DraftVariant,
  type DraftMedia,
} from "./productCreationDraft";
import { productToDraft, variantToDraft, seedVariant, attributeDelta } from "./productEditorModel";
import "./styles/product-creation.css";

const packageFields = [
  "package_length_cm",
  "package_width_cm",
  "package_height_cm",
  "package_winter_length_cm",
  "package_winter_width_cm",
  "package_winter_height_cm",
  "package_weight_grams",
];

function editorVariantName(row: DraftVariant, section: string | undefined, index: number) {
  return (
    categoryVariantName(row, section) ||
    row.label.trim() ||
    (index ? `Вариант ${index + 1}` : "Основной")
  );
}

// Native controls inherit disabled; inert also covers custom focus, pointer and
// drag controls. Saving may update the draft internally without admitting edits.
function EditorSaveLock({
  saving,
  blocked,
  checkingPrices,
  overlay,
  children,
}: {
  saving: boolean;
  blocked: boolean;
  checkingPrices: boolean;
  overlay?: ReactNode;
  children: ReactNode;
}) {
  return (
    <>
      {(saving || checkingPrices) && (
        <span className="editor-save-announcement" role="status">
          {checkingPrices ? "Рассчитываем цены…" : "Сохраняем товар…"}
        </span>
      )}
      <fieldset
        className="product-creation-page editor-page"
        aria-label="Редактор товара"
        aria-busy={saving || checkingPrices}
        disabled={saving || checkingPrices}
        inert={saving || checkingPrices}
        data-refresh-blocked={blocked ? "true" : undefined}
      >
        {children}
      </fieldset>
      {overlay}
    </>
  );
}

function sharedPhotoToDraft(photo: ProductMedia): DraftMedia {
  return {
    id: `server-${photo.id}`,
    name: "Фото товара",
    type: "image/jpeg",
    source: photo.url,
    serverId: photo.id,
  };
}

export function ProductCreationPage({
  onClose,
  accountId,
  product,
  onSaved,
  canManage,
}: {
  onClose: () => void;
  product?: Product;
  accountId: number;
  onSaved: (product: Product, message: string, sync?: EditorSyncSummary) => void;
  canManage: boolean;
}) {
  const productId = product?.id;
  const legacyKey = product ? `ficusin:product-edit-draft:v1:${product.id}` : draftStorageKey;
  const storageKey = accountId ? legacyKey + ":account:" + accountId : legacyKey;
  const [initial] = useState(() =>
    loadProductDraft(storageKey, product ? productToDraft(product) : emptyProductDraft()),
  );
  const [legacyAvailable, setLegacyAvailable] = useState(() => {
    try {
      return storageKey !== legacyKey && localStorage.getItem(legacyKey) !== null;
    } catch {
      return false;
    }
  });
  const [draft, setDraft] = useState<ProductCreationDraft>(() => {
    const recovered = initial.draft;
    return {
      ...recovered,
      passport: { ...product?.passport, ...recovered.passport },
      variants: recovered.variants?.length ? recovered.variants : [seedVariant(recovered)],
    };
  });
  const [tab, setTab] = useState<"product" | "channels" | "faq">(() =>
    !product || new URLSearchParams(location.search).get("editor") === "media"
      ? "product"
      : new URLSearchParams(location.search).get("editor") === "faq" ||
          initial.draft.editorTab === "faq"
        ? "faq"
        : new URLSearchParams(location.search).get("editor") === "channels" ||
            initial.draft.editorTab === "channels" ||
            ["ozon", "wb", "flowwow", "saby", "relationships"].includes(
              new URLSearchParams(location.search).get("step") ||
                new URLSearchParams(location.search).get("tab") ||
                "",
            )
          ? "channels"
          : "product",
  );
  const [saveError, setSaveError] = useState(initial.error);
  const [migrationBlocked, setMigrationBlocked] = useState(Boolean(initial.blocked));
  const writeBlocked = useRef(Boolean(initial.blocked));
  const [categories, setCategories] = useState<Category[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(true);
  const [catalogRevision, setCatalogRevision] = useState(0);
  const [schemaCategoryId, setSchemaCategoryId] = useState<number>();
  const [schemaRevision, setSchemaRevision] = useState(0);
  const [schema, setSchema] = useState<CategoryAttribute[]>([]);
  const [catalogError, setCatalogError] = useState("");
  const [schemaError, setSchemaError] = useState("");
  const [remoteError, setRemoteError] = useState("");
  const [staleDraftNotice, setStaleDraftNotice] = useState("");
  const [ozonPhotoCounts, setOzonPhotoCounts] = useState<Record<number, number>>({});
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
  const [channelStatuses, setChannelStatuses] = useState<
    Array<{
      variantId: number;
      channel: string;
      status: string;
      message: string;
      externalIds?: { productId: string; offerId?: string };
    }>
  >([]);
  const [channelLinks, setChannelLinks] = useState<
    Record<string, Partial<Record<"wb" | "ozon" | "flowwow", string>>>
  >({});
  const [sabyLinks, setSabyLinks] = useState<Record<string, SabyReadLink>>({});
  const [marketplaceCardError, setMarketplaceCardError] = useState("");
  const [marketplaceCardBusy, setMarketplaceCardBusy] = useState(false);
  const [marketplaceCardRevision, setMarketplaceCardRevision] = useState(0);
  const loadedMarketplaceCards = useRef(new Set<string>());
  const unpricedWBLinks = useRef(new Map<number, string>());
  const [publicationMode, setPublicationMode] = useState("disabled");
  const planLoaded = useRef(false);
  const [saving, setSaving] = useState(false);
  const [confirmPrices, setConfirmPrices] = useState<PriceConfirmationLine[] | null>(null);
  const [priceError, setPriceError] = useState("");
  const [checkingPrices, setCheckingPrices] = useState(false);
  const [requiredSchemas, setRequiredSchemas] = useState<Record<string, string[] | "error">>({});
  const [schemaRetry, setSchemaRetry] = useState(0);
  const savedPrices = useRef(
    new Map<number, { wb?: string; ozon?: string; flowwow?: number; mode?: "auto" | "manual" }>(),
  );
  const [mediaBusy, setMediaBusy] = useState(false);
  const [mediaError, setMediaError] = useState("");
  const latest = useRef(draft);
  const original = useRef(product);
  const syncSave = useRef<{
    id: string;
    galleryChanged: boolean;
    measurementChanges: Record<number, string[]>;
  } | null>(null);
  const serverVariants = useRef<AdminVariant[]>([]);
  const serverMedia = useRef<ProductMedia[]>([]);
  const serverVariantMedia = useRef(new Map<number, ProductMedia[]>());
  const refreshGalleryOnSave = useRef(false);
  const discardStaleDraft = useCallback(
    (fresh: Product) => {
      const current = latest.current;
      original.current = fresh;
      const revision = fresh.editorSaveId ?? "";
      if (current.baseSaveId === undefined && !initial.stored) {
        const serverDraft = productToDraft(fresh);
        const siteFields = [
          "name",
          "description",
          "latinName",
          "categoryId",
          "price",
          "attributes",
          "care",
          "warnings",
          "passport",
          "faq",
        ] as const;
        const untouched = siteFields.filter(
          (key) => JSON.stringify(current[key]) === JSON.stringify(initial.draft[key]),
        );
        const initialPlaceholder = initial.draft.variants?.find((row) => row.id === "first");
        const next = {
          ...current,
          ...Object.fromEntries(untouched.map((key) => [key, serverDraft[key]])),
          variants: current.variants?.map((row) =>
            row.id === "first" && row.price === initialPlaceholder?.price
              ? { ...row, price: serverDraft.price }
              : row,
          ),
          baseSaveId: revision,
        };
        latest.current = next;
        setDraft(next);
        return false;
      }
      const savedAfterDraft =
        initial.draft.updatedAt &&
        fresh.editorSavedAt &&
        Date.parse(fresh.editorSavedAt) > Date.parse(initial.draft.updatedAt);
      const stale =
        current.baseSaveId !== undefined
          ? current.baseSaveId !== revision
          : Boolean(savedAfterDraft);
      if (!stale) return false;

      try {
        const key =
          storageKey + ":conflict:" + (current.updatedAt || current.baseSaveId || "initial");
        saveProductDraft(current, key);
      } catch {
        writeBlocked.current = true;
        setMigrationBlocked(true);
        setSaveError(
          "Не удалось создать копию черновика. Освободите место в браузере и откройте карточку повторно.",
        );
        return true;
      }
      const next = { ...productToDraft(fresh), baseSaveId: revision };
      latest.current = next;
      setDraft(next);
      setStaleDraftNotice("Карточку уже сохранили. Показана актуальная версия.");
      return true;
    },
    [storageKey, initial],
  );
  const update = useCallback(
    (patch: Partial<ProductCreationDraft>) => {
      if (writeBlocked.current) return false;
      const next = { ...latest.current, ...patch, updatedAt: new Date().toISOString() };
      latest.current = next;
      setDraft(next);
      try {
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
      if (event.key !== storageKey) return;
      if (!event.newValue) {
        if (productId) {
          setLoading(true);
          setRemoteLoaded(false);
          setRemoteRevision((value) => value + 1);
        }
        return;
      }
      const data = loadProductDraft(storageKey);
      if (data.error) {
        writeBlocked.current = true;
        setMigrationBlocked(true);
        setSaveError(data.error);
        return;
      }
      if (productId && latest.current.baseSaveId !== data.draft.baseSaveId) return;
      latest.current = data.draft;
      setDraft(data.draft);
    };
    window.addEventListener("storage", receive);
    return () => window.removeEventListener("storage", receive);
  }, [productId, storageKey]);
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
      api<{ product: Product }>(`/api/v1/admin/products/${productId}`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
      }),
      api<{ variants: AdminVariant[] }>(`/api/v1/admin/products/${productId}/variants`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
      }),
      api<{ media: ProductMedia[] }>(`/api/v1/admin/products/${productId}/media`, {
        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]),
      }),
    ])
      .then(async ([fresh, rows, media]) => {
        const mediaEntries: Array<[number, ProductMedia[]]> = [];
        for (let offset = 0; offset < (rows.variants || []).length; offset += 2) {
          if (!active) return;
          const chunk = await Promise.all(
            (rows.variants || []).slice(offset, offset + 2).map(async (row) => {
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
        if (!writeBlocked.current) discardStaleDraft(fresh.product);
        serverVariants.current = rows.variants || [];
        serverVariantMedia.current = new Map(mediaEntries);
        const ownedIds = new Set(mediaEntries.flatMap(([, items]) => items.map((item) => item.id)));
        serverMedia.current = (media.media || []).filter((item) => !ownedIds.has(item.id));
        const asDraft = (items: ProductMedia[]): DraftMedia[] =>
          [...items]
            .sort((a, b) => Number(b.primary) - Number(a.primary) || a.sortOrder - b.sortOrder)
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
              ? { variants: [...variants, ...newVariants], selectedVariantId: variants[0].id }
              : {}),
            ...(serverMedia.current.length
              ? {
                  media: [
                    ...[...serverMedia.current]
                      .sort(
                        (a, b) =>
                          Number(b.primary) - Number(a.primary) || a.sortOrder - b.sortOrder,
                      )
                      .map(sharedPhotoToDraft),
                    ...localMedia,
                  ],
                }
              : {}),
          });
        }
        update({
          baseSaveId: fresh.product.editorSaveId ?? "",
          media: latest.current.media.filter(
            (item) =>
              item.id === latest.current.cover?.id ||
              !item.serverId ||
              !ownedIds.has(item.serverId),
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
  }, [productId, initial.draft.updatedAt, update, remoteRevision, discardStaleDraft]);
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
          externalIds?: { productId: string; offerId?: string };
        }>;
        links: Record<string, Partial<Record<"wb" | "ozon" | "flowwow", string>>>;
        sabyLinks?: Record<string, SabyReadLink>;
        publicationMode: string;
        barcodes: Record<string, string>;
      }>(`/api/v1/admin/products/${productId}/editor-plan`)
        .then((data) => {
          if (!active) return;
          setChannelLinks(data.links || {});
          planLoaded.current = true;
          setSabyLinks(data.sabyLinks || {});
          setPublicationMode(data.publicationMode || "disabled");
          setChannelStatuses(data.publications || []);
          const current = latest.current;
          const hydrated = current.variants?.map((row) => {
            const saved = data.config?.variants?.find((v) => v.variantId === row.serverId);
            if (row.serverId)
              savedPrices.current.set(row.serverId, {
                wb: saved?.wbPrice,
                ozon: saved?.ozonPrice,
                flowwow: saved?.flowwow?.priceMinor,
                mode: saved?.priceMode,
              });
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
              marketplace: row.marketplaceInitialized
                ? row.marketplace
                : saved?.marketplace || row.marketplace,
              marketplaceInitialized: row.marketplaceInitialized || Boolean(saved?.marketplace),
              flowwow: row.flowwow || (saved?.flowwow && { ...saved.flowwow, enabled: false }),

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
        .catch(() => {});
    void read();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [productId, update, remoteLoaded, collectionsRevision]);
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
  const variants = (draft.variants?.length ? draft.variants : [seedVariant(draft)]).map(
    (item, index) => ({
      ...item,
      label: editorVariantName(item, categorySection, index),
    }),
  );
  const variant = variants.find((item) => item.id === draft.selectedVariantId) || variants[0];
  const marketplaceLinks = channelLinks[String(variant.serverId)];
  const marketplaceWBLink = marketplaceLinks?.wb;
  const marketplaceLinkKey = JSON.stringify(marketplaceLinks || {});
  useEffect(() => {
    const variantId = variant.serverId;
    if (!variantId || !productId || !remoteLoaded || marketplaceLinkKey === "{}") {
      const reset = setTimeout(() => {
        setMarketplaceCardBusy(false);
        setMarketplaceCardError("");
      }, 0);
      return () => clearTimeout(reset);
    }
    const key = `articles-v2:${variantId}:${marketplaceLinkKey}:${marketplaceCardRevision}`;
    if (loadedMarketplaceCards.current.has(key)) {
      const reset = setTimeout(() => {
        setMarketplaceCardBusy(false);
        setMarketplaceCardError("");
      }, 0);
      return () => clearTimeout(reset);
    }
    let active = true;
    const timer = setTimeout(() => {
      setMarketplaceCardBusy(true);
      setMarketplaceCardError("");
      api<{
        cards: Partial<Record<"wb" | "ozon", RemoteMarketplaceCard>>;
        errors: Record<string, string>;
      }>(`/api/v1/admin/products/${productId}/marketplace-cards?variantId=${variantId}`)
        .then((data) => {
          if (!active) return;
          const current = latest.current;
          const rows = current.variants || [];
          const row = rows.find((item) => item.serverId === variantId);
          if (!row) return;
          const images = data.cards.ozon?.card.images;
          if (Array.isArray(images))
            setOzonPhotoCounts((counts) => ({ ...counts, [variantId]: images.length }));
          const wb = data.cards.wb;
          if (wb && wb.externalIds.productId === marketplaceWBLink) {
            if (wb.wbPriceMissing) unpricedWBLinks.current.set(variantId, wb.externalIds.productId);
            else unpricedWBLinks.current.delete(variantId);
          }
          const value = row.marketplace;
          const merged = mergeMarketplaceCards(value, data.cards, {
            name: current.name,
            description: current.description,
            originalName: original.current?.name,
            originalDescription: original.current?.description,
            sku: row.sku,
          });
          if (JSON.stringify(merged) !== JSON.stringify(value))
            update({
              variants: rows.map((item) =>
                item.serverId === variantId
                  ? { ...item, marketplace: merged, marketplaceInitialized: true }
                  : item,
              ),
            });
          if (Object.keys(data.errors).length === 0) loadedMarketplaceCards.current.add(key);
          setMarketplaceCardError(
            Object.entries(data.errors)
              .map(([channel, error]) => `${channel === "wb" ? "Wildberries" : "Ozon"}: ${error}`)
              .join(". "),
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
    marketplaceWBLink,
    marketplaceCardRevision,
    update,
  ]);
  const manualMarketplacePrices = variant.marketplacePriceMode === "manual";
  const pricingKey = JSON.stringify({
    id: variant.id,
    price: variant.price,
    attributes: Object.fromEntries(
      [
        "package_length_cm",
        "package_width_cm",
        "package_height_cm",
        "package_winter_length_cm",
        "package_winter_width_cm",
        "package_winter_height_cm",
      ].map((code) => [code, variant.attributes[code] ?? null]),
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
    !manualMarketplacePrices && !variant.removePending && !variant.archived,
    applyCalculatedPrices,
  );
  const changeVariant = (patch: Partial<DraftVariant>) =>
    update({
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
  const ozonPhotos =
    variant.serverId && !variant.marketplace?.ozon.replaceLink
      ? ozonPhotoCounts[variant.serverId]
      : undefined;
  const savedPhotoURLs = new Set(
    [...serverMedia.current, ...(serverVariantMedia.current.get(variant.serverId ?? 0) || [])].map(
      (photo) => photo.url,
    ),
  );
  const draftPhotoURLs = new Set(
    [...draft.media, ...variantMediaToPersist(draft, variant.id)]
      .filter((photo) => photo.type.startsWith("image/"))
      .map((photo) => photo.source || photo.id),
  );
  const ozonPhotoEstimate =
    ozonPhotos === undefined
      ? undefined
      : ozonPhotos + [...draftPhotoURLs].filter((photo) => !savedPhotoURLs.has(photo)).length;

  const changeGallery = (media: DraftMedia[]) =>
    update(replaceVariantGallery(latest.current, variant.id, media));
  const heading = useRef<HTMLElement>(null);
  const selectTab = (value: "product" | "channels" | "faq") => {
    setTab(value);
    update({ editorTab: value });
    const url = new URL(location.href);
    url.searchParams.set("editor", value);
    url.searchParams.delete("step");
    history.replaceState(null, "", url.pathname + url.search);
    requestAnimationFrame(() => heading.current?.scrollIntoView({ block: "start" }));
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
        update(appendGalleryMedia(latest.current, variant.id, photo));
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
    const saved = update(replaceVariantGallery(latest.current, variant.id, media));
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
      label: `Вариант ${variants.length + 1}`,
      attributes: {},
      media: [],
      mediaInitialized: true,
      mediaCustomized: true,
      price: variant.price,
      active: false,
      ozon: emptyProductDraft().ozon,
      wb: emptyProductDraft().wb,
    };
    update({ variants: [...variants, next], selectedVariantId: next.id });
  };
  const apply = async (created?: Product, prices: MarketplacePriceSelection[] = []) => {
    const targetProduct = created || product;
    const section = submissionSection();
    if (!section) return;
    const plant = section === "plants";
    const variants = (latest.current.variants || []).map((row, index) => ({
      ...row,
      label: editorVariantName(row, section, index),
    }));
    const variant =
      variants.find((row) => row.id === latest.current.selectedVariantId) || variants[0];
    if (!targetProduct || saving || loading || !remoteLoaded || mediaBusy) return;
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
    if (!draft.name.trim() || !draft.categoryId) {
      setRemoteError("Укажите название и категорию товара.");
      return;
    }
    if (draft.faq.some((item) => !item.question.trim() || !item.answer.trim())) {
      setRemoteError("Заполните вопрос и ответ в каждой строке FAQ.");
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
    let saveStep = "Сохранение товара на сайте";
    const save = syncSave.current ?? {
      id: crypto.randomUUID(),
      galleryChanged: false,
      measurementChanges: {},
    };
    syncSave.current = save;
    const siteSave = (action: "begin" | "finish" | "release", baseSaveId?: string) =>
      api(`/api/v1/admin/products/${targetProduct.id}/editor-save`, {
        method: "PUT",
        body: JSON.stringify({ saveId: save.id, action, baseSaveId }),
        signal: AbortSignal.timeout(action === "release" ? 3000 : 10000),
      });
    // Stop sending site edits before the server-side save lease can expire.
    const saveSignal = AbortSignal.timeout(9 * 60_000);
    const saveRequest = <T,>(path: string, options?: RequestInit) =>
      api<T>(path, { ...options, signal: saveSignal });
    let acquired = false;
    try {
      if (productId) {
        try {
          await siteSave("begin", latest.current.baseSaveId ?? "");
          acquired = true;
        } catch (error) {
          const { product: fresh } = await api<{ product: Product }>(
            `/api/v1/admin/products/${productId}`,
            { signal: AbortSignal.timeout(10000) },
          );
          if (!discardStaleDraft(fresh)) throw error;
          syncSave.current = null;
          setConfirmPrices(null);
          setRemoteLoaded(false);
          setLoading(true);
          setRemoteRevision((value) => value + 1);
          return;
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
      const productPath = `/api/v1/admin/products/${targetProduct.id}`;
      const readVariants = () =>
        saveRequest<{ variants: AdminVariant[] }>(`${productPath}/variants`);
      const promotedIds = new Set<number>();
      if (removed.length) {
        serverVariants.current = (await readVariants()).variants;
        for (const item of removed) {
          if (
            item.removalCoverId &&
            !serverVariants.current.some((row) => row.id === item.serverId)
          )
            promotedIds.add(item.removalCoverId);
        }
      }
      const edits = [];
      for (const item of variants) {
        if (item.removePending) continue;
        const old = serverVariants.current.find((row) => row.id === item.serverId);
        if (!old) {
          if (item.serverId)
            throw new Error("Список вариантов изменился. Откройте карточку заново.");
          if (!canManage) throw new Error("Создание вариантов доступно владельцу.");
          edits.push({
            id: -(edits.length + 1),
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
        if (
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
                label: item.label,
                priceMinor: Math.round(Number(item.price) * 100),
                wholesaleMinQty: Number(item.wholesaleMinQty),
                active: item.active,
                archived: item.archived,
                attributes,
                externalIds: old.externalIds,
              }
            : { id: item.serverId, label: item.label, attributes },
        );
      }
      for (const edit of edits) {
        const { id, attributes } = edit;
        if (!id || id < 0 || !attributes) continue;
        const changed = ["height_cm", "pot_diameter_cm"].filter((code) => code in attributes);
        if (changed.length) {
          save.measurementChanges[id] = [
            ...new Set([...(save.measurementChanges[id] || []), ...changed]),
          ];
        }
      }
      if (edits.length) body.variants = edits;
      if (Object.keys(body).length) {
        const result = await saveRequest<{ product: Product }>(
          `/api/v1/admin/products/${targetProduct.id}`,
          {
            method: "PATCH",
            body: JSON.stringify(body),
          },
        );
        original.current = result.product;
      }
      if (edits.length) {
        saveStep = "Проверка сохранённых вариантов";
        const rows = await saveRequest<{ variants: AdminVariant[] }>(
          `/api/v1/admin/products/${targetProduct.id}/variants`,
        );
        serverVariants.current = rows.variants || [];
        const selectedIndex = variants.findIndex((item) => item.id === variant.id);
        const nextVariants = serverVariants.current.map((row) => {
          const previous =
            variants.find((item) => item.serverId === row.id) ||
            variants.find((item) => !item.serverId && item.label === row.label);
          return {
            ...variantToDraft(row),
            ...(previous
              ? {
                  marketplacePriceMode: previous.marketplacePriceMode,
                  marketplace: previous.marketplace,
                  flowwow: previous.flowwow,
                  marketplaceInitialized: previous.marketplaceInitialized,

                  sabyEditor: previous.sabyEditor,
                  sabyEditorTouched: previous.sabyEditorTouched,
                  ozon: previous.ozon,
                  wb: previous.wb,
                  media: previous.media,
                  mediaInitialized: previous.mediaInitialized,
                  mediaCustomized: previous.mediaCustomized,
                  removePending: previous.removePending,
                  removalCoverId: previous.removalCoverId,
                }
              : {}),
          };
        });
        update({
          variants: nextVariants,
          selectedVariantId: nextVariants[selectedIndex]?.id || nextVariants[0]?.id,
        });
      }
      const mediaChanged = (items: DraftMedia[], known: ProductMedia[]) =>
        items.length !== known.length ||
        items.some((item, index) => known[index]?.id !== item.serverId) ||
        items.find((item) => item.type.startsWith("image/"))?.serverId !==
          known.find((photo) => photo.primary)?.id;
      saveStep = "Сохранение фотографий";
      if (refreshGalleryOnSave.current || promotedIds.size) {
        const productGallery = `/api/v1/admin/products/${targetProduct.id}/media`;
        const remainingVariants = serverVariants.current;
        const { media } = await saveRequest<{ media: ProductMedia[] }>(productGallery);
        const variantMedia = new Map<number, ProductMedia[]>();
        for (const row of remainingVariants) {
          const gallery = await saveRequest<{ media: ProductMedia[] }>(
            `/api/v1/admin/variants/${row.id}/media`,
          );
          variantMedia.set(row.id, gallery.media);
        }
        const variantMediaIds = new Set([...variantMedia.values()].flat().map((item) => item.id));
        serverMedia.current = media.filter((item) => !variantMediaIds.has(item.id));
        serverVariantMedia.current = variantMedia;
        const existingIds = new Set(latest.current.media.map((photo) => photo.serverId));
        const promoted = serverMedia.current.filter(
          (photo) => promotedIds.has(photo.id) && !existingIds.has(photo.id),
        );
        if (promoted.length)
          update({ media: [...latest.current.media, ...promoted.map(sharedPhotoToDraft)] });
      }
      if (
        save &&
        !save.galleryChanged &&
        (mediaChanged(latest.current.media, serverMedia.current) ||
          (latest.current.variants || []).some(
            (row) =>
              row.serverId &&
              row.mediaInitialized &&
              !row.archived &&
              !row.removePending &&
              mediaChanged(
                variantMediaToPersist(latest.current, row.id),
                serverVariantMedia.current.get(row.serverId) || [],
              ),
          ))
      ) {
        await saveRequest(`/api/v1/admin/products/${targetProduct.id}/editor-sync`, {
          method: "POST",
          body: JSON.stringify({ saveId: save.id, captureGallery: true }),
        });
        save.galleryChanged = true;
      }
      const finishGalleries: Array<() => Promise<void>> = [];
      refreshGalleryOnSave.current = true;
      const syncGallery = async (
        initialItems: DraftMedia[],
        known: ProductMedia[],
        path: string,
        persist: (items: DraftMedia[]) => void,
        remember: (items: ProductMedia[]) => void,
      ) => {
        let items = [...initialItems];
        const synced = [...known];
        const assigned = new Set(items.map((item) => item.serverId));
        for (const item of [...items]) {
          if (item.source) {
            if (known.some((row) => row.id === item.serverId)) continue;
            const existing = known.find((row) => row.url === item.source && !assigned.has(row.id));
            let saved = existing;
            if (!saved) {
              const available = [
                ...serverMedia.current,
                ...[...serverVariantMedia.current.values()].flat(),
              ];
              const source =
                available.find((row) => row.id === item.serverId) ||
                available.find((row) => row.url === item.source);
              if (!source)
                throw new Error(
                  `Фото «${item.name}» больше нет в галерее товара. Удалите его из черновика или загрузите заново. Остальные изменения сохранены в черновике.`,
                );
              const copied = await saveRequest<{ media: ProductMedia }>(`${path}/copy`, {
                method: "POST",
                body: JSON.stringify({ mediaId: source.id }),
              });
              saved = copied.media;
              synced.push(saved);
              remember([...synced]);
            }
            assigned.add(saved.id);
            const { id, url } = saved;
            items = items.map((photo) =>
              photo.id === item.id ? { ...photo, source: url, serverId: id } : photo,
            );
            persist(items);
            continue;
          }
          const blob = await readDraftMedia(item.id);
          if (!blob) throw new Error(`Не найден файл ${item.name}. Добавьте его ещё раз.`);
          if (!item.type.startsWith("image/"))
            throw new Error(
              "Текст и варианты сохранены. Видео осталось в черновике: его отправка пока недоступна.",
            );
          let uploadBlob = blob;
          if (!["image/jpeg", "image/png", "image/gif"].includes(blob.type)) {
            const bitmap = await createImageBitmap(blob);
            const canvas = document.createElement("canvas");
            canvas.width = bitmap.width;
            canvas.height = bitmap.height;
            const context = canvas.getContext("2d");
            if (!context) {
              bitmap.close();
              throw new Error("Не удалось подготовить фотографию.");
            }
            context.fillStyle = "#fff";
            context.fillRect(0, 0, canvas.width, canvas.height);
            context.drawImage(bitmap, 0, 0);
            bitmap.close();
            uploadBlob = await new Promise<Blob>((resolve, reject) =>
              canvas.toBlob(
                (result) =>
                  result
                    ? resolve(result)
                    : reject(new Error("Не удалось подготовить фотографию.")),
                "image/jpeg",
                0.92,
              ),
            );
          }
          const formData = new FormData();
          formData.append("file", uploadBlob, item.name);
          const uploaded = await saveRequest<{ media: ProductMedia }>(path, {
            method: "POST",
            body: formData,
          });
          synced.push(uploaded.media);
          remember([...synced]);
          items = items.map((photo) =>
            photo.id === item.id
              ? { ...photo, source: uploaded.media.url, serverId: uploaded.media.id }
              : photo,
          );
          persist(items);
        }
        // A later gallery may need to copy a row marked for removal here.
        finishGalleries.push(async () => {
          const wantedIds = new Set(items.map((item) => item.serverId).filter(Boolean));
          for (const removed of [...synced]) {
            if (wantedIds.has(removed.id)) continue;
            if (!canManage) throw new Error("Удаление сохранённых фотографий доступно владельцу.");
            await saveRequest(`${path}/${removed.id}`, { method: "DELETE" });
            synced.splice(
              synced.findIndex((item) => item.id === removed.id),
              1,
            );
            remember([...synced]);
          }
          if (mediaChanged(items, synced)) {
            const primaryId = items.find((item) => item.type.startsWith("image/"))?.serverId;
            await saveRequest(`${path}/order`, {
              method: "PUT",
              body: JSON.stringify({ mediaIds: items.map((item) => item.serverId), primaryId }),
            });
            remember(
              items.map((item, index) => ({
                ...synced.find((photo) => photo.id === item.serverId)!,
                sortOrder: index,
                primary: item.serverId === primaryId,
              })),
            );
          }
        });
      };
      await syncGallery(
        latest.current.media,
        serverMedia.current,
        `/api/v1/admin/products/${targetProduct.id}/media`,
        (media) => {
          const cover = commonCover(latest.current);
          update({
            media,
            cover: cover ? media.find((item) => item.id === cover.id) || cover : null,
          });
        },
        (media) => {
          serverMedia.current = media;
        },
      );
      for (const item of latest.current.variants || []) {
        const variantId = item.serverId;
        if (!variantId || !item.mediaInitialized || item.archived || item.removePending) continue;
        await syncGallery(
          variantMediaToPersist(latest.current, item.id),
          serverVariantMedia.current.get(variantId) || [],
          `/api/v1/admin/variants/${variantId}/media`,
          (media) =>
            update({
              variants: latest.current.variants?.map((row) =>
                row.id === item.id ? { ...row, media } : row,
              ),
            }),
          (media) => {
            serverVariantMedia.current.set(variantId, media);
          },
        );
      }
      for (const finish of finishGalleries) await finish();
      if (removed.length) {
        saveStep = "Удаление вариантов";
        const toRemove = removed.filter((item) =>
          serverVariants.current.some((row) => row.id === item.serverId && !row.archived),
        );
        if (toRemove.length) {
          const result = await saveRequest<{ product: Product }>(productPath, {
            method: "PATCH",
            body: JSON.stringify({
              variants: toRemove.map((item) => ({ id: item.serverId, remove: true })),
            }),
          });
          original.current = result.product;
        }
        if (toRemove.length) serverVariants.current = (await readVariants()).variants;
        const variantMediaIds = new Set(
          serverVariants.current.flatMap((row) =>
            (serverVariantMedia.current.get(row.id) || []).map((photo) => photo.id),
          ),
        );
        const { media } = await saveRequest<{ media: ProductMedia[] }>(`${productPath}/media`);
        serverMedia.current = media.filter((photo) => !variantMediaIds.has(photo.id));
        const draftMedia = new Map(latest.current.media.map((photo) => [photo.serverId, photo]));
        update({
          media: serverMedia.current.map(
            (photo) => draftMedia.get(photo.id) ?? sharedPhotoToDraft(photo),
          ),
          variants: latest.current.variants?.flatMap((item) => {
            if (!item.removePending) return [item];
            const row = serverVariants.current.find((entry) => entry.id === item.serverId);
            return row ? [{ ...item, archived: row.archived, removePending: !row.archived }] : [];
          }),
        });
      }
      refreshGalleryOnSave.current = false;
      const primary = commonCover(latest.current);
      if (original.current && primary?.source) {
        original.current = { ...original.current, image: primary.source };
      }
      saveStep = "Сохранение подборок";
      for (const [collectionId, included] of Object.entries(
        latest.current.collectionMemberships || {},
      )) {
        await saveRequest(
          `/api/v1/admin/products/${targetProduct.id}/collections/${collectionId}`,
          {
            method: "PUT",
            body: JSON.stringify({ included }),
          },
        );
      }
      const syncWarnings: string[] = [];
      const planVariants = (latest.current.variants || [])
        .filter((row) => row.serverId && !row.archived && !row.removePending)
        .map((row) => {
          const marketplace = marketplaceOf(row);
          const links = channelLinks[String(row.serverId)] || {};
          const sku =
            serverVariants.current.find((item) => item.id === row.serverId)?.sku || row.sku;
          for (const channel of ["ozon", "wb"] as const) {
            const destination = marketplace[channel];
            delete destination.lookupVerified;
            if (
              !links[channel] &&
              destination.enabled &&
              destination.mode === "create" &&
              !destination.article?.trim()
            )
              destination.article = sku;
          }
          return {
            variantId: row.serverId,
            priceMode: row.marketplacePriceMode || "auto",
            saby: sabyOf(row),
            marketplace,
            ozonPrice: row.ozon.price,
            wbPrice: row.wb.price,
            flowwow: {
              ...(row.flowwow || blankFlowwow()),
              lookupVerified: undefined,
              enabled:
                !links.flowwow && Boolean(row.flowwow?.enabled || row.flowwow?.mode === "link"),
              ...(row.marketplacePriceMode !== "manual" &&
                !links.flowwow && {
                  priceMinor: automaticFlowwowPrice(row.price) || undefined,
                }),
            },
          };
        });
      setCollectionsRevision((value) => value + 1);
      const archived = removed.filter((item) =>
        serverVariants.current.some((row) => row.id === item.serverId && row.archived),
      );
      const deleted = removed.filter(
        (item) => !serverVariants.current.some((row) => row.id === item.serverId),
      );
      if (removed.length !== archived.length + deleted.length)
        throw new Error(
          "Сервер не обработал удаление вариантов. Для этой функции нужен обновлённый локальный бэкенд.",
        );
      if (created) {
        saveProductDraft(
          { ...latest.current, remoteInitialized: true, editorTab: "product" },
          `ficusin:product-edit-draft:v1:${targetProduct.id}${accountId ? ":account:" + accountId : ""}`,
        );
        // The receipt remains recoverable until every creation step succeeds.
        // Afterwards the next new card needs its own draft and creation identity.
        localStorage.removeItem(storageKey);
      }
      let sync: EditorSyncSummary | undefined;
      if (save) {
        const receipt = save;
        sync = { productId: targetProduct.id, saveId: receipt.id, updating: true, errors: [] };
        const queue = () =>
          saveRequest(`/api/v1/admin/products/${targetProduct.id}/editor-sync`, {
            method: "POST",
            body: JSON.stringify({
              saveId: receipt.id,
              ...(acquired && { finishSiteSave: true }),
              ...(canManage &&
                (created ||
                  planLoaded.current ||
                  planVariants.some(
                    (row) =>
                      row.flowwow.enabled ||
                      row.marketplace.wb.enabled ||
                      row.marketplace.wb.mode === "link" ||
                      row.marketplace.ozon.enabled ||
                      row.marketplace.ozon.mode === "link",
                  )) && {
                  config: { variants: planVariants },
                }),
              galleryChanged: receipt.galleryChanged,
              measurementChanges: receipt.measurementChanges,
            }),
          });
        saveStep = "Подтверждение сохранения и регистрации обмена";
        try {
          await queue().catch((cause: unknown) => {
            if (cause instanceof TypeError) return queue();
            throw cause;
          });
        } catch (cause) {
          if (acquired) throw cause;
          sync = {
            ...sync,
            updating: false,
            errors: [
              { message: `Не удалось передать изменения площадкам. ${(cause as Error).message}` },
            ],
            registrationFailed: true,
          };
        }
        syncSave.current = null;
      }
      if (prices.length) {
        try {
          await saveRequest(`/api/v1/admin/products/${targetProduct.id}/editor-prices/confirm`, {
            method: "POST",
            body: JSON.stringify({ variants: prices }),
          });
          syncWarnings.push("Цены выбранных площадок поставлены в очередь.");
        } catch (cause) {
          const reason =
            cause instanceof TypeError
              ? "Сервер не подтвердил постановку в очередь. Откройте обмен и проверьте статус цен."
              : (cause as Error).message;
          syncWarnings.push(`Проверьте отправку цен. ${reason}`);
          if (sync)
            sync = {
              ...sync,
              errors: [...sync.errors, { message: `Цены площадок. ${reason}` }],
            };
        }
      }
      setConfirmPrices(null);
      const message = `Изменения товара сохранены.${deleted.length ? ` Удалено вариантов: ${deleted.length}.` : ""}${archived.length ? ` В архиве из-за связей: ${archived.map((item) => item.label || item.sku).join(", ")}.` : ""}${syncWarnings.length ? ` ${syncWarnings.join(" ")}` : ""}`;
      if (acquired) update({ baseSaveId: save.id });
      onSaved(original.current || targetProduct, message, sync);
    } catch (cause) {
      const message =
        cause instanceof TypeError
          ? `${saveStep}. Сервер не ответил. Черновик сохранён. Проверьте связь и повторите сохранение.`
          : (cause as Error).message;
      if (confirmPrices) setPriceError(message);
      else setRemoteError(message);
    } finally {
      if (productId) await siteSave("release").catch(() => undefined);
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
        const result = await api<{ products: Product[] }>("/api/v1/admin/products");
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
        update({ remoteCreatedProductId: created.id });
        const initial = await api<{ variants: AdminVariant[] }>(
          `/api/v1/admin/products/${created.id}/variants`,
        );
        let mapped = [{ ...first, serverId: initial.variants[0].id }];
        for (const [index, row] of currentVariants.slice(1).entries()) {
          const result = await api<{ variant: AdminVariant }>(
            `/api/v1/admin/products/${created.id}/variants`,
            {
              method: "POST",
              body: JSON.stringify({
                label: editorVariantName(row, categorySection, index + 1),
                priceMinor: Math.round(Number(row.price) * 100),
                wholesaleMinQty: Number(row.wholesaleMinQty) || 1,
                active: false,
                attributes: row.attributes,
              }),
            },
          );
          mapped = [...mapped, { ...row, serverId: result.variant.id }];
        }
        update({ variants: mapped, remoteInitialized: true });
      }
      original.current = created;
      const rows = await api<{ variants: AdminVariant[] }>(
        `/api/v1/admin/products/${created.id}/variants`,
      );
      serverVariants.current = rows.variants;
      update({
        variants: latest.current.variants?.map((row, i) => ({
          ...row,
          serverId: row.serverId || rows.variants[i]?.id,
        })),
      });
      setSaving(false);
      await apply(created);
    } catch (error) {
      setRemoteError((error as Error).message);
      setSaving(false);
    }
  };
  const marketplace = variant.marketplace;
  const linkedMarketplaces = channelLinks[String(variant.serverId)] || {};
  const flowwow = variant.flowwow || blankFlowwow();
  const displayedFlowwowPrice =
    variant.marketplacePriceMode === "manual"
      ? flowwow.priceMinor
      : automaticFlowwowPrice(variant.price);
  const changeFlowwow = (value: FlowwowChannel) => {
    changeVariant({ flowwow: value });
    setRemoteError((message) => (message.startsWith("Заполните:") ? "" : message));
  };
  const activeVariants = variants.filter((row) => !row.removePending && !row.archived);
  const requiredReferences = JSON.stringify(
    [
      ...new Set(
        activeVariants.flatMap((row) => {
          const links = channelLinks[String(row.serverId)] || {};
          const m = row.marketplace;
          const keys = (["wb", "ozon"] as const).flatMap((channel) => {
            const ch = m[channel];
            return !links[channel] && ch.enabled && ch.mode === "create" && ch.category.id
              ? [`${channel}:${ch.category.id}:${ch.category.typeId || 0}`]
              : [];
          });
          if (
            !links.flowwow &&
            row.flowwow?.enabled &&
            row.flowwow.mode === "create" &&
            row.flowwow.category.id
          )
            keys.push(`flowwow:${row.flowwow.category.id}:0`);
          return keys;
        }),
      ),
    ].sort(),
  );
  useEffect(() => {
    if (!canManage || (!product && tab !== "channels")) return;
    const controller = new AbortController();
    for (const key of JSON.parse(requiredReferences) as string[]) {
      const [channel, category, typeId] = key.split(":");
      const ref =
        channel === "flowwow"
          ? `/api/v1/admin/flowwow/references?kind=attributes&category=${encodeURIComponent(category)}`
          : `/api/v1/admin/catalog-editor/references?channel=${channel}&kind=attributes&category=${category}&typeId=${typeId}`;
      void api<{ data: FlowwowField[] | { result?: OzonAttribute[]; data?: OzonAttribute[] } }>(
        ref,
        { signal: controller.signal },
      )
        .then(({ data }) => {
          if (controller.signal.aborted) return;
          let fields: string[];
          if (Array.isArray(data)) {
            fields = data
              .filter(
                (f) =>
                  f.required &&
                  ![
                    "offerId",
                    "productType",
                    "name",
                    "description",
                    "price",
                    "discount",
                    "images",
                    "stock",
                    "productionTime",
                  ].includes(f.field),
              )
              .map((f) => JSON.stringify([f.field, f.name, f.dependsOn || []]));
          } else {
            fields = (data.result || data.data || [])
              .filter(
                (f) => (f.required || f.is_required) && !attributeRole(f, channel as "wb" | "ozon"),
              )
              .map((f) => JSON.stringify([String(f.id || f.charcID), f.name, []]));
          }
          setRequiredSchemas((s) => ({ ...s, [key]: fields }));
        })
        .catch(() => {
          if (!controller.signal.aborted) setRequiredSchemas((s) => ({ ...s, [key]: "error" }));
        });
    }
    return () => controller.abort();
  }, [canManage, product, requiredReferences, schemaRetry, tab]);
  const productMissing = [
    !draft.name.trim() && "Название товара",
    !draft.categoryId && "Категория сайта",
    !activeVariants.length && "Вариант товара",
    ...activeVariants.flatMap((row) => {
      const fields: string[] = [];
      const saby = sabyOf(row);
      if (
        !row.price.trim() ||
        !Number.isFinite(Number(row.price)) ||
        (product ? Number(row.price) < 0 : Number(row.price) <= 0)
      )
        fields.push("Цена на сайте");
      if (!product) {
        if (saby.mode === "link" && !saby.existingCode.trim()) fields.push("Код товара СБИС");
        if (saby.mode === "create") {
          if (!saby.category.id) fields.push("Категория СБИС");
          if (!saby.folder.id) fields.push("Раздел СБИС");
        }
        if (
          draft.categoryId &&
          packageFields.some((field) => {
            const value = Number(row.attributes[field]);
            return !Number.isFinite(value) || value <= 0;
          })
        )
          fields.push("Летние и зимние габариты и вес упаковки");
      }
      return fields.map((field) => `${field} (${row.label})`);
    }),
  ].filter(Boolean);
  const channelMissing = canManage
    ? activeVariants.flatMap((row) => {
        const marketplace = marketplaceOf(row);
        const links = channelLinks[String(row.serverId)] || {};
        const fields = marketplaceMissing(marketplace, links);
        const flow = row.flowwow;
        for (const channel of ["wb", "ozon"] as const) {
          const title = channel === "wb" ? "Wildberries" : "Ozon";
          if (
            links[channel] ||
            !marketplace[channel].enabled ||
            marketplace[channel].mode !== "create"
          )
            continue;
          if (!(marketplace[channel].content?.name ?? (marketplace.name || draft.name)).trim())
            fields.push(`Название ${title}`);
          if (
            !(
              marketplace[channel].content?.description ??
              (marketplace.description || draft.description)
            ).trim()
          )
            fields.push(`Описание ${title}`);
          if (!positivePriceMinor(row[channel].price)) fields.push(`Цена ${title}`);
          if (!variantGallery(draft, row.id).some((photo) => photo.type.startsWith("image/")))
            fields.push(`Фото ${title}`);
          if (marketplace[channel].category.id) {
            const required =
              requiredSchemas[
                `${channel}:${marketplace[channel].category.id}:${marketplace[channel].category.typeId || 0}`
              ];
            if (!required || required === "error") fields.push(`Справочник характеристик ${title}`);
            else
              for (const field of required) {
                const [key, name] = JSON.parse(field) as [string, string];
                const value = /диаметр.*(?:горш|кашпо)/i.test(name)
                  ? row.attributes.pot_diameter_cm
                  : /высота.*(?:растен|цветк)/i.test(name)
                    ? row.attributes.height_cm
                    : marketplace[channel].attributes?.[key];
                if (value == null || value === "" || (Array.isArray(value) && !value.length))
                  fields.push(`${name} · ${title}`);
              }
          }
        }
        if (flow && !links.flowwow) {
          if (
            flow.mode === "link" &&
            (!/^[1-9]\d*$/.test(flow.existingId.trim()) || !flow.lookupVerified || !flow.content)
          )
            fields.push("Проверка существующей карточки Flowwow");
          if (flow.mode === "create" && flow.enabled) {
            if (!flow.category.id) fields.push("Подкатегория Flowwow");
            if (
              !(row.marketplacePriceMode === "manual"
                ? flow.priceMinor
                : automaticFlowwowPrice(row.price))
            )
              fields.push("Цена Flowwow");
            if (!variantGallery(draft, row.id).some((photo) => photo.type.startsWith("image/")))
              fields.push("Фото Flowwow");
            if (flow.category.id) {
              const required = requiredSchemas[`flowwow:${flow.category.id}:0`];
              if (!required || required === "error")
                fields.push("Справочник характеристик Flowwow");
              else
                for (const field of required) {
                  const [key, name, alternatives] = JSON.parse(field) as [string, string, string[]];
                  if (
                    ![key, ...alternatives].some((k) => {
                      const value = flow.attributes?.[k];
                      return (
                        value != null && value !== "" && (!Array.isArray(value) || value.length > 0)
                      );
                    })
                  )
                    fields.push(`${name} · Flowwow`);
                }
            }
          }
        }
        return fields.map((field) => `${field} (${row.label})`);
      })
    : [];
  const gettingStarted = !product && tab === "product";
  const missingFields = [...productMissing, ...(!gettingStarted ? channelMissing : [])];

  const sabyEditor = sabyOf(variant);
  const changeMarketplace = (value: MarketplaceCommon) => {
    changeVariant({ marketplace: value, marketplaceInitialized: true });
    setRemoteError((message) => (message.startsWith("Заполните:") ? "" : message));
  };
  const changeSaby = (value: SabyEditorConfig, field: SabyEditorField) => {
    const current = latest.current;
    update({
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
                [field]: value[field],
                ...(field === "existingCode" && { mode: value.mode }),
              },
              sabyEditorTouched: {
                ...row.sabyEditorTouched,
                [field]: true,
                ...(field === "existingCode" && { mode: true as const }),
              },
            }
          : row,
      ),
    });
  };
  const wbNeedsInitialPrice = (variantId: number) => {
    const link = channelLinks[String(variantId)]?.wb;
    return Boolean(link && unpricedWBLinks.current.get(variantId) === link);
  };
  const openPriceConfirmation = async (lines: PriceConfirmationLine[]) => {
    const autoPriced = lines.filter(
      (line) => line.formula && ("wb" in line.amounts || "ozon" in line.amounts),
    );
    setRemoteError("");
    setPriceError("");
    setCheckingPrices(true);
    try {
      const signal = AbortSignal.timeout(12000);
      const existing = product
        ? api<{
            prices: Array<{
              id: number;
              variantId: number;
              channel: string;
              targetId: string;
              status: string;
              priceMinor: number;
            }>;
          }>(`/api/v1/admin/products/${product.id}/editor-prices`, { signal }).catch(() => null)
        : null;
      const calculated = await Promise.all(
        autoPriced.map(async (line) => {
          const row = latest.current.variants?.find((item) => item.serverId === line.variantId);
          if (!row) return line;
          const quote = await readRetailMarketplacePrices(row.price, row.attributes, signal);
          const amounts = { ...line.amounts };
          for (const channel of ["wb", "ozon"] as const) {
            if (!(channel in amounts)) continue;
            amounts[channel] = quote[channel];
          }
          return { ...line, amounts };
        }),
      );
      const byId = new Map(calculated.map((line) => [line.variantId, line]));
      const recorded = (await existing)?.prices || [];
      const changed = lines
        .map((line) => {
          const calculated = byId.get(line.variantId) ?? line;
          const amounts = { ...calculated.amounts };
          for (const channel of ["wb", "ozon", "flowwow"] as const) {
            if (!(channel in amounts)) continue;
            const initialWBPrice = channel === "wb" && Boolean(line.initialWbTargetId);
            const history = recorded
              .filter(
                (price) =>
                  price.variantId === line.variantId &&
                  price.channel === channel &&
                  (!initialWBPrice ||
                    (price.targetId === line.initialWbTargetId && price.status !== "synced")) &&
                  ["synced", "queued", "processing", "failed", "needs_attention"].includes(
                    price.status,
                  ),
              )
              .sort((a, b) => b.id - a.id)[0];
            const baseline = savedPrices.current.get(line.variantId);
            const comparison = history
              ? ["synced", "queued", "processing"].includes(history.status)
                ? history.priceMinor
                : undefined
              : channel === "flowwow"
                ? baseline?.flowwow
                : initialWBPrice
                  ? undefined
                  : positivePriceMinor(baseline?.[channel]);
            const proposed = positivePriceMinor(amounts[channel]);
            if ((proposed && proposed === comparison) || (initialWBPrice && !proposed))
              delete amounts[channel];
          }
          return { ...calculated, amounts };
        })
        .filter((line) => Object.keys(line.amounts).length);
      if (changed.length) setConfirmPrices(changed);
      else void apply();
    } finally {
      setCheckingPrices(false);
    }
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
  if (migrationBlocked)
    return (
      <div className="product-creation-page editor-page">
        <p role="alert">{saveError || initial.error}</p>
        <button type="button" className="admin-action" onClick={onClose}>
          Закрыть редактор
        </button>
      </div>
    );
  return (
    <EditorSaveLock
      saving={saving}
      checkingPrices={checkingPrices}
      blocked={saving || checkingPrices || mediaBusy || !!saveError}
      overlay={
        confirmPrices ? (
          <MarketplacePriceConfirm
            editor
            lines={confirmPrices}
            enabled={priceChannels
              .filter(([id]) => confirmPrices.some((row) => id in row.amounts))
              .map(([id]) => id)}
            busy={saving}
            error={priceError || remoteError}
            onCancel={() => {
              setConfirmPrices(null);
              if (priceError) setRemoteError(priceError);
            }}
            onConfirm={(_, prices) => {
              const amounts = new Map(
                prices.flatMap((row) =>
                  row.prices
                    .filter((choice) => choice.channel === "flowwow")
                    .map((choice) => [row.variantId, choice.priceMinor] as const),
                ),
              );
              if (amounts.size)
                update({
                  variants: latest.current.variants?.map((row) => {
                    const priceMinor = amounts.get(row.serverId ?? 0);
                    return priceMinor
                      ? { ...row, flowwow: { ...(row.flowwow || blankFlowwow()), priceMinor } }
                      : row;
                  }),
                });
              setRemoteError("");
              setPriceError("");
              void apply(undefined, prices);
            }}
          />
        ) : null
      }
    >
      <header className="editor-heading" ref={heading}>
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
                : staleDraftNotice ||
                  (draft.updatedAt ? "Черновик сохранён" : "Автосохранение включено")}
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
      {legacyAvailable && (
        <details>
          <summary>Черновик из предыдущей версии редактора</summary>
          <p>У него не указан автор. Перенести его в историю черновиков этого аккаунта?</p>
          <button
            type="button"
            onClick={() => {
              const recovered = loadProductDraft(legacyKey);
              if (recovered.error) {
                setSaveError(recovered.error);
                return;
              }
              if (!recovered.stored) {
                setLegacyAvailable(false);
                return;
              }
              try {
                saveProductDraft(recovered.draft, storageKey + ":conflict:legacy");
                localStorage.removeItem(legacyKey);
                setLegacyAvailable(false);
              } catch {
                setSaveError("Не удалось перенести старый черновик.");
              }
            }}
          >
            Перенести черновик
          </button>
        </details>
      )}
      {(product || accountId) && (
        <EditorDraftRecovery
          storageKey={storageKey}
          key={storageKey + (draft.baseSaveId || "") + staleDraftNotice + legacyAvailable}
          restore={update}
        />
      )}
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
      {!product ? (
        <nav className="editor-tabs editor-steps" aria-label="Шаги создания товара">
          <button
            type="button"
            aria-current={tab === "product" ? "step" : undefined}
            onClick={() => selectTab("product")}
          >
            Товар
          </button>
          <span aria-hidden="true">›</span>
          <span aria-current={tab === "channels" ? "step" : undefined}>Маркетплейсы</span>
        </nav>
      ) : (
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
      )}
      <section className="editor-variants" aria-label="Варианты товара">
        <div>
          <h2>
            Варианты товара <span>{variants.length}</span>
          </h2>
          <span>Размер, фасовка или исполнение</span>
        </div>
        <div className="editor-variant-buttons">
          {variants.map((item) => (
            <div
              className="editor-variant-card"
              key={item.id}
              data-removable={
                (canManage && !item.archived && (Boolean(item.serverId) || variants.length > 1)) ||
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
                    update({
                      variants: item.serverId
                        ? variants.map((row) =>
                            row.id === item.id
                              ? {
                                  ...row,
                                  removePending: !row.removePending,
                                  removalCoverId: row.removePending
                                    ? undefined
                                    : serverVariantMedia.current
                                        .get(row.serverId!)
                                        ?.find((photo) => photo.primary)?.id,
                                }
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
        </div>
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
            onRemove={removeMedia}
            onUpload={(files) => void upload(files)}
          />
        )}
        <div
          className="editor-information"
          key={`${tab}:${draft.baseSaveId ?? ""}`}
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
                        value={draft.name}
                        onChange={(event) => update({ name: event.target.value })}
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
                          update({ categoryId });
                        }}
                      />
                    </div>
                    <label className="wide">
                      {plant ? "О растении" : "Описание"}
                      <AutoTextarea
                        rows={5}
                        value={draft.description}
                        onChange={(event) => update({ description: event.target.value })}
                      />
                    </label>
                    {plant && (
                      <label>
                        Латинское название
                        <input
                          value={draft.latinName}
                          onChange={(event) => update({ latinName: event.target.value })}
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
                        aria-label="СБИС"
                      >
                        <SabyEditorFields
                          productId={productId}
                          variantId={variant.serverId}
                          onMatch={(code, category, folder) => {
                            const rows = latest.current.variants || [];
                            const row = rows.find((item) => item.id === variant.id);
                            if (!row || sabyOf(row).existingCode.trim() !== code) return;
                            update({
                              variants: rows.map((item) =>
                                item === row
                                  ? {
                                      ...row,
                                      sabyEditor: {
                                        ...sabyOf(row),
                                        ...(category &&
                                          !row.sabyEditorTouched?.category && { category }),
                                        ...(folder && !row.sabyEditorTouched?.folder && { folder }),
                                      },
                                    }
                                  : item,
                              ),
                            });
                          }}
                          value={sabyEditor}
                          onChange={changeSaby}
                          linked={
                            sabyLinks[String(variant.serverId)] ||
                            (variant.sabyId ? { id: variant.sabyId, code: "" } : undefined)
                          }
                        />
                      </fieldset>
                    )}
                  </section>
                </div>
              </section>
              <section className="editor-section">
                <h2>Цены</h2>
                <div className="editor-fields">
                  <div className="wide editor-site-price">{priceField}</div>
                  <div className="wide editor-channel-prices">
                    {marketplacePriceField("ozon", "Цена Ozon, ₽")}
                    {marketplacePriceField("wb", "Цена Wildberries, ₽")}
                    <label>
                      Цена Flowwow, ₽
                      <NumericInput
                        disabled={!canManage || variant.removePending || variant.archived}
                        readOnly={!manualMarketplacePrices}
                        min="0.01"
                        step="0.01"
                        value={displayedFlowwowPrice ? displayedFlowwowPrice / 100 : ""}
                        placeholder={manualMarketplacePrices ? "Укажите цену" : "По цене сайта"}
                        onChange={(event) =>
                          changeFlowwow({
                            ...flowwow,
                            priceMinor: positivePriceMinor(event.target.value) || undefined,
                          })
                        }
                      />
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
                        onClick={() => changeVariant({ marketplacePriceMode: mode })}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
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
                </div>
              </section>
              <details className="editor-variant-settings">
                <summary>Настройки варианта</summary>
                <div className="editor-fields">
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
                </div>
              </details>
              <section className="editor-section">
                <h2>Габариты упаковки</h2>
                {packagingSchema.length ? (
                  <ProductPackagingEditor
                    schema={packagingSchema}
                    required={!product}
                    values={variant.attributes}
                    onChange={changeAttributes}
                  />
                ) : (
                  <p className="editor-secondary">Поля упаковки появятся после выбора категории.</p>
                )}
              </section>
              <section className="editor-section">
                <h2>{plant ? "Характеристики растения" : "Характеристики"}</h2>
                {!draft.categoryId ? (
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
                          : draft.attributes[field.code],
                      ]),
                    )}
                    onChange={(code, value) =>
                      editorSchema.find((field) => field.code === code)?.scope === "variant"
                        ? changeAttributes(code, value)
                        : update({ attributes: { ...draft.attributes, [code]: value } })
                    }
                  />
                ) : (
                  <AttributeFields
                    schema={[...productSchema, ...variantSchema]}
                    values={{ ...draft.attributes, ...variant.attributes }}
                    onChange={(code, value) =>
                      variantSchema.some((item) => item.code === code)
                        ? changeAttributes(code, value)
                        : update({ attributes: { ...draft.attributes, [code]: value } })
                    }
                  />
                )}
              </section>
              {plant && (
                <section className="editor-section">
                  <h2>Уход</h2>
                  <PlantCareEditor
                    passport={draft.passport || {}}
                    onChange={(passport) => update({ passport })}
                  />
                  <div className="editor-fields">
                    <CareFieldDisclosure title="На заметку" filled={Boolean(draft.care.trim())}>
                      <AutoTextarea
                        aria-label="На заметку"
                        rows={6}
                        value={draft.care}
                        onChange={(event) => update({ care: event.target.value })}
                      />
                    </CareFieldDisclosure>
                    <CareFieldDisclosure
                      title="Важно перед началом"
                      filled={Boolean((draft.warnings || "").replace(/[•●▪\s]/g, ""))}
                    >
                      <PlantWarningsEditor
                        value={draft.warnings || ""}
                        onChange={(warnings) => update({ warnings })}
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
                  onChange={(collectionMemberships) => update({ collectionMemberships })}
                  revision={collectionsRevision}
                  disabled={saving}
                />
              </section>
            </>
          ) : tab === "faq" ? (
            <section className="editor-section">
              <h2>Вопросы и ответы</h2>
              {draft.faq.map((item, i) => (
                <fieldset className="editor-faq" key={item.id}>
                  <legend>Вопрос {i + 1}</legend>
                  <label>
                    Вопрос
                    <input
                      value={item.question}
                      onChange={(event) =>
                        update({
                          faq: draft.faq.map((row) =>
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
                        update({
                          faq: draft.faq.map((row) =>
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
                    onClick={() => update({ faq: draft.faq.filter((row) => row.id !== item.id) })}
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
                  update({
                    faq: [...draft.faq, { id: crypto.randomUUID(), question: "", answer: "" }],
                  })
                }
              >
                Добавить вопрос
              </button>
            </section>
          ) : (
            <>
              {publicationMode !== "live" && (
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
                disabled={!canManage}
                aria-label="Настройки маркетплейсов"
              >
                <MarketplaceEditor
                  key={variant.id}
                  productId={productId || undefined}
                  variantId={variant.serverId}
                  linked={linkedMarketplaces}
                  value={marketplace}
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
                  name={draft.name}
                  description={draft.description}
                  sku={variant.sku}
                  flowwow={
                    <ProductFlowwow
                      key={variant.id}
                      value={flowwow}
                      linked={linkedMarketplaces.flowwow}
                      sku={variant.sku}
                      name={draft.name}
                      description={draft.description}
                      stock={
                        serverVariants.current.find((row) => row.id === variant.serverId)?.stock ??
                        0
                      }
                      onChange={changeFlowwow}
                    />
                  }
                />
              </fieldset>
              {typeof productId === "number" && productId > 0 && (
                <EditorPricePublications
                  productId={productId}
                  variantId={variant.serverId}
                  draftPriceMinor={Math.round(Number(variant.price) * 100)}
                  saving={saving}
                  revision={collectionsRevision}
                  canManage={canManage}
                />
              )}

              {channelStatuses
                .filter(
                  (status) =>
                    status.variantId === variant.serverId &&
                    !["linked", "synced", "created", "simulated"].includes(status.status),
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
                      (status.status === "failed" ||
                        (status.status === "needs_attention" &&
                          (status.channel !== "saby" || status.externalIds?.productId))) && (
                        <button
                          className="admin-action"
                          type="button"
                          disabled={saving}
                          onClick={async () => {
                            if (!variant.serverId) return;
                            setSaving(true);
                            setRemoteError("");
                            try {
                              await api(
                                `/api/v1/admin/products/${product?.id || draft.remoteCreatedProductId}/editor-publications/${status.channel}/retry`,
                                {
                                  method: "POST",
                                  body: JSON.stringify({ variantId: variant.serverId }),
                                },
                              );
                              setCollectionsRevision((v) => v + 1);
                            } catch (e) {
                              setRemoteError((e as Error).message);
                            } finally {
                              setSaving(false);
                            }
                          }}
                        >
                          {status.channel === "saby"
                            ? status.status === "failed"
                              ? "Повторить обмен"
                              : "Проверить состояние"
                            : "Повторить проверку"}
                        </button>
                      )}
                  </p>
                ))}
            </>
          )}
        </div>
      </div>
      <footer className="editor-save-actions">
        {remoteLoaded && ozonPhotoEstimate !== undefined && ozonPhotoEstimate > 15 && (
          <p role="status" id="editor-ozon-photo-limit" className="editor-required-summary">
            В Ozon сейчас {ozonPhotos} фото. После добавления может быть {ozonPhotoEstimate} из 15.
            Карточка сохранится на сайте. Превышение лимита остановит отправку в Ozon.
          </p>
        )}
        {!metadataReady && !categoryLoadMessage && !schemaError && draft.categoryId && (
          <span className="editor-secondary" role="status">
            Готовим поля выбранной категории…
          </span>
        )}
        {missingFields.length > 0 && !loading && (
          <p className="editor-required-summary" id="editor-required-summary" role="status">
            Заполните обязательные поля: {[...new Set(missingFields)].join(", ")}.
            {!gettingStarted &&
              (JSON.parse(requiredReferences) as string[]).some(
                (key) => requiredSchemas[key] === "error",
              ) && (
                <button
                  type="button"
                  className="admin-action"
                  onClick={() => setSchemaRetry((value) => value + 1)}
                >
                  Повторить загрузку справочников
                </button>
              )}
          </p>
        )}
        <button
          type="button"
          className="admin-primary"
          aria-describedby={
            [
              missingFields.length && "editor-required-summary",
              remoteLoaded &&
                ozonPhotoEstimate !== undefined &&
                ozonPhotoEstimate > 15 &&
                "editor-ozon-photo-limit",
            ]
              .filter(Boolean)
              .join(" ") || undefined
          }
          disabled={
            loading ||
            !remoteLoaded ||
            saving ||
            mediaBusy ||
            !metadataReady ||
            missingFields.length > 0
          }
          onClick={() => {
            if (gettingStarted) {
              selectTab("channels");
              setRemoteError("");
              return;
            }
            if (!product) {
              void createProduct();
              return;
            }
            const changes = variants.flatMap((row) => {
              const id = row.serverId;
              const old = serverVariants.current.find((candidate) => candidate.id === id);
              if (!canManage || !id || !old || row.archived || row.removePending) return [];
              const baseline = savedPrices.current.get(id);
              const sitePriceMinor = Math.round(Number(row.price) * 100);
              const siteChanged = sitePriceMinor !== Math.round(old.price * 100);
              const links = channelLinks[String(id)] || {};
              const initialWbTargetId =
                wbNeedsInitialPrice(id) && !row.marketplace?.wb.replaceLink ? links.wb : undefined;
              const amounts: PriceConfirmationLine["amounts"] = {};
              const manual = row.marketplacePriceMode === "manual";
              const modeChanged =
                (row.marketplacePriceMode || "auto") !== (baseline?.mode || "auto");
              const packagingChanged = Object.keys(row.attributes).some(
                (key) => key.startsWith("package_") && row.attributes[key] !== old.attributes[key],
              );
              for (const channel of ["wb", "ozon"] as const) {
                if (!links[channel] || links[channel] === "!ambiguous") continue;
                if (channel === "wb" && row.marketplace?.wb.replaceLink) continue;
                if (
                  (channel === "wb" && initialWbTargetId) ||
                  (manual
                    ? positivePriceMinor(baseline?.[channel]) !==
                      positivePriceMinor(row[channel].price)
                    : siteChanged || packagingChanged || modeChanged)
                ) {
                  amounts[channel] = row[channel].price;
                }
              }
              const flow = manual ? row.flowwow?.priceMinor : automaticFlowwowPrice(row.price);
              const beforeFlow = baseline?.flowwow ?? automaticFlowwowPrice(String(old.price));
              if (
                links.flowwow &&
                links.flowwow !== "!ambiguous" &&
                (manual || siteChanged || modeChanged) &&
                flow !== beforeFlow
              ) {
                amounts.flowwow = flow ? String(flow / 100) : "";
              }
              return Object.keys(amounts).length
                ? [
                    {
                      variantId: id,
                      sitePriceMinor,
                      name: row.label || row.sku || draft.name,
                      amounts,
                      formula: row.marketplacePriceMode !== "manual",
                      initialWbTargetId,
                    },
                  ]
                : [];
            });
            if (changes.length) void openPriceConfirmation(changes);
            else void apply();
          }}
        >
          {saving
            ? "Сохраняем…"
            : gettingStarted
              ? "Далее"
              : product
                ? "Сохранить"
                : "Создать товар"}
        </button>
      </footer>
    </EditorSaveLock>
  );
}
