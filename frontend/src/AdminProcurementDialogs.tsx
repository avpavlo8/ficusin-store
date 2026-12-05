import { invoiceIssue } from "./procurementInvoiceIssues";
import { AdminProductSearch } from "./AdminProductSearch";
import { NumericInput } from "./NumericInput";
import {
  currentActionFailures,
  priceActionMessage,
  recommendedPackageCount,
} from "./lib/procurement-state";
import { receivingModeLabel, formatOrderUnitPrice } from "./procurementUX";
import type { PublicationNotice } from "./ProcurementChangesTable";

import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  useProcurementDialog,
  useProcurementLineNavigation,
  useProcurementError,
  validateProcurementPDF,
  uploadProcurementPDF,
  quantityLabel,
} from "./procurementUX";
export { ProcurementRequestForm as ProcurementRequestDialog } from "./ProcurementRequestForm";
import { normalizeProcurementOrderDetail, procurementStatusLabels } from "./AdminProcurement";
import { ConfirmDialog, api, money } from "./adminShared";
import type {
  NomenclatureCandidate,
  ProcurementActionBatch,
  ProcurementActionItem,
  ProcurementOrder,
  ProcurementOrderDetail,
  ProcurementDocument,
  ProcurementOrderLine,
  ProcurementRecommendation,
  ProcurementSupplier,
  ProcurementSettings,
} from "./adminTypes";

const ProcurementPairSuggestions = lazy(() => import("./ProcurementPairSuggestions"));
const ProcurementReceiptSizes = lazy(() => import("./ProcurementReceiptSizes"));
import { invoiceSuggestions, type InvoiceSuggestion } from "./procurementSuggestions";

const ProcurementLineEditor = lazy(() =>
  import("./ProcurementLineEditor").then((module) => ({ default: module.ProcurementLineEditor })),
);
const ProcurementReceivingDialog = lazy(() =>
  import("./ProcurementReceivingDialog").then((module) => ({
    default: module.ProcurementReceivingDialog,
  })),
);
const ProcurementQuickCard = lazy(() => import("./ProcurementQuickCard"));
const ProcurementDecisionList = lazy(() => import("./ProcurementDecisionList"));
const ProcurementOrderDocuments = lazy(() => import("./ProcurementOrderDocuments"));
const ProcurementSiteMatchDialog = lazy(() => import("./ProcurementSiteMatchDialog"));
const ProcurementOrderCosts = lazy(() => import("./ProcurementOrderCosts"));

const ProcurementInvoicePairDialog = lazy(() =>
  import("./ProcurementInvoicePairDialog").then((module) => ({
    default: module.ProcurementInvoicePairDialog,
  })),
);
const ProcurementLinePricing = lazy(() =>
  import("./ProcurementLinePricing").then((module) => ({ default: module.ProcurementLinePricing })),
);

const reconciliationLabel = (value: string) =>
  ({
    planned: "Ожидает инвойс",
    matched: "Совпадает",
    changed: "Изменено",
    missing: "Нет в инвойсе",
    added: "Добавлено поставщиком",
    excluded: "Исключено",
    superseded: "Прошлая версия",
  })[value] || value;
const decimalNumber = (value: string) => Number(value.trim().replace(",", "."));
const displayPrice = (value: string | number | null | undefined) => {
  const text = String(value ?? "")
    .trim()
    .replace(".", ",");
  return /^\d+(?:,\d*)?$/.test(text)
    ? text.replace(/,(\d*?)0*$/, (_, digits: string) => (digits ? `,${digits}` : ""))
    : text;
};

function sortPlanLines<T extends { category: string; expectedUnitPrice: string }>(lines: T[]): T[] {
  return [...lines].sort((a, b) => {
    const categoryA = a.category.trim();
    const categoryB = b.category.trim();
    if (!categoryA && categoryB) return 1;
    if (categoryA && !categoryB) return -1;
    const categoryOrder = categoryA.localeCompare(categoryB, "ru");
    if (categoryOrder) return categoryOrder;
    const priceA = decimalNumber(a.expectedUnitPrice);
    const priceB = decimalNumber(b.expectedUnitPrice);
    const priceOrder = (priceA > 0 ? priceA : Infinity) - (priceB > 0 ? priceB : Infinity);
    return priceOrder || 0;
  });
}

export function ProcurementPlanDialog({
  suppliers,
  recommendations,
  initialRecommendations,
  renderRecommendations,
  onNavigate,
  settings,
  draftId,
  onClose,
  onSaved,
  onError: externalError,
}: {
  suppliers: ProcurementSupplier[];
  recommendations: ProcurementRecommendation[];
  initialRecommendations: ProcurementRecommendation[];
  renderRecommendations: (
    add: (items: ProcurementRecommendation[]) => boolean,
    navigate: (target: "unlinkedSales" | "integrations" | "requests") => void,
    addedSabyIds: string[],
    draftSupplierId?: number,
  ) => ReactNode;
  onNavigate: (target: "unlinkedSales" | "integrations" | "requests") => void;
  settings: ProcurementSettings;
  draftId?: number | null;
  onClose: () => void;
  onSaved: (id: number) => void;
  onError: (value: string) => void;
}) {
  const {
    error: dialogError,
    errorRef,
    notify: onError,
    clear: clearError,
  } = useProcurementError(externalError);
  const dialogRef = useProcurementDialog(() => {
    void closePlan();
  });
  type NumericDraft = string;
  type DraftLine = {
    siteVariantId?: number;
    id: string;
    sabyId: string;
    sabyName: string;
    article: string;
    category: string;
    recommendedQty: number;
    packageCount: NumericDraft;
    unitsPerPackage: NumericDraft;
    expectedUnitPrice: NumericDraft;
    potDiameterCm: NumericDraft;
    heightCm: NumericDraft;
    loadUnit: string;
    rowTouched?: boolean;
  };
  type SavedPlan = {
    sourceKind?: string;
    supplierId: number;
    exchangeRate: NumericDraft;
    deliveryToMoscowRub: NumericDraft;
    deliveryToRyazanRub: NumericDraft;
    items: DraftLine[];
  };
  type RemoteDraft = { id: number; title: string; payload: SavedPlan; updatedAt: string };
  type ProductDefault = {
    potDiameterCm: number | null;
    heightCm: number | null;
    category: string;
    article: string;
    unitPrice: number | null;
    unitsPerPackage: number;
  };
  const preferred =
    suppliers.find((item) => item.id === initialRecommendations[0]?.supplierId) ||
    suppliers.find((item) => item.kind === "international") ||
    suppliers[0];
  const makeLine = (item?: ProcurementRecommendation): DraftLine => ({
    id: item?.sabyId || `new-${Date.now()}-${Math.random()}`,
    sabyId: item?.sabyId || "",
    sabyName: item?.name || "",
    article: item?.supplierArticle || "",
    category: item?.dutchName || "",
    recommendedQty: item?.suggestedQty || 0,
    packageCount: recommendedPackageCount(item),
    unitsPerPackage: String(item?.orderMultiple || 1),
    expectedUnitPrice: displayPrice(item?.lastUnitPrice),
    potDiameterCm: item?.potDiameterCm?.toString() || "",
    heightCm: item?.heightCm?.toString() || "",
    loadUnit: "shelf",
  });
  const recommendationsFor = (id: number) =>
    recommendations.filter((item) => item.supplierId === id);
  const [showRecommendations, setShowRecommendations] = useState(false);
  const [planMode, setPlanMode] = useState<"recommendations" | "editor">("editor");
  const [confirmPlan, setConfirmPlan] = useState(false);
  const [sourceKind, setSourceKind] = useState(
    initialRecommendations.length ? "recommendation" : "manual",
  );
  const [supplierId, setSupplierId] = useState(preferred?.id || 0);
  const [saving, setSaving] = useState(false);
  const selectedSupplier = suppliers.find((item) => item.id === supplierId);
  const isDomestic = selectedSupplier?.kind === "domestic";
  const purchaseCurrency = selectedSupplier?.defaultCurrency || (isDomestic ? "RUB" : "EUR");
  const currencySymbol = purchaseCurrency === "RUB" ? "₽" : purchaseCurrency === "USD" ? "$" : "€";
  const [exchangeRate, setExchangeRate] = useState<NumericDraft>(
    String(settings.defaultExchangeRate),
  );
  const [deliveryToMoscowRub, setDeliveryToMoscowRub] = useState<NumericDraft>("");
  const [deliveryToRyazanRub, setDeliveryToRyazanRub] = useState<NumericDraft>("");
  const [sabyQuery, setSabyQuery] = useState("");
  const [sabyResults, setSabyResults] = useState<NomenclatureCandidate[]>([]);
  const [searchingSaby, setSearchingSaby] = useState(false);
  const [sabyBalances, setSabyBalances] = useState<
    Record<string, { balance: number; seenAt?: string; defaults: ProductDefault[] }>
  >({});
  const isEmptyLine = (item: DraftLine) =>
    !item.sabyId &&
    !item.sabyName.trim() &&
    !item.article.trim() &&
    !item.category.trim() &&
    !item.expectedUnitPrice &&
    !item.potDiameterCm &&
    !item.heightCm;
  const [items, setItems] = useState<DraftLine[]>(() =>
    initialRecommendations.length ? initialRecommendations.map(makeLine) : [makeLine()],
  );
  const [sortOrder, setSortOrder] = useState(() => sortPlanLines(items).map((item) => item.id));
  const { setFirstField, pendingNewLine, rememberRow } = useProcurementLineNavigation(
    items,
    sortOrder,
  );
  const sabyIDsKey = [...new Set(items.map((item) => item.sabyId).filter(Boolean))]
    .sort()
    .join("\u001f");
  useEffect(() => {
    if (!sabyIDsKey) {
      setSabyBalances({});
      return;
    }
    let cancelled = false;
    void api<{
      items: { sabyId: string; balance: number; seenAt?: string; defaults: ProductDefault[] }[];
    }>("/api/v1/admin/procurement/nomenclature/balances", {
      method: "POST",
      body: JSON.stringify({ supplierId, sabyIds: sabyIDsKey.split("\u001f") }),
    })
      .then((result) => {
        if (!cancelled)
          setSabyBalances(Object.fromEntries(result.items.map((item) => [item.sabyId, item])));
      })
      .catch(() => {
        if (!cancelled) setSabyBalances({});
      });
    return () => {
      cancelled = true;
    };
  }, [sabyIDsKey, supplierId]);
  useEffect(() => {
    setItems((current) =>
      current.map((line) => {
        const defaults = sabyBalances[line.sabyId]?.defaults || [];
        if (
          defaults.length !== 1 ||
          line.category ||
          line.expectedUnitPrice ||
          line.potDiameterCm ||
          line.heightCm
        )
          return line;
        const value = defaults[0];
        return {
          ...line,
          category: value.category,
          article: value.article || line.article,
          expectedUnitPrice: displayPrice(value.unitPrice),
          potDiameterCm: value.potDiameterCm?.toString() || "",
          heightCm: value.heightCm?.toString() || "",
          unitsPerPackage: String(value.unitsPerPackage),
        };
      }),
    );
  }, [sabyBalances]);
  const [draftLoading, setDraftLoading] = useState(Boolean(draftId));
  const [title, setTitle] = useState(() =>
    initialRecommendations.length
      ? `Закупка по рекомендациям · ${new Date().toLocaleDateString("ru-RU")}`
      : `Новая закупка · ${new Date().toLocaleDateString("ru-RU")}`,
  );
  const [draftSaving, setDraftSaving] = useState(false);
  const remoteDraftRef = useRef<RemoteDraft | null>(null);
  const savedSignatureRef = useRef("");
  const failedSignatureRef = useRef("");
  const saveQueueRef = useRef<Promise<boolean>>(Promise.resolve(true));
  useEffect(() => {
    if (!draftId) return;
    void api<{ draft: RemoteDraft }>(`/api/v1/admin/procurement/plan-drafts/${draftId}`)
      .then(({ draft }) => {
        const saved = draft.payload;
        if (!saved?.items?.length) throw new Error("Черновик пуст или повреждён");
        const normalizedItems = saved.items.map((item) => ({
          ...item,
          expectedUnitPrice: displayPrice(item.expectedUnitPrice),
        }));
        const signature = JSON.stringify({
          title: draft.title,
          payload: {
            sourceKind: saved.sourceKind || "manual",
            supplierId: saved.supplierId,
            exchangeRate: saved.exchangeRate,
            deliveryToMoscowRub: saved.deliveryToMoscowRub,
            deliveryToRyazanRub: saved.deliveryToRyazanRub,
            items: normalizedItems,
          },
        });
        remoteDraftRef.current = draft;
        savedSignatureRef.current = signature;

        setTitle(draft.title);
        setSourceKind(saved.sourceKind || "manual");
        setSupplierId(saved.supplierId);
        setExchangeRate(saved.exchangeRate);
        setDeliveryToMoscowRub(saved.deliveryToMoscowRub);
        setDeliveryToRyazanRub(saved.deliveryToRyazanRub);
        setItems(normalizedItems);
        setSortOrder(sortPlanLines(normalizedItems).map((item) => item.id));
      })
      .catch((error) => onError(`Не удалось открыть черновик: ${(error as Error).message}`))
      .finally(() => setDraftLoading(false));
  }, [draftId, onError]);
  const currentDraft = (): SavedPlan => ({
    sourceKind,
    supplierId,
    exchangeRate,
    deliveryToMoscowRub,
    deliveryToRyazanRub,
    items: items.map((item) => ({
      ...item,
      expectedUnitPrice: displayPrice(item.expectedUnitPrice),
    })),
  });
  const draftSignature = JSON.stringify({ title: title.trim(), payload: currentDraft() });
  const persistDraft = useCallback(
    (signature: string): Promise<boolean> => {
      if (draftLoading || (draftId && !remoteDraftRef.current)) return Promise.resolve(false);
      const queued = saveQueueRef.current.then(async () => {
        if (signature === savedSignatureRef.current) return true;
        const snapshot = JSON.parse(signature) as { title: string; payload: SavedPlan };
        if (!snapshot.title) return false;
        setDraftSaving(true);
        try {
          const existing = remoteDraftRef.current;
          const result = await api<{ draft: RemoteDraft }>(
            existing
              ? `/api/v1/admin/procurement/plan-drafts/${existing.id}`
              : "/api/v1/admin/procurement/plan-drafts",
            { method: existing ? "PUT" : "POST", body: signature },
          );
          remoteDraftRef.current = result.draft;
          savedSignatureRef.current = signature;
          failedSignatureRef.current = "";

          return true;
        } catch (error) {
          failedSignatureRef.current = signature;
          onError(`Не удалось сохранить черновик: ${(error as Error).message}`);
          return false;
        } finally {
          setDraftSaving(false);
        }
      });
      saveQueueRef.current = queued;
      return queued;
    },
    [draftId, draftLoading, onError],
  );
  const hasDraftContent =
    initialRecommendations.length > 0 || items.some((item) => !isEmptyLine(item));
  const commitPlan = useCallback(
    (editedRow?: HTMLElement) => {
      // Sorting after focus changes keeps the row in place while a price or category is edited.
      const normalizedItems = items.map((item) => ({
        ...item,
        expectedUnitPrice: displayPrice(item.expectedUnitPrice),
      }));
      if (
        normalizedItems.some(
          (item, index) => item.expectedUnitPrice !== items[index].expectedUnitPrice,
        )
      )
        setItems(normalizedItems);
      window.setTimeout(() => {
        rememberRow(editedRow);
        setSortOrder(sortPlanLines(normalizedItems).map((item) => item.id));
      }, 0);
      if (
        !draftLoading &&
        !saving &&
        hasDraftContent &&
        draftSignature !== savedSignatureRef.current &&
        draftSignature !== failedSignatureRef.current
      ) {
        void persistDraft(draftSignature);
      }
    },
    [draftLoading, draftSignature, hasDraftContent, items, persistDraft, rememberRow, saving],
  );
  useEffect(() => {
    const saveOnWindowBlur = () => commitPlan();
    window.addEventListener("blur", saveOnWindowBlur);
    return () => window.removeEventListener("blur", saveOnWindowBlur);
  }, [commitPlan]);
  const closePlan = async () => {
    if (
      hasDraftContent &&
      draftSignature !== savedSignatureRef.current &&
      !(await persistDraft(draftSignature))
    )
      return false;
    onClose();
    return true;
  };
  const availableRecommendations = recommendationsFor(supplierId).filter(
    (item) => !items.some((line) => line.sabyId === item.sabyId),
  );
  const updateItem = (id: string, patch: Partial<DraftLine>) =>
    setItems((current) =>
      current.map((item) => {
        if (item.id !== id) return item;
        return { ...item, ...patch, rowTouched: true };
      }),
    );
  const markLineTouched = (id: string) =>
    setItems((current) =>
      current.map((item) =>
        item.id === id && !item.rowTouched ? { ...item, rowTouched: true } : item,
      ),
    );
  const draftNumber = (value: string): NumericDraft => value;
  const addRecommendation = (recommendation: ProcurementRecommendation) =>
    setItems((current) =>
      current.length === 1 && isEmptyLine(current[0])
        ? [makeLine(recommendation)]
        : [...current, makeLine(recommendation)],
    );
  const addSiteProduct = (candidate: NomenclatureCandidate) => {
    const line = {
      ...makeLine(),
      id: `variant-${candidate.variantId}`,
      siteVariantId: candidate.variantId,
      sabyId: candidate.sabyId,
      sabyName: candidate.name,
    };
    setItems((current) =>
      current.length === 1 && isEmptyLine(current[0]) ? [line] : [...current, line],
    );
    setSabyQuery("");
    setSabyResults([]);
  };
  const sorted = [...items].sort(
    (a, b) => (sortOrder.indexOf(a.id) + 1 || Infinity) - (sortOrder.indexOf(b.id) + 1 || Infinity),
  );
  const selected = sorted.filter((item) => !isEmptyLine(item));
  const totalUnits = selected.reduce(
    (sum, item) => sum + Number(item.packageCount) * Number(item.unitsPerPackage),
    0,
  );
  const missingFields = (item: DraftLine) => {
    const missing: string[] = [];
    if (!item.sabyId && !item.sabyName.trim()) missing.push("название");
    if (!item.category.trim()) missing.push("название поставщика");
    if (!Number.isInteger(Number(item.packageCount)) || Number(item.packageCount) <= 0)
      missing.push("упаковки");
    if (!Number.isInteger(Number(item.unitsPerPackage)) || Number(item.unitsPerPackage) <= 0)
      missing.push("штук в упаковке");
    if (Number(item.packageCount) * Number(item.unitsPerPackage) > 1000000)
      missing.push("количество");
    if (!(decimalNumber(item.expectedUnitPrice) > 0)) missing.push("цена");
    if (!isDomestic && !(decimalNumber(item.potDiameterCm) > 0)) missing.push("горшок");
    if (!(decimalNumber(item.heightCm) > 0)) missing.push("высота");
    return missing;
  };
  const invalidItems = selected.filter((item) => missingFields(item).length > 0);
  const valid =
    selected.length > 0 &&
    (isDomestic || Number(exchangeRate) > 0) &&
    (isDomestic || (Number(deliveryToMoscowRub) >= 0 && Number(deliveryToRyazanRub) >= 0)) &&
    selected.every(
      (item) =>
        item.category.trim() &&
        (item.sabyId || item.sabyName.trim()) &&
        Number.isInteger(Number(item.packageCount)) &&
        Number(item.packageCount) > 0 &&
        Number.isInteger(Number(item.unitsPerPackage)) &&
        Number(item.unitsPerPackage) > 0 &&
        Number(item.packageCount) * Number(item.unitsPerPackage) <= 1000000 &&
        decimalNumber(item.expectedUnitPrice) > 0 &&
        decimalNumber(item.heightCm) > 0 &&
        (isDomestic || decimalNumber(item.potDiameterCm) > 0),
    );
  const totalPurchaseEUR = selected.reduce(
    (sum, item) =>
      sum +
      decimalNumber(item.expectedUnitPrice || "0") *
        Number(item.packageCount || 0) *
        Number(item.unitsPerPackage || 0),
    0,
  );
  const partialCost = (item: DraftLine) => {
    if (missingFields(item).length || (!isDomestic && !(Number(exchangeRate) > 0))) return null;
    const purchase =
      decimalNumber(item.expectedUnitPrice) * (isDomestic ? 1 : Number(exchangeRate));
    if (isDomestic) return purchase;
    const volume =
      Math.PI * (decimalNumber(item.potDiameterCm) / 2) ** 2 * decimalNumber(item.heightCm);
    return (
      purchase +
      (settings.trolleyCostRub * volume) / (settings.trolleyVolumeCm3 * settings.trolleyFillRatio)
    );
  };
  const requestBody = JSON.stringify({
    supplierId,
    orderNumber: "",
    title,
    sourceKind,
    costs: {
      exchangeRate: isDomestic ? 1 : Number(exchangeRate),
      deliveryToMoscowRub: isDomestic ? 0 : Number(deliveryToMoscowRub),
      deliveryToRyazanRub: isDomestic ? 0 : Number(deliveryToRyazanRub),
    },
    items: selected.map((item) => ({
      sabyId: item.sabyId,
      siteVariantId: item.siteVariantId,
      rawName: item.sabyName || item.category,
      category: item.category,
      supplierArticle: item.article,
      packageCount: Number(item.packageCount),
      unitsPerPackage: Number(item.unitsPerPackage),
      quantity: Number(item.packageCount) * Number(item.unitsPerPackage),
      expectedUnitPrice: decimalNumber(item.expectedUnitPrice),
      potDiameterCm: item.potDiameterCm === "" ? null : decimalNumber(item.potDiameterCm),
      heightCm: item.heightCm === "" ? null : decimalNumber(item.heightCm),
      loadUnit: item.loadUnit,
    })),
  });
  type PreviewLine = { purchase: number; cost: number; retail: number };
  const [preview, setPreview] = useState<{
    key: string;
    lines: PreviewLine[];
    error?: string;
  } | null>(null);
  useEffect(() => {
    if (!valid) return;
    let cancelled = false;
    const timer = window.setTimeout(() => {
      void api<{ lines: PreviewLine[] }>("/api/v1/admin/procurement/plans/preview", {
        method: "POST",
        body: requestBody,
      })
        .then((result) => {
          if (!cancelled) setPreview({ key: requestBody, lines: result.lines });
        })
        .catch(() => {
          if (!cancelled)
            setPreview({
              key: requestBody,
              lines: [],
              error: "Не удалось рассчитать. Проверьте подключение и данные.",
            });
        });
    }, 300);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [requestBody, valid]);
  useEffect(() => {
    if (sabyQuery.trim().length < 2) {
      setSabyResults([]);
      setSearchingSaby(false);
      return;
    }
    let cancelled = false;
    const controller = new AbortController();
    let requestTimeout = 0;
    const timer = window.setTimeout(() => {
      setSearchingSaby(true);
      requestTimeout = window.setTimeout(() => controller.abort(), 8000);
      void api<{ items: NomenclatureCandidate[] }>(
        `/api/v1/admin/procurement/nomenclature?source=site&q=${encodeURIComponent(sabyQuery.trim())}`,
        { signal: controller.signal },
      )
        .then((result) => {
          if (!cancelled)
            setSabyResults(
              result.items.filter(
                (candidate) =>
                  !items.some(
                    (line) =>
                      line.siteVariantId === candidate.variantId ||
                      (!line.siteVariantId && candidate.sabyId && line.sabyId === candidate.sabyId),
                  ),
              ),
            );
        })
        .catch((error) => {
          if (!cancelled)
            onError(
              (error as Error).name === "AbortError"
                ? "Поиск занял слишком много времени. Попробуйте артикул сайта."
                : (error as Error).message,
            );
        })
        .finally(() => {
          window.clearTimeout(requestTimeout);
          if (!cancelled) setSearchingSaby(false);
        });
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
      window.clearTimeout(requestTimeout);
      controller.abort();
    };
  }, [items, onError, sabyQuery]);
  const addRecommendationsToPlan = (recommendations: ProcurementRecommendation[]) => {
    if (!recommendations.length) return false;
    const supplier = recommendations[0].supplierId;
    if (
      recommendations.some((item) => item.supplierId !== supplier) ||
      (selected.length > 0 && supplierId !== supplier)
    ) {
      onError(
        "В одной закупке должен быть один поставщик. Выберите товары текущего поставщика или создайте отдельную закупку.",
      );
      return false;
    }
    const additions = recommendations
      .filter((item) => !items.some((line) => line.sabyId === item.sabyId))
      .map(makeLine);
    setSupplierId(supplier);
    setSourceKind("recommendation");
    setItems((current) => [...current.filter((item) => !isEmptyLine(item)), ...additions]);
    setSortOrder((current) => [...current, ...additions.map((item) => item.id)]);
    setPlanMode("editor");
    return true;
  };
  const save = async () => {
    if (!valid || saving) return;
    setSaving(true);
    try {
      await saveQueueRef.current;
      if (
        hasDraftContent &&
        draftSignature !== savedSignatureRef.current &&
        !(await persistDraft(draftSignature))
      )
        return;
      const result = await api<{ order: ProcurementOrder }>("/api/v1/admin/procurement/plans", {
        method: "POST",
        body: requestBody,
      });
      if (!result.order?.id)
        throw new Error(
          "Сервер не вернул номер заказа. Проверьте список закупок перед повторным сохранением.",
        );
      if (remoteDraftRef.current)
        await api(`/api/v1/admin/procurement/plan-drafts/${remoteDraftRef.current.id}`, {
          method: "DELETE",
        }).catch(() => undefined);
      onSaved(result.order.id);
    } catch (error) {
      setConfirmPlan(false);
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  return (
    <>
      <button
        tabIndex={-1}
        className="admin-dialog-backdrop"
        aria-label="Закрыть"
        onClick={() => void closePlan()}
      />
      <div
        className="admin-dialog procurement-plan-dialog procurement-plan-fullscreen"
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="plan-title"
        aria-busy={draftLoading || draftSaving}
        onBlurCapture={(event) => {
          const row = (event.target as HTMLElement).closest("tr");
          if (row && !row.contains(event.relatedTarget as Node | null)) commitPlan(row);
          else if (!row && hasDraftContent && draftSignature !== savedSignatureRef.current)
            void persistDraft(draftSignature);
        }}
      >
        <header>
          <div>
            <h2 id="plan-title">Новая закупка</h2>
          </div>
          <button
            className="procurement-plan-close"
            onClick={() => void closePlan()}
            aria-label="Закрыть"
          >
            ×
          </button>
        </header>
        {dialogError && (
          <div ref={errorRef} tabIndex={-1} className="procurement-dialog-error" role="alert">
            <strong>Не удалось выполнить действие</strong>
            <span>{dialogError}</span>
            <button aria-label="Закрыть сообщение об ошибке" onClick={clearError}>
              ×
            </button>
          </div>
        )}
        <div
          className="procurement-plan-flow-tabs"
          role="tablist"
          aria-label="Создание закупки"
          onKeyDown={(event) => {
            if (
              !(event.target instanceof HTMLElement) ||
              event.target.getAttribute("role") !== "tab" ||
              !["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)
            )
              return;
            event.preventDefault();
            const next =
              event.key === "Home"
                ? "editor"
                : event.key === "End"
                  ? "recommendations"
                  : planMode === "editor"
                    ? "recommendations"
                    : "editor";
            setShowRecommendations(false);
            setPlanMode(next);
            event.currentTarget
              .querySelectorAll<HTMLButtonElement>('[role="tab"]')
              [next === "editor" ? 0 : 1]?.focus();
          }}
        >
          <button
            role="tab"
            aria-selected={planMode === "editor"}
            tabIndex={planMode === "editor" ? 0 : -1}
            onClick={() => setPlanMode("editor")}
          >
            Состав закупки · {selected.length}
          </button>
          <button
            role="tab"
            aria-selected={planMode === "recommendations"}
            tabIndex={planMode === "recommendations" ? 0 : -1}
            onClick={() => {
              setShowRecommendations(false);
              setPlanMode("recommendations");
            }}
          >
            Рекомендации
          </button>
        </div>
        {planMode === "recommendations" ? (
          <>
            <div
              className="procurement-content procurement-plan-recommendations"
              role="tabpanel"
              aria-label="Рекомендации"
            >
              {renderRecommendations(
                addRecommendationsToPlan,
                (target) => {
                  void closePlan().then((closed) => {
                    if (closed) onNavigate(target);
                  });
                },
                items.map((item) => item.sabyId).filter(Boolean),
                selected.length > 0 ? supplierId : undefined,
              )}
            </div>
            <div className="dialog-actions procurement-plan-footer">
              <span>Добавьте товары из рекомендаций или заполните состав вручную.</span>
              <button onClick={() => void closePlan()}>Закрыть</button>
            </div>
          </>
        ) : (
          <>
            <div className="procurement-plan-settings">
              <label>
                Поставщик
                <select
                  value={supplierId}
                  onChange={(event) => {
                    if (
                      selected.length &&
                      !window.confirm("Сменить поставщика и очистить текущий список?")
                    )
                      return;
                    setSupplierId(Number(event.target.value));
                    setItems([makeLine()]);
                  }}
                >
                  {suppliers.map((item) => (
                    <option value={item.id} key={item.id}>
                      {item.name}
                    </option>
                  ))}
                </select>
              </label>
              {!isDomestic && (
                <>
                  <label>
                    Курс, ₽/{currencySymbol}
                    <NumericInput
                      min="0"
                      step="0.01"
                      value={exchangeRate}
                      onChange={(event) => setExchangeRate(draftNumber(event.target.value))}
                    />
                  </label>
                  <label>
                    До Москвы, ₽
                    <NumericInput
                      min="0"
                      value={deliveryToMoscowRub}
                      placeholder="0"
                      onChange={(event) => setDeliveryToMoscowRub(draftNumber(event.target.value))}
                    />
                  </label>
                  <label>
                    Москва → Рязань, ₽
                    <NumericInput
                      min="0"
                      value={deliveryToRyazanRub}
                      placeholder="0"
                      onChange={(event) => setDeliveryToRyazanRub(draftNumber(event.target.value))}
                    />
                  </label>
                </>
              )}
            </div>
            <div className="procurement-plan-tools">
              <button
                onClick={() => {
                  const line = makeLine();
                  pendingNewLine.current = line.id;
                  setItems((current) => [...current, line]);
                }}
              >
                + Новая строка
              </button>
              <button
                aria-expanded={showRecommendations}
                onClick={() => setShowRecommendations(!showRecommendations)}
              >
                Добавить из каталога
              </button>
              {draftSignature === failedSignatureRef.current && (
                <button
                  onClick={() => void persistDraft(draftSignature)}
                  disabled={draftSaving || draftLoading}
                >
                  Повторить сохранение
                </button>
              )}
              {(draftLoading || draftSaving) && (
                <small role="status">{draftLoading ? "Загружаем…" : "Сохраняем…"}</small>
              )}
              <span>
                <strong>{quantityLabel(selected.length)}</strong> · {totalUnits} шт.
              </span>
            </div>
            <div className="admin-table-wrap procurement-plan-table-wrap">
              <table className="admin-table procurement-plan-table" aria-label="Состав закупки">
                <colgroup>
                  {Array.from({ length: 9 }, (_, index) => (
                    <col key={index} />
                  ))}
                </colgroup>
                <thead>
                  <tr>
                    <th scope="col">Название у поставщика</th>
                    <th scope="col">Товар сайта</th>
                    <th scope="col">Артикул</th>
                    <th scope="col">
                      Горшок · высота<small>см</small>
                    </th>
                    <th scope="col">
                      В упаковке<small>штук</small>
                    </th>
                    <th scope="col">
                      Заказать<small>упаковок</small>
                    </th>
                    <th scope="col">
                      Цена, {currencySymbol}
                      <small>за 1 шт.</small>
                    </th>
                    <th scope="col">
                      Себестоимость<small>₽ за 1 шт.</small>
                    </th>
                    <th scope="col">
                      <span className="sr-only">Удалить</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {sorted.map((item) => {
                    const units = Number(item.packageCount) * Number(item.unitsPerPackage);
                    const selectedIndex = selected.indexOf(item);
                    const lineMissing = missingFields(item);
                    const estimate =
                      selectedIndex >= 0 && valid && preview?.key === requestBody
                        ? preview.lines[selectedIndex]
                        : undefined;
                    const preliminary = partialCost(item);
                    return (
                      <tr
                        key={item.id}
                        className={item.rowTouched ? "procurement-row-touched" : undefined}
                        onClick={() => markLineTouched(item.id)}
                      >
                        <td data-label="Название у поставщика">
                          <input
                            ref={(field) => setFirstField(item.id, field)}
                            aria-invalid={Boolean(item.rowTouched && !item.category.trim())}
                            value={item.category}
                            onChange={(event) =>
                              updateItem(item.id, { category: event.target.value })
                            }
                            aria-label="Название у поставщика"
                            placeholder="Например, Ficus lyrata"
                          />
                        </td>
                        <td data-label="Товар сайта">
                          <div className="procurement-composition-product-name">
                            {item.siteVariantId || item.sabyId ? (
                              <strong>{item.sabyName}</strong>
                            ) : (
                              <input
                                aria-invalid={Boolean(item.rowTouched && !item.sabyName.trim())}
                                aria-label="Название новой позиции"
                                value={item.sabyName}
                                onChange={(event) =>
                                  updateItem(item.id, { sabyName: event.target.value })
                                }
                                placeholder="Название растения"
                              />
                            )}
                          </div>
                          <div className="procurement-product-meta">
                            {item.recommendedQty > 0 && (
                              <small className="procurement-recommended">
                                Рекомендовано: {item.recommendedQty} шт.
                              </small>
                            )}
                            {item.sabyId && (
                              <small className="procurement-stock-note">
                                Остаток:{" "}
                                {sabyBalances[item.sabyId]
                                  ? `${sabyBalances[item.sabyId].balance} шт.`
                                  : "—"}
                              </small>
                            )}
                          </div>
                          {!item.potDiameterCm &&
                            !item.heightCm &&
                            (sabyBalances[item.sabyId]?.defaults?.length || 0) > 1 && (
                              <AdminProductSearch
                                label={`Размер для ${item.sabyName}`}
                                placeholder="Найти размер или артикул…"
                                value=""
                                options={sabyBalances[item.sabyId].defaults.map((value, index) => ({
                                  value: String(index),
                                  name:
                                    [
                                      value.potDiameterCm && `D${value.potDiameterCm}`,
                                      value.heightCm && `${value.heightCm} см`,
                                    ]
                                      .filter(Boolean)
                                      .join(" · ") || item.sabyName,
                                  detail: [
                                    value.article,
                                    value.unitPrice != null &&
                                      `${value.unitPrice} ${selectedSupplier?.defaultCurrency || ""}`,
                                  ]
                                    .filter(Boolean)
                                    .join(" · "),
                                  search: item.sabyName,
                                }))}
                                onChange={(selected) => {
                                  const value =
                                    sabyBalances[item.sabyId].defaults[Number(selected)];
                                  if (value)
                                    updateItem(item.id, {
                                      category: value.category,
                                      article: value.article || item.article,
                                      expectedUnitPrice: displayPrice(value.unitPrice),
                                      potDiameterCm: value.potDiameterCm?.toString() || "",
                                      heightCm: value.heightCm?.toString() || "",
                                      unitsPerPackage: String(value.unitsPerPackage),
                                    });
                                }}
                              />
                            )}
                        </td>
                        <td data-label="Артикул">
                          <input
                            aria-label="Артикул"
                            value={item.article}
                            onChange={(event) =>
                              updateItem(item.id, { article: event.target.value })
                            }
                            placeholder="Артикул"
                          />
                        </td>
                        <td data-label="Горшок · высота, см">
                          <div className="procurement-size-inputs">
                            <input
                              aria-label="Горшок, см"
                              type="text"
                              inputMode="decimal"
                              value={item.potDiameterCm}
                              placeholder="Диаметр, см"
                              onChange={(event) =>
                                updateItem(item.id, {
                                  potDiameterCm: draftNumber(event.target.value),
                                })
                              }
                            />
                            <input
                              aria-label="Высота, см"
                              type="text"
                              inputMode="decimal"
                              value={item.heightCm}
                              placeholder="Высота, см"
                              onChange={(event) =>
                                updateItem(item.id, { heightCm: draftNumber(event.target.value) })
                              }
                            />
                          </div>
                        </td>
                        <td className="procurement-pack-size-cell" data-label="В упаковке, штук">
                          <input
                            aria-label="Штук в упаковке"
                            title="Количество штук в одной упаковке поставщика"
                            type="text"
                            inputMode="numeric"
                            value={item.unitsPerPackage}
                            placeholder="Штук"
                            aria-invalid={Boolean(
                              item.rowTouched &&
                                (!Number.isInteger(Number(item.unitsPerPackage)) ||
                                  Number(item.unitsPerPackage) <= 0),
                            )}
                            onChange={(event) =>
                              updateItem(item.id, {
                                unitsPerPackage: draftNumber(event.target.value),
                              })
                            }
                          />
                        </td>
                        <td
                          className="procurement-order-quantity-cell"
                          data-label="Заказать, упаковок"
                        >
                          <input
                            aria-label="Количество упаковок"
                            title="Сколько упаковок заказать"
                            aria-describedby={`plan-quantity-${item.id}`}
                            type="text"
                            inputMode="numeric"
                            value={item.packageCount}
                            placeholder="Упаковок"
                            aria-invalid={Boolean(
                              item.rowTouched &&
                                (!Number.isInteger(Number(item.packageCount)) ||
                                  Number(item.packageCount) <= 0),
                            )}
                            onChange={(event) =>
                              updateItem(item.id, { packageCount: draftNumber(event.target.value) })
                            }
                          />
                          <output
                            id={`plan-quantity-${item.id}`}
                            className="procurement-line-quantity"
                          >
                            Итого {Number.isFinite(units) ? units : "—"} шт.
                          </output>
                        </td>
                        <td
                          className="procurement-composition-price-cell"
                          data-label={`Цена за 1 шт., ${currencySymbol}`}
                        >
                          <input
                            aria-invalid={Boolean(
                              item.rowTouched && !(decimalNumber(item.expectedUnitPrice) > 0),
                            )}
                            aria-label={isDomestic ? "Цена в рублях" : "Цена в евро"}
                            className="procurement-price-input"
                            type="text"
                            inputMode="decimal"
                            value={item.expectedUnitPrice}
                            placeholder="0,00"
                            onChange={(event) =>
                              updateItem(item.id, {
                                expectedUnitPrice: draftNumber(event.target.value),
                              })
                            }
                          />
                        </td>
                        <td
                          className="procurement-cost-cell"
                          data-label="Себестоимость за 1 шт., ₽"
                        >
                          {estimate ? (
                            <>
                              <strong>{money.format(estimate.cost)}</strong>
                              <small>Розница ≈ {money.format(estimate.retail)}</small>
                            </>
                          ) : preliminary !== null ? (
                            <>
                              <strong>{money.format(preliminary)}</strong>
                              <small>
                                {valid ? "Считаем…" : isDomestic ? "Оценка" : "Без доставки"}
                              </small>
                            </>
                          ) : (
                            <small>
                              {lineMissing.length
                                ? item.rowTouched
                                  ? `Заполните: ${lineMissing.join(", ")}`
                                  : "Заполните данные растения"
                                : "Укажите курс"}
                            </small>
                          )}
                        </td>
                        <td className="procurement-composition-remove-cell">
                          <button
                            className="table-action danger"
                            aria-label={`Удалить ${item.sabyName || "позицию"}`}
                            onClick={() =>
                              setItems((current) => {
                                const remaining = current.filter((line) => line.id !== item.id);
                                return remaining.length ? remaining : [makeLine()];
                              })
                            }
                          >
                            ×
                          </button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
            <p className="admin-hint">
              {isDomestic
                ? "Закупка в рублях. Строки вводятся вручную."
                : "Расчёт доставки по объёму и высоте. Плановая цена сохраняется в закупке."}
            </p>
            <div className="dialog-actions procurement-plan-footer">
              <div className="procurement-plan-total">
                <span>Сумма закупки</span>
                <strong>
                  {totalPurchaseEUR.toLocaleString("ru-RU", {
                    minimumFractionDigits: 2,
                    maximumFractionDigits: 2,
                  })}{" "}
                  {currencySymbol}
                </strong>
                <small>
                  {invalidItems.length
                    ? `Нужно проверить строк: ${invalidItems.length}`
                    : `${totalUnits} шт.`}
                </small>
              </div>
              <button onClick={() => void closePlan()}>Закрыть</button>
              <button
                className="primary"
                disabled={!supplierId || !valid || saving}
                onClick={() => setConfirmPlan(true)}
              >
                {saving ? "Сохраняем…" : "Зафиксировать заказ"}
              </button>
            </div>
          </>
        )}
        <aside
          hidden={!showRecommendations}
          className="procurement-recommendation-drawer"
          aria-label="Рекомендации к закупке"
        >
          <header>
            <div>
              <p className="eyebrow">Что добавить</p>
              <h3>Рекомендации</h3>
            </div>
            <button onClick={() => setShowRecommendations(false)} aria-label="Закрыть рекомендации">
              ×
            </button>
          </header>
          <label className="procurement-saby-search">
            <span>Добавить товар с сайта</span>
            <input
              value={sabyQuery}
              onChange={(event) => setSabyQuery(event.target.value)}
              placeholder="Название, код или артикул"
            />
          </label>
          <div className="procurement-recommendation-list">
            {sabyQuery.trim().length >= 2 ? (
              searchingSaby ? (
                <div className="procurement-plan-empty">
                  <span>Ищем в каталоге сайта…</span>
                </div>
              ) : sabyResults.length ? (
                sabyResults.map((item) => (
                  <article key={item.variantId} className="procurement-saby-result">
                    <div>
                      <div className="procurement-saby-title">
                        <strong>{item.name}</strong>
                        {item.supplierLinked && <span>Инвойсы Голландии</span>}
                      </div>
                      <b className="procurement-saby-code">
                        {item.code || item.article || item.sabyId}
                      </b>
                      <div className="procurement-recommendation-metrics">
                        <span>Остаток {item.balance}</span>
                      </div>
                      <small className="procurement-channel-sales">
                        Продажи и рекомендация подтянутся после добавления товара.
                      </small>
                    </div>
                    <button className="admin-primary" onClick={() => addSiteProduct(item)}>
                      + Добавить
                    </button>
                  </article>
                ))
              ) : (
                <div className="procurement-plan-empty">
                  <strong>Товар не найден</strong>
                  <span>Проверьте название или артикул на сайте.</span>
                </div>
              )
            ) : availableRecommendations.length ? (
              availableRecommendations.map((item) => (
                <article key={item.sabyId}>
                  <div>
                    <strong>{item.name}</strong>
                    <div className="procurement-recommendation-metrics">
                      <span>Рекомендовано {item.suggestedQty}</span>
                      <span>Остаток {item.balance}</span>
                      <span>Продано {item.totalSales}</span>
                    </div>
                  </div>
                  <button className="admin-primary" onClick={() => addRecommendation(item)}>
                    + Добавить
                  </button>
                </article>
              ))
            ) : null}
          </div>
        </aside>
      </div>
      {confirmPlan && (
        <ConfirmDialog
          title="Зафиксировать заказ поставщику?"
          text={
            <>
              <p>
                {title} · {selectedSupplier?.name}
              </p>
              <p>
                {quantityLabel(selected.length)}, {totalUnits} шт.,{" "}
                {totalPurchaseEUR.toLocaleString("ru-RU")} {currencySymbol}.
              </p>
              <p>
                Закупка перейдёт в статус «Заказано». Состав и плановая цена сохранятся. После этого
                загрузите инвойс для сверки. Это действие не отправляет заказ поставщику — передайте
                его самостоятельно.
              </p>
            </>
          }
          confirmLabel="Зафиксировать заказ"
          busy={saving}
          onCancel={() => setConfirmPlan(false)}
          onConfirm={() => void save()}
        />
      )}
    </>
  );
}

export function ProcurementOrderDetailDialog({
  orderId,
  initialSection,
  documents = [],
  settings,
  canDelete,
  onClose,
  onSaved,
  onError: externalError,
}: {
  orderId: number;
  initialSection?: "lines" | "documents" | "costs";
  documents?: ProcurementDocument[];
  settings?: ProcurementSettings;
  canDelete: boolean;
  onClose: () => void;
  onSaved: () => void;
  onError: (value: string) => void;
}) {
  const {
    error: dialogError,
    errorRef,
    notify: onError,
    clear: clearError,
  } = useProcurementError(externalError);
  const dialogRef = useProcurementDialog(onClose);
  const [lineQuery, setLineQuery] = useState("");
  const [lineWindow, setLineWindow] = useState({ scope: "", count: 5 });
  const [batchWindows, setBatchWindows] = useState<Record<number, number>>({});
  const [selectedLineFilter, setLineFilter] = useState<string>();
  const [orderSection, setOrderSection] = useState<"lines" | "documents" | "costs" | "receipt">(
    () => initialSection ?? (window.location.hash === "#procurement-prices" ? "costs" : "lines"),
  );
  const [rowPricesVisible, setRowPricesVisible] = useState<boolean>();
  const lineTabsID = useId();
  const lineTabsRef = useRef<HTMLDivElement>(null);
  const [detail, setDetail] = useState<ProcurementOrderDetail | null>(null);
  const [publicationNotices, setPublicationNotices] = useState<Record<string, PublicationNotice>>(
    {},
  );
  const [saving, setSaving] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [arrivalDate, setArrivalDate] = useState<string | null>(null);
  const [pairingLineID, setPairingLineID] = useState<number | null>(null);
  const [creatingCard, setCreatingCard] = useState<ProcurementOrderLine | null>(null);
  const [sabyLocation, setSabyLocation] = useState({ category: "", folder: "" });
  const [matchingLine, setMatchingLine] = useState<ProcurementOrderLine | null>(null);
  const [pricingLine, setPricingLine] = useState<ProcurementOrderLine | null>(null);
  const [receivingLine, setReceivingLine] = useState<ProcurementOrderLine | null>(null);
  const [lineEditor, setLineEditor] = useState<{
    line: ProcurementOrderLine;
    kind: "loadUnit" | "dimensions" | "estimate" | "comparison" | "exclusion";
  } | null>(null);
  const [costs, setCosts] = useState({
    exchangeRate: 0,
    deliveryToMoscowRub: 0,
    deliveryToRyazanRub: 0,
    additionalCostsRub: 0,
  });
  const openOrderSection = (section: typeof orderSection) => {
    setOrderSection(section);
    window.requestAnimationFrame(() => {
      dialogRef.current
        ?.querySelector<HTMLButtonElement>(
          `.procurement-order-sections button[aria-pressed="true"]`,
        )
        ?.focus();
    });
  };
  const load = useCallback(
    (preserveCosts = false, signal?: AbortSignal) =>
      api<ProcurementOrderDetail>(`/api/v1/admin/procurement/orders/${orderId}`, { signal })
        .then((item) => {
          if (signal?.aborted) return;
          setDetail(normalizeProcurementOrderDetail(item));
          if (!preserveCosts)
            setCosts({
              exchangeRate: item.costs.exchangeRate || (item.order.currency === "RUB" ? 1 : 0),
              deliveryToMoscowRub:
                item.costs.deliveryToMoscowRub ||
                item.costs.trolleyCostRub * item.validation.trolleyCount,
              deliveryToRyazanRub: item.costs.deliveryToRyazanRub,
              additionalCostsRub: item.costs.additionalCostsRub || 0,
            });
        })
        .catch((error) => {
          if (!signal?.aborted) onError((error as Error).message);
        }),
    [orderId, onError],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => {
    if (!detail?.batches.some((batch) => batch.status === "processing")) return;
    const timer = window.setTimeout(() => void load(), 4000);
    return () => window.clearTimeout(timer);
  }, [detail, load]);
  useEffect(() => {
    if (saving || (orderSection !== "costs" && detail?.order.status !== "ready_to_receive")) return;
    let request: AbortController | undefined;
    const refreshOrder = () => {
      if (document.visibilityState !== "visible") return;
      request?.abort();
      request = new AbortController();
      void load(true, request.signal);
    };
    window.addEventListener("focus", refreshOrder);
    return () => {
      request?.abort();
      window.removeEventListener("focus", refreshOrder);
    };
  }, [orderSection, detail?.order.status, saving, load]);
  const calculate = async () => {
    setSaving(true);
    try {
      const item = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/orders/${orderId}/calculate`,
        { method: "POST", body: JSON.stringify(costs) },
      );
      setDetail(normalizeProcurementOrderDetail(item));
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const downloadSabyPrices = async () => {
    if (!detail) return;
    const bySaby = new Map<string, number>();
    for (const line of detail.lines) {
      if (
        line.canonicalVariantId ||
        line.matchStatus !== "confirmed" ||
        line.invoiceExcluded ||
        line.reconciliationStatus === "superseded" ||
        !line.sabyId ||
        !line.proposedRetailRub ||
        line.receivingMode !== "catalog"
      )
        continue;
      bySaby.set(line.sabyId, Math.max(bySaby.get(line.sabyId) ?? 0, line.proposedRetailRub));
    }
    const firstPrices = [...bySaby].map(([sabyId, priceRub]) => ({ sabyId, priceRub }));
    const response = await fetch(`/api/v1/admin/procurement/orders/${orderId}/saby-prices.xlsx`, {
      credentials: "same-origin",
      cache: "no-store",
      ...(firstPrices.length
        ? {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ firstPrices }),
          }
        : {}),
    });
    if (!response.ok) {
      const result = (await response.json().catch(() => ({}))) as { error?: string };
      throw new Error(result.error || "Не удалось сформировать XLSX для Saby");
    }
    const blob = await response.blob();
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download =
      response.headers.get("Content-Disposition")?.match(/filename="([^"]+)"/)?.[1] ||
      `saby-prices-${orderId}.xlsx`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };
  const downloadReceivingPDF = async (measurements = false) => {
    const response = await fetch(
      `/api/v1/admin/procurement/orders/${orderId}/receiving.pdf${measurements ? "?mode=measurements" : ""}`,
      {
        credentials: "same-origin",
        cache: "no-store",
      },
    );
    if (!response.ok) {
      const result = (await response.json().catch(() => ({}))) as { error?: string };
      throw new Error(result.error || "Не удалось сформировать PDF приёмки");
    }
    const blob = await response.blob();
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download =
      response.headers.get("Content-Disposition")?.match(/filename="([^"]+)"/)?.[1] ||
      `receiving-${orderId}.pdf`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };
  const prepareReceipt = async (kind: "receipt" | "mix_receipt") => {
    setSaving(true);
    try {
      await api(`/api/v1/admin/procurement/orders/${orderId}/batches`, {
        method: "POST",
        body: JSON.stringify({ kind, channels: [] }),
      });
      await load(true);
      window.requestAnimationFrame(() => {
        const history = document.getElementById(
          kind === "mix_receipt" ? "procurement-mix-receipt" : "procurement-action-history",
        );
        history?.focus();
        history?.scrollIntoView({ block: "start" });
      });
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const publishChanges = async (channel: string) => {
    const name = channel === "saby_price" ? "СБИС" : channelLabel(channel);
    const previousBatchId = detail?.batches[0]?.id ?? 0;
    const note = (text: string, error = false, batchId?: number) =>
      setPublicationNotices((current) => ({
        ...current,
        [channel]: { text: `${name} · ${text}`, error, batchId, previousBatchId },
      }));
    setSaving(true);
    note("Выгружаем…");
    try {
      if (channel === "saby_price") {
        await downloadSabyPrices();
        note("Файл XLSX сохранён. Импортируйте его в СБИС.");
        return;
      }
      const { batch: draft } = await api<{ batch: ProcurementActionBatch }>(
        `/api/v1/admin/procurement/orders/${orderId}/batches`,
        {
          method: "POST",
          body: JSON.stringify({ kind: "prices", channels: [channel] }),
        },
      );
      const { batch } = await api<{ batch: ProcurementActionBatch }>(
        `/api/v1/admin/procurement/batches/${draft.id}/approve`,
        { method: "POST" },
      );
      if (channel === "site") {
        note("Изменения применены. Автоматические цены площадок поставлены на сверку.");
      } else {
        note(
          batch.items.length ? "Запрос на выгрузку цен принят." : "Выгрузка цен не требуется.",
          false,
          batch.id,
        );
      }
      await load(true);
      onSaved();
    } catch (error) {
      const failure = error as Error & { userMessage?: string };
      note(failure.userMessage || failure.message, true);
      await load(true);
    } finally {
      setSaving(false);
    }
  };
  const approve = async (batch: ProcurementActionBatch) => {
    if (
      !window.confirm(
        batch.kind === "prices"
          ? "Подтвердить этот список и подготовить изменения только в выбранных каналах?"
          : "Подтвердить состав поступления?",
      )
    )
      return;
    setSaving(true);
    try {
      await api(`/api/v1/admin/procurement/batches/${batch.id}/approve`, { method: "POST" });
      await load();
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const recheckReceipt = async (batch: ProcurementActionBatch) => {
    setSaving(true);
    try {
      await api(`/api/v1/admin/procurement/batches/${batch.id}/recheck-receipt`, {
        method: "POST",
      });
      clearError();
      await load(true);
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const retry = async (batch: ProcurementActionBatch) => {
    setSaving(true);
    try {
      await api(`/api/v1/admin/procurement/batches/${batch.id}/retry`, { method: "POST" });
      await load();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const editLine = (line: ProcurementOrderLine) => setLineEditor({ line, kind: "dimensions" });
  const acceptMismatch = (line: ProcurementOrderLine) =>
    setLineEditor({ line, kind: "comparison" });
  const setInvoiceExcluded = async (line: ProcurementOrderLine, excluded: boolean) => {
    if (excluded) {
      setLineEditor({ line, kind: "exclusion" });
      return;
    }
    setSaving(true);
    try {
      const item = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/order-lines/${line.id}`,
        { method: "PATCH", body: JSON.stringify({ invoiceExcluded: false, exclusionReason: "" }) },
      );
      setDetail(normalizeProcurementOrderDetail(item));
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const acceptAllChanged = async () => {
    if (!detail) return;
    const lines = detail.lines.filter(
      (line) =>
        line.reconciliationStatus === "changed" &&
        line.comparisonMismatch &&
        !line.comparisonAccepted &&
        !line.invoiceExcluded,
    );
    if (
      !lines.length ||
      !window.confirm(
        `Принять все изменения по цене/количеству: ${lines.length}? Несопоставленные и отсутствующие позиции сюда не входят.`,
      )
    )
      return;
    setSaving(true);
    try {
      await Promise.all(
        lines.map((line) =>
          api(`/api/v1/admin/procurement/order-lines/${line.id}`, {
            method: "PATCH",
            body: JSON.stringify({
              acceptComparison: true,
              comparisonNote: "Массово принято в сверке закупки",
            }),
          }),
        ),
      );
      await load();
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const matchInvoiceLines = async (
    plannedLine: ProcurementOrderLine,
    invoiceLines: ProcurementOrderLine[],
  ) => {
    setSaving(true);
    try {
      const item = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/order-lines/${plannedLine.id}`,
        {
          method: "PATCH",
          body: JSON.stringify({ invoiceLineIds: invoiceLines.map((line) => line.id) }),
        },
      );
      const refreshed = normalizeProcurementOrderDetail(item);
      setDetail(refreshed);
      setPairingLineID(null);
      const paired = refreshed.lines.find((line) => line.id === plannedLine.id);
      if (paired && !paired.canonicalVariantId) {
        setLineFilter("decisions");
        setLineQuery("");
        setMatchingLine(paired);
      }
      onSaved();
    } finally {
      setSaving(false);
    }
  };
  const matchInvoiceLine = async (
    plannedLine: ProcurementOrderLine,
    invoiceLine: ProcurementOrderLine,
  ) => {
    setSaving(true);
    try {
      const item = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/order-lines/${plannedLine.id}`,
        { method: "PATCH", body: JSON.stringify({ invoiceLineId: invoiceLine.id }) },
      );
      setDetail(normalizeProcurementOrderDetail(item));
      setPairingLineID(null);
      onSaved();
    } finally {
      setSaving(false);
    }
  };
  const removeMissingLine = async (line: ProcurementOrderLine) => {
    setSaving(true);
    try {
      const item = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/order-lines/${line.id}`,
        {
          method: "PATCH",
          body: JSON.stringify({
            invoiceExcluded: true,
            exclusionReason: "Нет в инвойсе поставщика",
          }),
        },
      );
      setDetail(normalizeProcurementOrderDetail(item));
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const setStatus = async (status: "received" | "cancelled" | "review", force = false) => {
    const restoring = status === "review" && detail?.order.status === "cancelled";
    const confirmation = force
      ? "Принудительно завершить закупку? CRM не будет ждать подтверждения проведения из СБИС. Используйте это только если поступление уже действительно проведено."
      : status === "received"
        ? "Завершить приёмку и выполнить клиентские заявки?"
        : status === "cancelled"
          ? "Отменить закупку? Заявки вернутся в открытые."
          : restoring
            ? "Вернуть отменённую закупку в работу? Она откроется на этапе проверки, а старые действия останутся в истории."
            : "Вернуть закупку на проверку? Активные действия будут отменены и останутся в истории.";
    if (!window.confirm(confirmation)) return;
    setSaving(true);
    try {
      const note = force
        ? "Закупка завершена вручную оператором без автоматического подтверждения СБИС"
        : "";
      const item = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/orders/${orderId}/status`,
        { method: "PATCH", body: JSON.stringify({ status, force, note }) },
      );
      setDetail(normalizeProcurementOrderDetail(item));
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const remove = async () => {
    if (
      !window.confirm(
        "Удалить отменённую закупку вместе с загруженным PDF? После этого тот же файл можно будет загрузить заново.",
      )
    )
      return;
    setSaving(true);
    try {
      await api(`/api/v1/admin/procurement/orders/${orderId}`, { method: "DELETE" });
      onSaved();
      onClose();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const saveArrivalDate = async () => {
    if (arrivalDate === null) return;
    setSaving(true);
    try {
      const item = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/orders/${orderId}/status`,
        { method: "PATCH", body: JSON.stringify({ expectedArrivalDate: arrivalDate }) },
      );
      setDetail(normalizeProcurementOrderDetail(item));
      setArrivalDate(null);
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const uploadInvoice = async (file: File | null) => {
    if (!file || !detail) return;
    setUploading(true);
    try {
      await validateProcurementPDF(file);
      const body = new FormData();
      body.append("supplierId", String(detail.order.supplierId));
      body.append("orderId", String(orderId));
      if (arrivalDate) body.append("expectedArrivalDate", arrivalDate);
      body.append("file", file);
      const result = await uploadProcurementPDF<{ duplicate: boolean; order: ProcurementOrder }>(
        body,
      );
      if (result.duplicate)
        throw new Error(
          `Этот PDF уже загружен в закупку ${result.order.orderNumber || `№${result.order.id}`}.`,
        );
      setArrivalDate(null);
      await load();
      openOrderSection("lines");
      setLineFilter(undefined);
      setLineQuery("");
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setUploading(false);
    }
  };
  const currentFailures = detail ? currentActionFailures(detail.batches) : [];
  const failureChannels = [...new Set(currentFailures.map((item) => channelLabel(item.channel)))];
  const closed = detail ? ["received", "cancelled"].includes(detail.order.status) : false;
  const isInvoicePlant = (line: ProcurementOrderLine) =>
    !line.invoiceExcluded && (line.invoicedQuantity ?? 0) > 0 && line.matchStatus !== "ignored";
  const needsSiteCard = (line: ProcurementOrderLine) =>
    isInvoicePlant(line) &&
    (!line.receivingMode || line.receivingMode === "catalog") &&
    !line.canonicalVariantId;
  const supplierDimensionsChanged = (line: ProcurementOrderLine) => {
    if (!isInvoicePlant(line) || line.orderedQuantity <= 0 || line.dimensionsReviewed) return false;
    const differs = (plan?: number, invoice?: number) =>
      plan != null && invoice != null && Math.abs(plan - invoice) > 0.05;
    return (
      differs(line.potDiameterCm, line.matchAlias?.potDiameterCm) ||
      differs(line.heightCm, line.matchAlias?.heightCm)
    );
  };
  const blockers = detail?.validation.blockers || [];
  const needsInvoice = blockers.includes("Не загружен инвойс или счёт");
  const invoiceTotalMismatch = blockers.includes("Итог документа не совпадает с суммой строк");
  const isReviewing = Boolean(detail && !closed && !needsInvoice);
  const showRowPrices =
    rowPricesVisible ?? (!isReviewing || detail?.order.status === "ready_to_receive");
  const needsLoadUnit = (line: ProcurementOrderLine) =>
    Boolean(detail?.validation.missingLoadUnits) && !/^\d+$/.test(line.loadUnit?.trim());
  const needsCalculationData = (line: ProcurementOrderLine) =>
    isReviewing && Boolean(invoiceIssue(line, detail?.validation));
  const matchesSearch = (line: ProcurementOrderLine) =>
    `${line.rawName} ${line.catalogueName || line.sabyName} ${line.supplierArticle} ${line.invoiceRawName}`
      .toLocaleLowerCase("ru")
      .includes(lineQuery.toLocaleLowerCase("ru"));
  const pendingInvoiceLines =
    detail?.lines.filter(
      (line) =>
        line.reconciliationStatus === "added" && !line.comparisonAccepted && !line.invoiceExcluded,
    ) || [];
  const freeInvoiceLines = (detail?.lines || []).filter(
    (line) =>
      line.reconciliationStatus === "added" &&
      !line.invoiceExcluded &&
      (!line.receivingMode || line.receivingMode === "catalog") &&
      line.invoicedQuantity != null,
  );
  const pendingInvoiceIDs = new Set(pendingInvoiceLines.map((line) => line.id));
  const purchaseLines = detail?.lines.filter((line) => !pendingInvoiceIDs.has(line.id)) || [];
  const matchesFilter = (line: ProcurementOrderLine, filter: string) =>
    filter === "all" ||
    (filter === "calculation_data"
      ? needsCalculationData(line)
      : filter === "unmatched"
        ? needsSiteCard(line)
        : filter === "changed"
          ? !line.invoiceExcluded &&
            line.reconciliationStatus === "changed" &&
            line.comparisonMismatch &&
            !line.comparisonAccepted
          : filter === "receiving_awaiting_catalog"
            ? !line.invoiceExcluded && line.receivingMode === "awaiting_catalog"
            : !line.invoiceExcluded && line.reconciliationStatus === filter);
  const decisionFor = (line: ProcurementOrderLine) => {
    if (line.invoiceExcluded) return "";
    if (line.reconciliationStatus === "missing") return "missing";
    if (pendingInvoiceIDs.has(line.id)) return "invoice_only";
    if (needsSiteCard(line) || line.receivingMode === "awaiting_catalog") return "unmatched";
    if (matchesFilter(line, "changed")) return "changed";
    if (needsCalculationData(line)) return "calculation_data";
    return "";
  };
  const outstanding = (detail?.lines || []).filter((line) => decisionFor(line));
  const unpaired = outstanding.filter((l) => ["missing", "invoice_only"].includes(decisionFor(l)));
  const decisions = unpaired.length ? unpaired : outstanding;
  const suggestions = invoiceSuggestions(unpaired);
  const suggestedIDs = new Set(suggestions.flatMap((p) => [p.plan.id, p.invoice.id]));
  const confirmPairs = async (pairs: InvoiceSuggestion[]) => {
    setSaving(true);
    let count = 0;
    try {
      for (const { plan, invoice } of pairs) {
        const updated = await api<ProcurementOrderDetail>(
          `/api/v1/admin/procurement/order-lines/${plan.id}`,
          {
            method: "PATCH",
            body: JSON.stringify({ invoiceLineIds: [invoice.id], confirmSuggestedPair: true }),
          },
        );
        setDetail(normalizeProcurementOrderDetail(updated));
        count++;
      }
    } catch (error) {
      await load(true);
      onError(`Подтверждено пар: ${count} из ${pairs.length}. ${(error as Error).message}`);
    } finally {
      setSaving(false);
      onSaved();
    }
  };
  const linesForFilter = (filter: string): ProcurementOrderLine[] =>
    filter === "decisions"
      ? decisions
      : filter === "invoice_only"
        ? pendingInvoiceLines
        : filter === "all"
          ? [...purchaseLines, ...pendingInvoiceLines]
          : purchaseLines.filter((line) => matchesFilter(line, filter));
  const reviewGroups = [
    {
      value: "missing",
      label: "Только в закупке",
      hint:
        freeInvoiceLines.length > 0
          ? "Выберите строку инвойса или удалите позицию крестиком, если поставщик её не отправил."
          : "Удалите крестиком позиции, которых нет в инвойсе.",
    },
    {
      value: "invoice_only",
      label: "Только в инвойсе",
      hint:
        linesForFilter("missing").length > 0
          ? "Выберите карточку сайта или создайте новую. Если растение уже было в плане, свяжите его во вкладке «Только в закупке»."
          : "Для каждой позиции выберите существующую карточку сайта или создайте новую.",
    },
    {
      value: "changed",
      label: "Изменения поставщика",
      hint: "Сверьте изменения количества и закупочной цены.",
    },
    {
      value: "unmatched",
      label: "Без карточки сайта",
      hint: "Выберите карточку сайта или укажите другой способ приёмки.",
    },
    {
      value: "calculation_data",
      label: "Данные инвойса",
      hint: "Откройте строку, чтобы заполнить недостающие данные для расчёта.",
    },
    { value: "receiving_awaiting_catalog", label: "Выбрать карточки" },
  ].map((group) => ({ ...group, count: linesForFilter(group.value).length }));
  const nextReview = isReviewing && reviewGroups.find((group) => group.hint && group.count > 0);
  const lineFilter = selectedLineFilter ?? (isReviewing && decisions.length ? "decisions" : "all");
  const missingInvoiceView = lineFilter === "missing";
  useEffect(() => {
    if (orderSection !== "lines") return;
    const tabs = lineTabsRef.current;
    const activeTab = tabs?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
    if (!tabs || !activeTab || tabs.scrollWidth <= tabs.clientWidth) return;
    const strip = tabs.getBoundingClientRect();
    const selected = activeTab.getBoundingClientRect();
    if (selected.left < strip.left) tabs.scrollBy({ left: selected.left - strip.left });
    if (selected.right > strip.right) tabs.scrollBy({ left: selected.right - strip.right });
  }, [lineFilter, orderSection]);
  const activeReview = reviewGroups.find((group) => group.value === lineFilter && group.count > 0);
  const lineTabs = [
    ...(isReviewing
      ? [{ value: "decisions", label: "Требуют решения", count: decisions.length }]
      : []),
    { value: "all", label: "Все", count: linesForFilter("all").length },
    ...reviewGroups.filter((group) => group.count > 0 || lineFilter === group.value),
  ];
  const otherBlockers = blockers.filter(
    (blocker) =>
      blocker !== "Не загружен инвойс или счёт" &&
      !blocker.startsWith("Не сопоставлены позиции:") &&
      !blocker.startsWith("Не выбраны товары СБИС:") &&
      !blocker.startsWith("Проверьте размеры растений:") &&
      !blocker.startsWith("Не заполнены размеры:"),
  );
  const filteredLines = linesForFilter(lineFilter).filter(matchesSearch);
  const visibleInvoiceLines = filteredLines.filter((line) => pendingInvoiceIDs.has(line.id));
  const visibleLines = filteredLines.filter((line) => !pendingInvoiceIDs.has(line.id));
  const shownLines =
    lineFilter === "decisions"
      ? filteredLines.filter((l) => !suggestedIDs.has(l.id)).length
      : visibleLines.length + visibleInvoiceLines.length;
  const lineScope = JSON.stringify([orderId, lineFilter, lineQuery]);
  const lineLimit = lineWindow.scope === lineScope ? lineWindow.count : 5;
  const inDecisions = lineFilter === "decisions";
  const pagedLines = inDecisions ? [] : visibleLines.slice(0, lineLimit);
  const pagedInvoiceLines = inDecisions
    ? []
    : visibleInvoiceLines.slice(0, Math.max(0, lineLimit - pagedLines.length));
  const looseDecisions = inDecisions ? filteredLines.filter((l) => !suggestedIDs.has(l.id)) : [];
  const visibleSuggestions = suggestions.filter(
    (p) => matchesSearch(p.plan) || matchesSearch(p.invoice),
  );
  const decisionPage = looseDecisions.slice(0, lineLimit);
  const displayedLines = pagedLines.length + pagedInvoiceLines.length + decisionPage.length;
  const selectLineTab = (value: string) => {
    setLineQuery("");
    setLineFilter(value);
    setLineWindow({ scope: "", count: 5 });
  };
  const focusLineTab = () => {
    window.requestAnimationFrame(() => {
      const tab = lineTabsRef.current?.querySelector<HTMLElement>(
        '[role="tab"][aria-selected="true"]',
      );
      const target = tab?.closest("details:not([open])")?.querySelector("summary") ?? tab;
      (target as HTMLElement | null)?.focus();
      target?.scrollIntoView({ block: "nearest" });
    });
  };
  const changedLines = linesForFilter("changed").filter(
    (line) =>
      line.reconciliationStatus === "changed" &&
      line.comparisonMismatch &&
      !line.comparisonAccepted,
  );
  const pairingLine =
    pairingLineID == null ? null : detail?.lines.find((line) => line.id === pairingLineID) || null;
  const invoicePairCandidates =
    detail?.lines.filter(
      (line) =>
        line.id !== pairingLineID &&
        (!line.receivingMode || line.receivingMode === "catalog") &&
        !line.invoiceExcluded &&
        line.reconciliationStatus !== "superseded" &&
        line.invoicedQuantity != null &&
        ((line.reconciliationStatus === "added" &&
          (!line.comparisonAccepted || pairingLine?.reconciliationStatus === "missing")) ||
          (line.orderedQuantity > 0 && ["matched", "changed"].includes(line.reconciliationStatus))),
    ) || [];
  const receiptDocument = (kind: "receipt" | "mix_receipt") =>
    detail?.batches.find((batch) => batch.kind === kind && batch.status !== "cancelled") ??
    detail?.batches.find(
      (batch) =>
        batch.kind === kind &&
        batch.items.some(
          (item) =>
            item.channel === "saby_receipt" &&
            (item.externalOperationId || (item.attempts ?? 0) > 0),
        ),
    );
  const mainReceipt = receiptDocument("receipt");
  const mixReceipt = receiptDocument("mix_receipt");
  const mixDocument =
    mixReceipt ??
    (mainReceipt?.items.some((item) => item.channel === "saby_receipt" && !item.receiptScope)
      ? mainReceipt
      : undefined);
  const renderBatch = (batch: ProcurementActionBatch) => (
    <section className="procurement-batch" key={batch.id}>
      <div className="admin-block-heading">
        <div>
          <p className="eyebrow">{batch.kind === "prices" ? "Цены" : "Поступление"}</p>
          <h3>
            {batch.kind === "prices"
              ? `Изменение цены · ${channelLabel(batch.items[0]?.channel || "site")}`
              : batch.kind === "mix_receipt"
                ? "Поступление миксов в СБИС"
                : "Поступление СБИС"}
          </h3>
        </div>
        <span className="admin-pill">
          {batch.kind !== "prices" && batch.status === "draft"
            ? "Подготовлено"
            : batchStatusLabel(batch.status)}
        </span>
      </div>
      <div className="procurement-batch-list">
        {batchDisplayRows(batch)
          .slice(0, batchWindows[batch.id] || 5)
          .map((row) => (
            <article key={row.key}>
              <div className="procurement-batch-product">
                <strong>{row.productName}</strong>
                {row.productCode && <small>Главный код: {row.productCode}</small>}
              </div>
              <div>
                <small>Канал</small>
                <span>{channelLabel(row.item.channel)}</span>
                {(row.item.displayArticle || row.item.externalArticle) &&
                  !row.item.previewLines?.length && (
                    <small>{row.item.displayArticle || row.item.externalArticle}</small>
                  )}
              </div>
              <div>
                <small>{row.quantity == null ? "Было → станет" : "Остаток: было → станет"}</small>
                <span>
                  {row.quantity == null
                    ? `${row.oldValue == null ? "Не получено" : money.format(row.oldValue)} → ${money.format(row.newValue)}`
                    : `${row.oldBalance ?? 0} → ${row.newBalance ?? row.quantity}`}
                </span>
                {row.quantity != null && <small>Поступление: +{row.quantity}</small>}
                {row.item.compareAtValue && row.item.compareAtValue > row.newValue ? (
                  <small>до скидки {money.format(row.item.compareAtValue)}</small>
                ) : null}
              </div>
              {row.showStatus && (
                <div className="procurement-action-status">{actionStatus(row.item)}</div>
              )}
            </article>
          ))}
      </div>
      {batchDisplayRows(batch).length > (batchWindows[batch.id] || 5) && (
        <div className="dialog-actions">
          <span>
            Показано {Math.min(batchWindows[batch.id] || 5, batchDisplayRows(batch).length)} из{" "}
            {batchDisplayRows(batch).length}
          </span>
          <button
            aria-label={`Показать ещё строки пакета ${batch.id}`}
            onClick={() =>
              setBatchWindows((current) => ({
                ...current,
                [batch.id]: (current[batch.id] || 5) + 5,
              }))
            }
          >
            Показать ещё
          </button>
          <button
            type="button"
            onClick={() =>
              setBatchWindows((current) => ({
                ...current,
                [batch.id]: batchDisplayRows(batch).length,
              }))
            }
          >
            Раскрыть всё
          </button>
        </div>
      )}
      {batch.status === "draft" && (
        <div className="dialog-actions">
          <button
            className="primary"
            disabled={(closed && !batch.unified) || saving || !batch.items.length}
            onClick={() => void approve(batch)}
          >
            {batch.kind !== "prices"
              ? "Создать поступление в СБИС"
              : `Подтвердить ${batchDisplayRows(batch).length} строк`}
          </button>
        </div>
      )}
      {batch.kind !== "prices" &&
        !closed &&
        batch.items.some(
          (item) =>
            item.channel === "saby_receipt" &&
            /^\d+$/.test(item.externalOperationId || "") &&
            item.externalUrl &&
            item.status !== "completed",
        ) && (
          <div className="dialog-actions">
            <button
              disabled={saving || batch.status === "processing"}
              onClick={() => void recheckReceipt(batch)}
            >
              Проверить проведение в СБИС
            </button>
            <small>Проверяется существующий документ. Новое поступление не создаётся.</small>
          </div>
        )}
      {batch.status !== "cancelled" &&
        batch.items.some(
          (item) =>
            item.channel === "saby_receipt" &&
            currentFailures.some((failure) => failure.id === item.id),
        ) && (
          <p className="procurement-warning">
            Проверка поступления СБИС завершилась ошибкой. Сверьте документ и повторно проверьте его
            проведение. Повторная отправка товаров заблокирована.
          </p>
        )}
      {!batch.items.some((item) => item.channel === "saby_receipt" && item.status === "failed") &&
        batch.status !== "cancelled" &&
        batch.items.some((item) => currentFailures.some((failure) => failure.id === item.id)) && (
          <div className="dialog-actions">
            <button disabled={closed || saving} onClick={() => void retry(batch)}>
              Повторить ошибки
            </button>
          </div>
        )}
    </section>
  );
  return (
    <>
      <button
        tabIndex={-1}
        className="admin-dialog-backdrop"
        aria-label="Закрыть"
        onClick={onClose}
      />
      <div
        className="admin-dialog procurement-order-dialog"
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="order-detail-title"
      >
        <header>
          <div>
            <p className="eyebrow">Закупка</p>
            <h2 id="order-detail-title">{`Закупка № ${orderId}`}</h2>
          </div>
          <button onClick={onClose} aria-label="Закрыть">
            ×
          </button>
        </header>
        {dialogError && (
          <div ref={errorRef} tabIndex={-1} className="procurement-dialog-error" role="alert">
            <strong>Не удалось выполнить действие</strong>
            <span>{dialogError}</span>
            <button aria-label="Закрыть сообщение об ошибке" onClick={clearError}>
              ×
            </button>
          </div>
        )}
        {!detail ? (
          <div className="procurement-zero">Загружаем строки…</div>
        ) : (
          <div className="procurement-order-body">
            <div className="procurement-order-summary">
              <strong>{detail.order.supplierName}</strong>
              {(detail.order.title || detail.order.orderNumber) && (
                <span>{detail.order.title || detail.order.orderNumber}</span>
              )}
              {detail.order.status !== "review" && (
                <span>
                  {detail.order.status === "received"
                    ? "Завершено"
                    : procurementStatusLabels[detail.order.status] || detail.order.status}
                </span>
              )}
              {detail.order.expectedArrivalDate && (
                <span>
                  Ожидается {detail.order.expectedArrivalDate.split("-").reverse().join(".")}
                </span>
              )}
              <span>
                {quantityLabel(detail.order.lines)} · {detail.order.units} шт.
              </span>
              <strong>
                {detail.order.total.toLocaleString("ru-RU", {
                  style: "currency",
                  currency: detail.order.currency,
                })}
              </strong>
            </div>
            {orderSection !== "costs" &&
              detail.order.status !== "cancelled" &&
              currentFailures.length > 0 && (
                <div className="procurement-checklist blocked" role="alert">
                  <strong>Не выполнены действия: {failureChannels.join(", ")}</strong>
                  <p>
                    Состояние закупки и результат каждого канала проверяются отдельно. Откройте
                    журнал, чтобы увидеть причину и результат последней попытки.
                  </p>
                  <button
                    onClick={() => {
                      setOrderSection("lines");
                      window.requestAnimationFrame(() => {
                        const history = document.getElementById("procurement-action-history");
                        history?.scrollIntoView({ block: "start", behavior: "smooth" });
                        history?.focus();
                      });
                    }}
                  >
                    Перейти к действиям по каналам
                  </button>
                </div>
              )}
            <nav className="procurement-order-sections" aria-label="Разделы закупки">
              <button
                type="button"
                aria-pressed={orderSection === "lines"}
                onClick={() => {
                  setOrderSection("lines");
                }}
              >
                {closed ? "Состав" : "Сверка"}
              </button>
              <button
                type="button"
                aria-pressed={orderSection === "documents"}
                onClick={() => setOrderSection("documents")}
              >
                Документы
              </button>
              <button
                type="button"
                aria-pressed={orderSection === "costs"}
                onClick={() => setOrderSection("costs")}
              >
                Расчёт и цены
              </button>
              {detail.order.status !== "cancelled" && detail.lines.some(isInvoicePlant) && (
                <button
                  aria-pressed={orderSection === "receipt"}
                  onClick={() => setOrderSection("receipt")}
                >
                  Приёмка
                </button>
              )}
            </nav>
            {orderSection === "receipt" && (
              <Suspense fallback={<p role="status">Загружаем лист приёмки…</p>}>
                <ProcurementReceiptSizes
                  onSplit={setReceivingLine}
                  saving={saving}
                  prepareMixReceipt={() => void prepareReceipt("mix_receipt")}
                  mixReceipt={mixDocument && renderBatch(mixDocument)}
                  detail={detail}
                  saved={(item) => {
                    setDetail(normalizeProcurementOrderDetail(item));
                    onSaved();
                  }}
                  download={() =>
                    void downloadReceivingPDF(true).catch((error) =>
                      onError((error as Error).message),
                    )
                  }
                />
              </Suspense>
            )}
            {orderSection === "documents" && (
              <Suspense fallback={<p role="status">Загружаем документы…</p>}>
                <ProcurementOrderDocuments
                  documents={documents}
                  closed={closed}
                  saving={saving}
                  uploading={uploading}
                  arrivalDate={arrivalDate}
                  expectedArrivalDate={detail.order.expectedArrivalDate}
                  onArrivalDateChange={setArrivalDate}
                  onSaveArrivalDate={saveArrivalDate}
                  onUpload={uploadInvoice}
                />
              </Suspense>
            )}
            {orderSection === "costs" && (
              <Suspense fallback={<p role="status">Загружаем расчёт…</p>}>
                <ProcurementOrderCosts
                  costs={costs}
                  detail={detail}
                  closed={closed}
                  saving={saving}
                  uploading={uploading}
                  needsInvoice={needsInvoice}
                  invoiceTotalMismatch={invoiceTotalMismatch}
                  onEstimate={(line) => setLineEditor({ line, kind: "estimate" })}
                  onCostsChange={setCosts}
                  onOpenReview={() => openOrderSection(needsInvoice ? "documents" : "lines")}
                  onCalculate={calculate}
                  onPublish={publishChanges}
                  publicationNotices={publicationNotices}
                  priceChangeThreshold={settings?.priceChangeThreshold ?? 0}
                  onEditPrice={setPricingLine}
                />
              </Suspense>
            )}
            <section
              aria-label={closed ? "Состав закупки" : "Сверка закупки"}
              hidden={orderSection !== "lines"}
            >
              {!closed && (
                <div className="procurement-review-heading">
                  <div>
                    <h3>{needsInvoice ? "Загрузите инвойс" : "Сверка инвойса"}</h3>
                    {needsInvoice ? (
                      <p>После загрузки здесь появятся расхождения с планом.</p>
                    ) : inDecisions && unpaired.length ? (
                      <p>
                        Только в закупке · {linesForFilter("missing").length} · Только в инвойсе ·{" "}
                        {pendingInvoiceLines.length}
                      </p>
                    ) : activeReview?.hint ? (
                      <p>{activeReview.hint}</p>
                    ) : nextReview && !inDecisions ? (
                      <p>Следующий шаг · {nextReview.label.toLocaleLowerCase("ru")}</p>
                    ) : !inDecisions &&
                      !detail.validation.canCalculate &&
                      otherBlockers.length > 0 ? (
                      <p>Проверьте данные, которые мешают расчёту.</p>
                    ) : null}
                  </div>
                  {needsInvoice ? (
                    <button className="admin-primary" onClick={() => openOrderSection("documents")}>
                      Открыть документы
                    </button>
                  ) : !inDecisions && !activeReview?.hint && nextReview ? (
                    <button
                      className="admin-primary"
                      onClick={() => {
                        selectLineTab(nextReview.value);
                        focusLineTab();
                      }}
                    >
                      Продолжить сверку
                    </button>
                  ) : detail.validation.canCalculate ? (
                    <button className="admin-primary" onClick={() => openOrderSection("costs")}>
                      {detail.order.status === "ready_to_receive"
                        ? "Перейти к ценам"
                        : "Перейти к расчёту"}
                    </button>
                  ) : null}
                </div>
              )}
              {!closed && otherBlockers.length > 0 && (!inDecisions || invoiceTotalMismatch) && (
                <details className="procurement-review-blockers" open={invoiceTotalMismatch}>
                  <summary>Что мешает расчёту</summary>
                  <ul>
                    {otherBlockers.map((blocker) => (
                      <li key={blocker}>{blocker}</li>
                    ))}
                  </ul>
                </details>
              )}
              <details className="procurement-review-filter">
                <summary id={`${lineTabsID}-filter`} aria-label="Фильтр строк закупки">
                  {lineTabs.find((group) => group.value === lineFilter)?.label} ·{" "}
                  {linesForFilter(lineFilter).length}
                </summary>
                <div
                  ref={lineTabsRef}
                  className="procurement-line-tabs"
                  role="tablist"
                  aria-label="Строки закупки"
                >
                  {lineTabs.map((tab, index) => (
                    <button
                      key={tab.value}
                      id={`${lineTabsID}-${tab.value}`}
                      role="tab"
                      aria-selected={lineFilter === tab.value}
                      aria-controls={`${lineTabsID}-panel`}
                      tabIndex={lineFilter === tab.value ? 0 : -1}
                      onClick={() => selectLineTab(tab.value)}
                      onKeyDown={(event) => {
                        const next =
                          event.key === "ArrowRight"
                            ? (index + 1) % lineTabs.length
                            : event.key === "ArrowLeft"
                              ? (index + lineTabs.length - 1) % lineTabs.length
                              : event.key === "Home"
                                ? 0
                                : event.key === "End"
                                  ? lineTabs.length - 1
                                  : null;
                        if (next == null) return;
                        event.preventDefault();
                        selectLineTab(lineTabs[next].value);
                        event.currentTarget.parentElement
                          ?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
                          [next]?.focus();
                      }}
                    >
                      {tab.label}
                      <span>{tab.count}</span>
                    </button>
                  ))}
                </div>
              </details>
              <div
                id={`${lineTabsID}-panel`}
                role="tabpanel"
                aria-labelledby={`${lineTabsID}-filter`}
              >
                <div className="procurement-filter-bar">
                  <input
                    aria-label="Поиск строки закупки"
                    value={lineQuery}
                    onChange={(event) => {
                      setLineQuery(event.target.value);
                      setLineFilter(lineFilter);
                      setLineWindow({ scope: "", count: 5 });
                    }}
                    placeholder="Название или артикул"
                  />
                  {purchaseLines.length > 0 &&
                    !missingInvoiceView &&
                    !inDecisions &&
                    lineFilter !== "invoice_only" && (
                      <button
                        type="button"
                        aria-pressed={showRowPrices}
                        onClick={() => setRowPricesVisible(!showRowPrices)}
                      >
                        Себестоимость и цены продажи
                      </button>
                    )}
                </div>
                {!closed && lineFilter === "changed" && changedLines.length > 1 && !lineQuery && (
                  <div className="procurement-batch-buttons">
                    <button disabled={saving} onClick={() => void acceptAllChanged()}>
                      Принять изменения количества и цены ({changedLines.length})
                    </button>
                  </div>
                )}
                {inDecisions && visibleSuggestions.length > 0 && (
                  <Suspense fallback={<p role="status">Загружаем предложения…</p>}>
                    <ProcurementPairSuggestions
                      pairs={visibleSuggestions}
                      currency={detail.order.currency}
                      saving={saving}
                      confirm={confirmPairs}
                      manual={setPairingLineID}
                    />
                  </Suspense>
                )}
                {shownLines === 0 && (!inDecisions || !visibleSuggestions.length) && (
                  <p className="procurement-line-empty">
                    {lineQuery
                      ? "По запросу ничего не найдено."
                      : lineFilter === "all"
                        ? "В закупке пока нет позиций."
                        : "В этой группе больше нет строк."}
                  </p>
                )}
                {decisionPage.length > 0 && (
                  <Suspense fallback={<p role="status">Загружаем строки…</p>}>
                    <ProcurementDecisionList
                      lines={decisionPage}
                      validation={detail.validation}
                      currency={detail.order.currency}
                      decisionFor={decisionFor}
                      labels={new Map(reviewGroups.map((group) => [group.value, group.label]))}
                      canPair={freeInvoiceLines.length > 0}
                      saving={saving}
                      act={(action, line) => {
                        switch (action) {
                          case "pair":
                            setPairingLineID(line.id);
                            break;
                          case "remove":
                            void removeMissingLine(line);
                            break;
                          case "card":
                            setMatchingLine(line);
                            break;
                          case "create":
                            setCreatingCard(line);
                            break;
                          case "receiving":
                            setReceivingLine(line);
                            break;
                          case "accept":
                            void acceptMismatch(line);
                            break;
                          case "invoiceData":
                            switch (invoiceIssue(line, detail.validation)?.target) {
                              case "estimate":
                                setLineEditor({ line, kind: "estimate" });
                                break;
                              case "loadUnit":
                                setLineEditor({ line, kind: "loadUnit" });
                                break;
                              case "comparison":
                                void acceptMismatch(line);
                                break;
                              case "documents":
                                openOrderSection("documents");
                                break;
                            }
                            break;
                        }
                      }}
                    />
                  </Suspense>
                )}
                {pagedLines.length > 0 && (
                  <div className="admin-table-wrap">
                    <table
                      className="admin-table procurement-lines procurement-order-lines"
                      data-show-prices={!missingInvoiceView && showRowPrices}
                      data-view={lineFilter}
                    >
                      <thead>
                        <tr>
                          <th>{missingInvoiceView ? "Позиция в плане" : "План"}</th>
                          <th hidden={missingInvoiceView}>Инвойс</th>
                          <th hidden={missingInvoiceView}>Сверка</th>
                          <th hidden={missingInvoiceView}>Размер / телега</th>
                          <th hidden={missingInvoiceView}>Упаковки</th>
                          <th>Количество{!missingInvoiceView && <small>план / инвойс</small>}</th>
                          <th>Цена за шт.{!missingInvoiceView && <small>план / инвойс</small>}</th>
                          <th hidden={missingInvoiceView || !showRowPrices}>Себестоимость</th>
                          <th hidden={missingInvoiceView || !showRowPrices}>
                            Цена продажи<small>сайт сейчас / предложение</small>
                          </th>
                          <th></th>
                        </tr>
                      </thead>
                      <tbody>
                        {pagedLines.map((line) => (
                          <tr
                            key={line.id}
                            className={
                              !missingInvoiceView &&
                              (needsSiteCard(line) ||
                                (line.comparisonMismatch && !line.comparisonAccepted))
                                ? "procurement-row-mismatch"
                                : ""
                            }
                          >
                            <td>
                              <strong>
                                {line.receivingMode && line.receivingMode !== "catalog"
                                  ? line.rawName
                                  : line.catalogueName || line.sabyName || line.rawName}
                              </strong>
                              <small>
                                {[line.supplierCategory, line.supplierArticle]
                                  .filter(Boolean)
                                  .join(" · ")}
                              </small>
                            </td>
                            <td hidden={missingInvoiceView}>
                              <strong>{line.invoiceRawName || "—"}</strong>
                              {line.invoiceSupplierArticle && (
                                <small>{line.invoiceSupplierArticle}</small>
                              )}
                              {(line.invoiceComponents?.length || 0) > 1 && (
                                <details>
                                  <summary>
                                    {line.invoiceComponents!.length} строки инвойса ·{" "}
                                    {line.invoicedQuantity} шт.
                                  </summary>
                                  {line.invoiceComponents!.map((part, index) => (
                                    <p key={index}>
                                      {part.rawName}: {part.quantity} шт. ×{" "}
                                      {part.unitPrice.toLocaleString("ru-RU")}{" "}
                                      {detail.order.currency}
                                      <small>
                                        Страница {part.sourcePage || "—"}, строка{" "}
                                        {part.sourceLine || "—"}
                                      </small>
                                    </p>
                                  ))}
                                </details>
                              )}
                            </td>
                            <td hidden={missingInvoiceView}>
                              <span
                                className={`procurement-reconciliation procurement-reconciliation-${line.reconciliationStatus}`}
                              >
                                {reconciliationLabel(line.reconciliationStatus)}
                              </span>
                              {(needsSiteCard(line) ||
                                (line.receivingMode && line.receivingMode !== "catalog")) && (
                                <small className={needsSiteCard(line) ? "procurement-warning" : ""}>
                                  {line.receivingMode && line.receivingMode !== "catalog"
                                    ? receivingModeLabel(line.receivingMode)
                                    : "Выберите карточку сайта"}
                                </small>
                              )}
                              {line.receivingMode === "assortment" && (
                                <small>
                                  Распределено{" "}
                                  {(line.receivingAllocations || []).reduce(
                                    (sum, part) => sum + part.quantity,
                                    0,
                                  )}{" "}
                                  / {line.invoicedQuantity} шт.
                                  {line.receivingAllocations?.map((part) => (
                                    <span key={part.sabyId}>
                                      {part.name}: {part.quantity} шт.
                                    </span>
                                  ))}
                                </small>
                              )}
                              {line.receivingMode === "customer_handoff" &&
                                line.customerHandedOver && <small>Передано клиенту</small>}
                              {line.invoiceExclusionReason && (
                                <small>{line.invoiceExclusionReason}</small>
                              )}
                              {line.comparisonAccepted && (
                                <small className="procurement-ok">Расхождение принято</small>
                              )}
                            </td>
                            <td hidden={missingInvoiceView}>
                              {line.loadUnit === "shelf" ? "Полка" : line.loadUnit || "—"}
                              <small>
                                {line.orderedQuantity > 0 && "План: "}
                                {[
                                  line.potDiameterCm && `D${line.potDiameterCm}`,
                                  line.heightCm && `${line.heightCm} см`,
                                ]
                                  .filter(Boolean)
                                  .join(" · ") || "Размер не заполнен"}
                              </small>
                              {lineFilter === "calculation_data" && (
                                <small className="procurement-warning">
                                  {invoiceIssue(line, detail.validation)?.text}
                                </small>
                              )}
                              {supplierDimensionsChanged(line) && (
                                <small>
                                  Инвойс:{" "}
                                  {[
                                    line.matchAlias?.potDiameterCm &&
                                      `D${line.matchAlias.potDiameterCm}`,
                                    line.matchAlias?.heightCm && `H${line.matchAlias.heightCm} см`,
                                  ]
                                    .filter(Boolean)
                                    .join(" · ")}
                                </small>
                              )}
                              {line.dimensionWarning && (
                                <small className="procurement-warning">
                                  Перемерить при приёмке
                                </small>
                              )}
                            </td>
                            <td hidden={missingInvoiceView}>
                              {line.packageCount && line.unitsPerPackage
                                ? `${line.packageCount} × ${line.unitsPerPackage}`
                                : "—"}
                            </td>
                            <td>
                              {missingInvoiceView
                                ? `${line.orderedQuantity} шт.`
                                : line.orderedQuantity > 0 &&
                                    line.orderedQuantity === line.invoicedQuantity
                                  ? `${line.invoicedQuantity} шт.`
                                  : `${line.orderedQuantity || "—"} → ${line.invoicedQuantity ?? "—"}`}
                            </td>
                            <td>
                              {missingInvoiceView
                                ? line.expectedUnitPrice
                                  ? formatOrderUnitPrice(line.expectedUnitPrice)
                                  : "—"
                                : line.expectedUnitPrice === line.unitPrice &&
                                    line.invoicedQuantity != null
                                  ? formatOrderUnitPrice(line.unitPrice)
                                  : `${line.expectedUnitPrice ? formatOrderUnitPrice(line.expectedUnitPrice) : "—"} → ${line.invoicedQuantity == null ? "—" : formatOrderUnitPrice(line.unitPrice)}`}{" "}
                              {detail.order.currency}
                            </td>
                            <td hidden={missingInvoiceView || !showRowPrices}>
                              {line.unitCostRub == null ? "—" : money.format(line.unitCostRub)}
                              <small>
                                {line.additionalPurchaseUnitRub
                                  ? `Тара и прочие затраты: ${money.format(line.additionalPurchaseUnitRub)} · `
                                  : ""}
                                {detail.order.status === "ordered" ? "Плановая оценка · " : ""}
                                {line.currentUnitCostRub == null
                                  ? ""
                                  : `В учёте (отдельно от партии): ${money.format(line.currentUnitCostRub)}`}
                              </small>
                            </td>
                            <td
                              hidden={missingInvoiceView || !showRowPrices}
                              className={line.priceChangeNeeded ? "procurement-retail-change" : ""}
                            >
                              {line.receivingMode && line.receivingMode !== "catalog" ? (
                                <>
                                  {line.proposedRetailRub == null
                                    ? "—"
                                    : money.format(line.proposedRetailRub)}
                                  <small>
                                    {line.receivingMode === "assortment"
                                      ? "После разбора"
                                      : line.receivingMode === "awaiting_catalog"
                                        ? "Для новой карточки"
                                        : "Под заказ"}
                                  </small>
                                </>
                              ) : (
                                <>
                                  {line.currentRetailRub > 0
                                    ? money.format(line.currentRetailRub)
                                    : "—"}{" "}
                                  /{" "}
                                  <span
                                    className={
                                      line.priceChangeNeeded ? "procurement-price-new" : ""
                                    }
                                  >
                                    {line.proposedRetailRub == null
                                      ? "—"
                                      : money.format(line.proposedRetailRub)}
                                  </span>
                                  {line.priceChangeNeeded && <small>Изменение выше порога</small>}
                                </>
                              )}
                              {line.channelQuotes && (
                                <details>
                                  <summary>Доход и цены по каналам</summary>
                                  {Object.entries(line.channelQuotes).map(([channel, q]) => (
                                    <p key={channel}>
                                      {channel === "site"
                                        ? "Сайт"
                                        : channel === "wb"
                                          ? "WB"
                                          : "Ozon"}
                                      :{" "}
                                      {q.priceRub == null
                                        ? `нет расчёта: ${q.missing.join(", ")}`
                                        : `${money.format(q.priceRub)} · остаток ${money.format(q.contributionRub || 0)}`}
                                    </p>
                                  ))}
                                </details>
                              )}
                            </td>
                            <td>
                              <div className="procurement-inline-actions">
                                {lineFilter === "calculation_data" && needsLoadUnit(line) && (
                                  <button
                                    disabled={closed || saving}
                                    onClick={() => setLineEditor({ line, kind: "loadUnit" })}
                                  >
                                    Указать телегу
                                  </button>
                                )}
                                {line.invoiceDocumentId &&
                                  !line.invoiceExcluded &&
                                  (line.invoicedQuantity || 0) > 0 &&
                                  ((!line.invoicePotDiameterCm && !line.cataloguePotDiameterCm) ||
                                    (!line.invoiceHeightCm && !line.catalogueHeightCm)) && (
                                    <button
                                      disabled={closed || saving}
                                      onClick={() => setLineEditor({ line, kind: "estimate" })}
                                    >
                                      Размер для расчёта
                                    </button>
                                  )}
                                {!line.invoiceExcluded && (line.invoicedQuantity || 0) > 0 && (
                                  <button
                                    disabled={closed || saving}
                                    onClick={() => setReceivingLine(line)}
                                  >
                                    {line.receivingMode === "assortment"
                                      ? "Разобрать микс"
                                      : "Способ приёмки"}
                                  </button>
                                )}
                                {(needsSiteCard(line) ||
                                  line.receivingMode === "awaiting_catalog") && (
                                  <>
                                    <button
                                      disabled={closed || saving}
                                      onClick={() => setMatchingLine(line)}
                                    >
                                      Выбрать карточку сайта
                                    </button>
                                    <button
                                      disabled={closed || saving}
                                      onClick={() => setCreatingCard(line)}
                                    >
                                      Создать карточку
                                    </button>
                                  </>
                                )}
                                {(line.reconciliationStatus === "changed" ||
                                  lineFilter === "calculation_data") &&
                                  line.comparisonMismatch &&
                                  !line.comparisonAccepted &&
                                  !line.invoiceExcluded && (
                                    <button
                                      disabled={closed || saving}
                                      onClick={() => void acceptMismatch(line)}
                                    >
                                      Принять расхождение
                                    </button>
                                  )}
                                {line.reconciliationStatus === "missing" &&
                                  !line.invoiceExcluded && (
                                    <div className="procurement-missing-actions">
                                      {freeInvoiceLines.length > 0 && (
                                        <button
                                          disabled={closed || saving}
                                          onClick={() => setPairingLineID(line.id)}
                                        >
                                          Выбрать из инвойса
                                        </button>
                                      )}
                                      <button
                                        type="button"
                                        className="procurement-remove-line"
                                        aria-label={`Удалить из закупки: ${line.rawName}`}
                                        title="Удалить из закупки"
                                        disabled={closed || saving}
                                        onClick={() => void removeMissingLine(line)}
                                      >
                                        ×
                                      </button>
                                    </div>
                                  )}
                                <details className="procurement-row-more">
                                  <summary>
                                    Ещё<span className="sr-only">: {line.rawName}</span>
                                  </summary>
                                  <div>
                                    {line.canonicalVariantId &&
                                      !line.invoiceExcluded &&
                                      (line.invoicedQuantity || 0) > 0 &&
                                      (!line.receivingMode || line.receivingMode === "catalog") && (
                                        <button
                                          disabled={closed || saving}
                                          onClick={() => setMatchingLine(line)}
                                        >
                                          Сменить карточку сайта
                                        </button>
                                      )}
                                    {detail.order.status !== "ordered" && (
                                      <button
                                        disabled={closed || saving}
                                        onClick={() => void editLine(line)}
                                      >
                                        Исправить размеры
                                      </button>
                                    )}
                                    {line.reconciliationStatus !== "missing" && (
                                      <button
                                        disabled={closed || saving}
                                        onClick={() => setPricingLine(line)}
                                      >
                                        Цена и расходы продажи
                                      </button>
                                    )}
                                    {["matched", "changed"].includes(line.reconciliationStatus) &&
                                      !line.invoiceExcluded &&
                                      pendingInvoiceLines.length > 0 && (
                                        <button
                                          disabled={closed || saving}
                                          onClick={() => setPairingLineID(line.id)}
                                        >
                                          Добавить строки инвойса
                                        </button>
                                      )}
                                    {["matched", "changed"].includes(line.reconciliationStatus) &&
                                      !line.invoiceExcluded &&
                                      line.invoicedQuantity != null &&
                                      invoicePairCandidates.length > 0 && (
                                        <button
                                          disabled={closed || saving}
                                          onClick={() => setPairingLineID(line.id)}
                                        >
                                          Сменить строку инвойса
                                        </button>
                                      )}
                                    {line.invoiceExcluded && (
                                      <button
                                        disabled={closed || saving}
                                        onClick={() => void setInvoiceExcluded(line, false)}
                                      >
                                        Вернуть в сверку
                                      </button>
                                    )}
                                  </div>
                                </details>
                              </div>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
                {pagedInvoiceLines.length > 0 && (
                  <div className="admin-table-wrap">
                    <table
                      className="admin-table procurement-lines procurement-invoice-only-lines"
                      aria-label="Строки только в инвойсе"
                    >
                      <thead>
                        <tr>
                          <th>Инвойс</th>
                          <th>Количество</th>
                          <th>Цена</th>
                          <th>Карточка сайта</th>
                          <th></th>
                        </tr>
                      </thead>
                      <tbody>
                        {pagedInvoiceLines.map((line) => (
                          <tr key={line.id}>
                            <td>
                              <strong>{line.invoiceRawName || line.rawName}</strong>
                              {line.invoiceSupplierArticle && (
                                <small>{line.invoiceSupplierArticle}</small>
                              )}
                            </td>
                            <td data-label="Количество">{line.invoicedQuantity ?? "—"}</td>
                            <td data-label="Цена">
                              {line.unitPrice.toLocaleString("ru-RU", {
                                minimumFractionDigits: 2,
                                maximumFractionDigits: 4,
                              })}{" "}
                              {detail.order.currency}
                            </td>
                            <td data-label="Карточка сайта">
                              {line.catalogueName || "Не выбрана"}
                            </td>
                            <td>
                              <div className="procurement-inline-actions">
                                <button
                                  disabled={closed || saving}
                                  onClick={() => setMatchingLine(line)}
                                >
                                  Выбрать карточку сайта
                                </button>
                                {!line.canonicalVariantId && (
                                  <button
                                    disabled={closed || saving}
                                    onClick={() => setCreatingCard(line)}
                                  >
                                    Создать карточку
                                  </button>
                                )}
                                <button
                                  disabled={closed || saving}
                                  onClick={() => setReceivingLine(line)}
                                >
                                  Способ приёмки
                                </button>
                              </div>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
                <div
                  className="dialog-actions procurement-line-pagination"
                  hidden={inDecisions && !shownLines}
                >
                  <small role="status">
                    Показано {displayedLines} из {shownLines} строк
                    {lineQuery && ` · всего в группе ${linesForFilter(lineFilter).length}`}
                  </small>
                  {shownLines > displayedLines && (
                    <>
                      <button
                        aria-label="Показать ещё строки закупки"
                        onClick={() => setLineWindow({ scope: lineScope, count: lineLimit + 5 })}
                      >
                        Показать ещё
                      </button>
                      <button
                        type="button"
                        onClick={() => setLineWindow({ scope: lineScope, count: shownLines })}
                      >
                        Раскрыть всё
                      </button>
                    </>
                  )}
                </div>
              </div>
            </section>

            {orderSection === "lines" && detail.order.status === "ready_to_receive" && (
              <div className="procurement-receipt-actions">
                {!mainReceipt &&
                  detail.lines.some(
                    (line) =>
                      isInvoicePlant(line) &&
                      line.receivingMode !== "assortment" &&
                      line.receivingMode !== "customer_handoff",
                  ) && (
                    <button
                      className="primary"
                      onClick={() => void prepareReceipt("receipt")}
                      disabled={
                        saving ||
                        !(
                          detail.validation.canPrepareReceipt ?? detail.validation.canPrepareActions
                        )
                      }
                    >
                      Подготовить поступление СБИС
                    </button>
                  )}
                <button
                  disabled={saving || !detail.validation.canPrepareActions}
                  onClick={() =>
                    void downloadReceivingPDF().catch((error) => onError((error as Error).message))
                  }
                >
                  Скачать PDF приёмки
                </button>
                {!mainReceipt && !!detail.validation.pendingCatalog && (
                  <span>Нужно выбрать карточки сайта: {detail.validation.pendingCatalog}.</span>
                )}
                {!mainReceipt && !!detail.validation.missingReceiptSabyCards && (
                  <span>
                    Без связи с СБИС: {detail.validation.missingReceiptSabyCards}. Проверьте связи в
                    разделе «Расчёт и цены».
                  </span>
                )}
                {detail.lines.some(
                  (line) => isInvoicePlant(line) && line.receivingMode === "assortment",
                ) &&
                  !mixDocument && (
                    <button type="button" onClick={() => openOrderSection("receipt")}>
                      К поступлению миксов
                    </button>
                  )}
              </div>
            )}
            <div
              id="procurement-action-history"
              tabIndex={-1}
              hidden={orderSection === "costs" || orderSection === "receipt"}
            >
              {detail.batches
                .filter((batch) => !["completed", "cancelled"].includes(batch.status))
                .map(renderBatch)}
              {detail.batches.some((batch) =>
                ["completed", "cancelled"].includes(batch.status),
              ) && (
                <details className="procurement-batch procurement-batch-history">
                  <summary>
                    <strong>История поступлений и изменений цен</strong> ·{" "}
                    {
                      detail.batches.filter((batch) =>
                        ["completed", "cancelled"].includes(batch.status),
                      ).length
                    }
                  </summary>
                  <div className="procurement-batch-history-list">
                    {detail.batches
                      .filter((batch) => ["completed", "cancelled"].includes(batch.status))
                      .map(renderBatch)}
                  </div>
                </details>
              )}
            </div>
            {orderSection !== "costs" && !closed && (
              <div className="procurement-order-final">
                {detail.order.status === "ready_to_receive" &&
                  detail.validation.canCompleteReceipt && (
                    <button
                      className="primary"
                      disabled={saving}
                      onClick={() => void setStatus("received")}
                    >
                      Завершить приёмку
                    </button>
                  )}
                <details className="procurement-section-details">
                  <summary>Другие действия</summary>
                  <div className="procurement-inline-actions">
                    {detail.order.status === "ready_to_receive" && (
                      <button disabled={saving} onClick={() => void setStatus("review")}>
                        Вернуть на проверку
                      </button>
                    )}
                    <button
                      className="danger"
                      disabled={saving}
                      onClick={() => void setStatus("cancelled")}
                    >
                      Отменить закупку
                    </button>
                    {detail.order.status === "ready_to_receive" && (
                      <button disabled={saving} onClick={() => void setStatus("received", true)}>
                        Завершить вручную
                      </button>
                    )}
                  </div>
                </details>
              </div>
            )}
            {detail.order.status === "received" && (
              <div className="procurement-order-final">
                <button disabled={saving} onClick={() => void setStatus("review")}>
                  Вернуть на проверку для редактирования
                </button>
              </div>
            )}
            {detail.order.status === "cancelled" && (
              <div className="procurement-order-final">
                <button
                  className="admin-primary"
                  disabled={saving}
                  onClick={() => void setStatus("review")}
                >
                  Вернуть закупку в работу
                </button>
                {canDelete && (
                  <button
                    className="text-button danger"
                    disabled={saving}
                    onClick={() => void remove()}
                  >
                    Удалить закупку и PDF
                  </button>
                )}
              </div>
            )}
          </div>
        )}
      </div>
      {pricingLine && (
        <Suspense fallback={<p role="status">Загружаем расходы продажи…</p>}>
          <ProcurementLinePricing
            key={pricingLine.id}
            line={pricingLine}
            settings={settings}
            onClose={() => setPricingLine(null)}
            onSaved={() => {
              setPricingLine(null);
              void load(true);
              onSaved();
            }}
            onError={externalError}
          />
        </Suspense>
      )}{" "}
      {lineEditor && (
        <Suspense fallback={<p role="status">Загружаем позицию…</p>}>
          <ProcurementLineEditor
            key={`${lineEditor.line.id}-${lineEditor.kind}`}
            {...lineEditor}
            currency={detail?.order.currency || "EUR"}
            onClose={() => setLineEditor(null)}
            onSaved={() => {
              setLineEditor(null);
              void load(true);
              onSaved();
            }}
            onError={externalError}
          />
        </Suspense>
      )}{" "}
      {pairingLine && detail && (
        <Suspense fallback={<p role="status">Загружаем строки инвойса…</p>}>
          <ProcurementInvoicePairDialog
            plannedLine={pairingLine}
            candidates={invoicePairCandidates}
            currency={detail.order.currency}
            saving={saving}
            onClose={() => setPairingLineID(null)}
            onPick={(invoiceLine) => matchInvoiceLine(pairingLine, invoiceLine)}
            onPickMany={(invoiceLines) => matchInvoiceLines(pairingLine, invoiceLines)}
            onError={externalError}
          />
        </Suspense>
      )}
      {creatingCard && detail && (
        <Suspense fallback={<p role="status">Открываем форму…</p>}>
          <ProcurementQuickCard
            key={creatingCard.id}
            line={creatingCard}
            currency={detail.order.currency}
            exchangeRate={detail.costs.exchangeRate}
            defaults={sabyLocation}
            onClose={() => setCreatingCard(null)}
            onSaved={(location) => {
              if (location) setSabyLocation(location);
              setCreatingCard(null);
              void load(true);
              onSaved();
            }}
          />
        </Suspense>
      )}
      {matchingLine && (
        <Suspense fallback={<p role="status">Загружаем каталог сайта…</p>}>
          <ProcurementSiteMatchDialog
            line={matchingLine}
            onCreate={() => {
              setCreatingCard(matchingLine);
              setMatchingLine(null);
            }}
            onClose={() => setMatchingLine(null)}
            onSaved={() => {
              setMatchingLine(null);
              void load(true);
              onSaved();
            }}
            onError={externalError}
          />
        </Suspense>
      )}
      {receivingLine && (
        <Suspense fallback={<p role="status">Открываем приёмку…</p>}>
          <ProcurementReceivingDialog
            line={receivingLine}
            onClose={() => setReceivingLine(null)}
            onSaved={() => {
              setReceivingLine(null);
              void load(true);
              onSaved();
            }}
            onError={externalError}
          />
        </Suspense>
      )}
    </>
  );
}

export const channelLabel = (value: string) =>
  ({
    site: "Сайт",
    saby_price: "СБИС — цена",
    saby_receipt: "СБИС — поступление",
    wb: "Wildberries",
    ozon: "Ozon",
    avito: "Авито",
  })[value] || value;

const batchDisplayRows = (batch: ProcurementActionBatch) =>
  batch.items.flatMap((item) =>
    item.previewLines?.length
      ? item.previewLines.map((line, index) => ({
          key: `${item.id}-${line.sabyId}`,
          item,
          productName: line.name,
          productCode: [line.code, `ID ${line.sabyId}`].filter(Boolean).join(" · "),
          oldValue: line.oldPrice,
          newValue: line.newPrice || 0,
          quantity: line.quantity,
          oldBalance: line.oldBalance,
          newBalance: line.newBalance,
          showStatus: index === 0,
        }))
      : [
          {
            key: String(item.id),
            item,
            productName: item.productName,
            productCode: item.productCode,
            oldValue: item.oldValue,
            newValue: item.newValue,
            quantity: item.quantity,
            oldBalance: undefined,
            newBalance: undefined,
            showStatus: true,
          },
        ],
  );

export const batchStatusLabel = (value: string) =>
  ({
    draft: "Черновик",
    processing: "Выполняется",
    completed: "Выполнено",
    partially_completed: "Выполнено частично",
    failed: "Ошибка",
    cancelled: "Отменено",
  })[value] || value;

export const actionStatus = (item: ProcurementActionItem) => {
  const label =
    item.channel === "saby_receipt" && item.status === "draft"
      ? "Подготовлено"
      : item.channel === "saby_receipt" &&
          item.externalUrl &&
          ["queued", "processing"].includes(item.status)
        ? "Черновик создан · ждёт проведения"
        : item.channel === "saby_receipt" && item.status === "completed"
          ? "Проведение подтверждено"
          : item.channel === "wb" &&
              item.externalOperationId &&
              ["queued", "processing"].includes(item.status)
            ? "Wildberries обрабатывает загрузку"
            : (
                {
                  draft: "Черновик",
                  queued: "В очереди",
                  processing: "Отправляется",
                  completed: "Выполнено",
                  failed: "Ошибка",
                  skipped: "Пропущено",
                  not_configured: "API не подключён",
                } as Record<string, string>
              )[item.status] || item.status;
  return (
    <>
      <span
        className={
          item.status === "completed"
            ? "procurement-ok"
            : item.status === "failed" ||
                item.status === "not_configured" ||
                item.status === "skipped"
              ? "procurement-warning"
              : ""
        }
      >
        {label}
      </span>
      {item.externalUrl && (
        <a href={item.externalUrl} target="_blank" rel="noreferrer">
          <small>
            {item.channel === "saby_receipt"
              ? "Открыть поступление в СБИС"
              : "Открыть документ в СБИС"}
          </small>
        </a>
      )}
      {priceActionMessage(item) && <small>{priceActionMessage(item)}</small>}
    </>
  );
};

export function ProcurementUploadDialog({
  suppliers,
  orders,
  onClose,
  onSaved,
}: {
  suppliers: ProcurementSupplier[];
  orders: ProcurementOrder[];
  onClose: () => void;
  onSaved: (id: number) => void;
}) {
  const dialogRef = useProcurementDialog(() => {
    if (!saving) onClose();
  });
  const [supplierId, setSupplierId] = useState(suppliers[0]?.id || 0);
  const [orderId, setOrderId] = useState(0);
  const [expectedArrivalDate, setExpectedArrivalDate] = useState("");
  const [fileError, setFileError] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [saving, setSaving] = useState(false);
  const availableOrders = orders.filter(
    (item) => item.supplierId === supplierId && !["received", "cancelled"].includes(item.status),
  );
  const changeSupplier = (value: number) => {
    setSupplierId(value);
    setOrderId(0);
    setExpectedArrivalDate("");
  };
  const save = async () => {
    if (!file || !supplierId || orderId < 0) return;
    setFileError("");
    setSaving(true);
    try {
      await validateProcurementPDF(file);
      const body = new FormData();
      body.append("supplierId", String(supplierId));
      if (orderId) body.append("orderId", String(orderId));
      if (expectedArrivalDate) body.append("expectedArrivalDate", expectedArrivalDate);
      body.append("file", file);
      const result = await uploadProcurementPDF<{ duplicate: boolean; order: ProcurementOrder }>(
        body,
      );
      if (result.duplicate) {
        setFileError(
          `Этот PDF уже загружен в закупку ${result.order.orderNumber || `№${result.order.id}`} (${result.order.status === "cancelled" ? "отменена — откройте её и восстановите при необходимости" : "откройте существующую закупку"}).`,
        );
        return;
      }
      onSaved(result.order.id);
    } catch (error) {
      setFileError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  return (
    <>
      <button
        tabIndex={-1}
        className="admin-dialog-backdrop"
        aria-label="Закрыть"
        onClick={() => {
          if (!saving) onClose();
        }}
        disabled={saving}
      />
      <div
        className="admin-dialog procurement-modal"
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="upload-title"
      >
        <header>
          <h2 id="upload-title">Загрузить документ</h2>
          <button
            onClick={() => {
              if (!saving) onClose();
            }}
            disabled={saving}
            aria-label="Закрыть"
          >
            ×
          </button>
        </header>
        <div className="admin-form-grid">
          <label className="wide">
            Поставщик
            <select
              value={supplierId}
              onChange={(event) => changeSupplier(Number(event.target.value))}
            >
              {suppliers.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name}
                </option>
              ))}
            </select>
          </label>
          <label className="wide">
            Связать с закупкой
            <select
              value={orderId}
              onChange={(event) => {
                const id = Number(event.target.value);
                setOrderId(id);
                setExpectedArrivalDate(
                  availableOrders.find((item) => item.id === id)?.expectedArrivalDate ?? "",
                );
              }}
            >
              {orderId < 0 && <option value={-1}>Выберите закупку или создание новой</option>}
              <option value={0}>Создать новую закупку из документа</option>
              {availableOrders.map((item) => (
                <option key={item.id} value={item.id}>
                  {`Закупка № ${item.id}`} ·{" "}
                  {item.title || new Date(item.createdAt).toLocaleDateString("ru-RU")} ·{" "}
                  {item.total.toLocaleString("ru-RU")} {item.currency} ·{" "}
                  {procurementStatusLabels[item.status] || item.status}
                </option>
              ))}
            </select>
          </label>
          {availableOrders.length > 0 && orderId === 0 && (
            <p className="wide procurement-warning">
              У поставщика есть активные закупки. Выберите существующую, если документ относится к
              уже отправленному заказу.
            </p>
          )}
          <label className="wide">
            Ориентировочная дата поступления
            <input
              type="date"
              value={expectedArrivalDate}
              onChange={(event) => setExpectedArrivalDate(event.target.value)}
              disabled={saving}
            />
            <small>
              Покупатели увидят дату у отсутствующих товаров после сопоставления строк инвойса.
            </small>
          </label>
          <label className="wide procurement-file">
            PDF-файл
            <input
              type="file"
              accept="application/pdf,.pdf"
              onChange={(event) => {
                const selected = event.target.files?.[0];
                setFile(null);
                setFileError("");
                if (selected)
                  void validateProcurementPDF(selected)
                    .then(() => setFile(selected))
                    .catch((error) => setFileError((error as Error).message));
              }}
            />
            <span>
              {file ? `${file.name} · ${(file.size / 1024 / 1024).toFixed(2)} МБ` : "До 20 МБ"}
            </span>
          </label>
          {fileError && (
            <p className="procurement-warning wide" role="alert">
              {fileError}
            </p>
          )}
        </div>
        <div className="dialog-actions">
          <button
            onClick={() => {
              if (!saving) onClose();
            }}
            disabled={saving}
          >
            Отмена
          </button>
          <button
            className="primary"
            disabled={!file || !supplierId || orderId < 0 || saving}
            onClick={save}
          >
            {saving ? "Разбираем PDF…" : "Загрузить и разобрать"}
          </button>
        </div>
      </div>
    </>
  );
}

export function SupplierDialog({
  suppliers,
  canDelete,
  onClose,
  onSaved,
  onError: externalError,
}: {
  suppliers: ProcurementSupplier[];
  canDelete: boolean;
  onClose: () => void;
  onSaved: () => void;
  onError: (value: string) => void;
}) {
  const {
    error: dialogError,
    errorRef,
    notify: onError,
    clear: clearError,
  } = useProcurementError(externalError);
  const dialogRef = useProcurementDialog(() => close());
  const [editing, setEditing] = useState<ProcurementSupplier | null>(null);
  const edit = (item: ProcurementSupplier) => {
    setEditing(item);
    setName(item.name);
    setKind(item.kind as "international" | "domestic");
    setTaxId(item.taxId);
    setKpp(item.kpp);
    setCountryCode(item.countryCode);
    setCurrency(item.defaultCurrency as "EUR" | "USD" | "RUB");
  };
  const [name, setName] = useState("");
  const [kind, setKind] = useState<"international" | "domestic">("international");
  const [taxId, setTaxId] = useState("");
  const [kpp, setKpp] = useState("");
  const [countryCode, setCountryCode] = useState("NL");
  const [currency, setCurrency] = useState<"EUR" | "USD" | "RUB">("EUR");
  const [saving, setSaving] = useState(false);
  const [deletingId, setDeletingId] = useState(0);
  const [deleteCandidate, setDeleteCandidate] = useState<ProcurementSupplier | null>(null);
  const close = () => {
    if (!saving && (!name.trim() || window.confirm("Закрыть форму поставщика без сохранения?")))
      onClose();
  };
  const save = async () => {
    setSaving(true);
    try {
      await api(
        editing
          ? `/api/v1/admin/procurement/suppliers/${editing.id}`
          : "/api/v1/admin/procurement/suppliers",
        {
          method: editing ? "PATCH" : "POST",
          body: JSON.stringify({
            name,
            kind,
            countryCode,
            taxId,
            kpp,
            defaultCurrency: currency,
            active: editing?.active ?? true,
          }),
        },
      );
      setEditing(null);
      setName("");
      setTaxId("");
      setKpp("");
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  const remove = async (supplier: ProcurementSupplier) => {
    setDeletingId(supplier.id);
    try {
      await api(`/api/v1/admin/procurement/suppliers/${supplier.id}`, {
        method: "PATCH",
        body: JSON.stringify({ ...supplier, active: !supplier.active }),
      });
      setDeleteCandidate(null);
      onSaved();
    } catch (error) {
      onError((error as Error).message);
    } finally {
      setDeletingId(0);
    }
  };
  const changeKind = (value: "international" | "domestic") => {
    setKind(value);
    if (value === "domestic") {
      setCountryCode("RU");
      setCurrency("RUB");
    } else {
      setCountryCode("NL");
      setCurrency("EUR");
      setKpp("");
    }
  };
  return (
    <>
      <button
        tabIndex={-1}
        className="admin-dialog-backdrop"
        aria-label="Закрыть"
        onClick={close}
      />
      <div
        className="admin-dialog procurement-modal"
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="supplier-title"
      >
        <header>
          <h2 id="supplier-title">Поставщики</h2>
          <button onClick={close} aria-label="Закрыть">
            ×
          </button>
        </header>
        {dialogError && (
          <div ref={errorRef} tabIndex={-1} className="procurement-dialog-error" role="alert">
            <strong>Не удалось выполнить действие</strong>
            <span>{dialogError}</span>
            <button aria-label="Закрыть сообщение об ошибке" onClick={clearError}>
              ×
            </button>
          </div>
        )}
        {suppliers.length > 0 && (
          <div className="admin-table-wrap">
            <table className="admin-table procurement-suppliers-table">
              <thead>
                <tr>
                  <th>Поставщик</th>
                  <th>Тип</th>
                  <th className="supplier-action-column">Действие</th>
                </tr>
              </thead>
              <tbody>
                {suppliers.map((supplier) => (
                  <tr key={supplier.id}>
                    <td>
                      <strong>{supplier.name}</strong>
                      <small>
                        {supplier.countryCode || "Страна не указана"} · {supplier.defaultCurrency}
                        {supplier.taxId ? ` · ИНН ${supplier.taxId}` : ""}
                        {supplier.kpp ? ` · КПП ${supplier.kpp}` : ""}
                      </small>
                    </td>
                    <td>
                      {supplier.kind === "international" ? "Иностранный" : "Российский"}
                      <small>{supplier.active ? "Действующий" : "Архив"}</small>
                    </td>
                    <td className="supplier-action-column">
                      <button className="table-action" onClick={() => edit(supplier)}>
                        Изменить
                      </button>
                      {canDelete && (
                        <button
                          className="table-action danger supplier-delete-button"
                          disabled={deletingId > 0}
                          onClick={() => setDeleteCandidate(supplier)}
                        >
                          {deletingId === supplier.id
                            ? "Сохраняем…"
                            : supplier.active
                              ? "В архив"
                              : "Восстановить"}
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <h3>{editing ? "Редактировать поставщика" : "Добавить поставщика"}</h3>
        <div className="admin-form-grid">
          <label className="wide">
            Название
            <input value={name} onChange={(event) => setName(event.target.value)} autoFocus />
          </label>
          <label>
            ИНН
            <input
              inputMode="numeric"
              value={taxId}
              onChange={(event) => setTaxId(event.target.value.replace(/\D/g, "").slice(0, 12))}
              placeholder="Для выбора в СБИС"
            />
          </label>
          {kind === "domestic" && (
            <label>
              КПП
              <input
                inputMode="numeric"
                value={kpp}
                onChange={(event) => setKpp(event.target.value.replace(/\D/g, "").slice(0, 9))}
                placeholder="9 цифр"
              />
            </label>
          )}
          <label>
            Тип
            <select
              value={kind}
              onChange={(event) => changeKind(event.target.value as "international" | "domestic")}
            >
              <option value="international">Иностранный</option>
              <option value="domestic">Российский</option>
            </select>
          </label>
          <label>
            Страна
            <input
              maxLength={2}
              value={countryCode}
              onChange={(event) => setCountryCode(event.target.value.toUpperCase())}
            />
          </label>
          <label>
            Валюта
            <select
              value={currency}
              onChange={(event) => setCurrency(event.target.value as "EUR" | "USD" | "RUB")}
            >
              <option>EUR</option>
              <option>USD</option>
              <option>RUB</option>
            </select>
          </label>
          <p className="admin-hint wide">
            Название поставщика не используется для автоматического сопоставления растений. У
            каждого поставщика будет собственный набор ключей.
          </p>
        </div>
        <div className="dialog-actions">
          <button onClick={close}>Отмена</button>
          <button
            className="primary"
            disabled={
              !name.trim() ||
              saving ||
              (kind === "domestic" && taxId.length === 10 && kpp.length !== 9)
            }
            onClick={save}
          >
            {saving ? "Сохраняем…" : editing ? "Сохранить" : "Добавить"}
          </button>
        </div>
      </div>
      {deleteCandidate && (
        <ConfirmDialog
          title={
            deleteCandidate.active ? "Перенести поставщика в архив?" : "Восстановить поставщика?"
          }
          text={
            <>
              Поставщик <strong>«{deleteCandidate.name}»</strong>{" "}
              {deleteCandidate.active
                ? "перестанет предлагаться для новых закупок. Документы и сопоставления сохранятся."
                : "снова станет доступен для новых закупок."}
            </>
          }
          confirmLabel={
            deletingId === deleteCandidate.id
              ? "Сохраняем…"
              : deleteCandidate.active
                ? "В архив"
                : "Восстановить"
          }
          busy={deletingId > 0}
          onCancel={() => setDeleteCandidate(null)}
          onConfirm={() => void remove(deleteCandidate)}
        />
      )}
    </>
  );
}
