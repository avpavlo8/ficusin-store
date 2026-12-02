import { useEffect, useState } from "react";
import { AdminProductSearch } from "./AdminProductSearch";
import type { AdminVariant } from "./AdminPim";
import type { Product } from "./adminTypes";
import { api, Dialog } from "./adminShared";

type MergeRequest = {
  mergeCards: true;
  targetProductId: number;
  sourceProductIds: number[];
  reviewedIdentity: string;
  expectedSkus: string[];
};
type Preview = {
  ready: boolean;
  blockers: string[];
  identityWarning?: string;
  targetRevision: string;
  sourceRevision: string;
};
export function EditorMergeCards({
  target,
  candidates,
  fixedSource,
  onSwap,
  onClose,
  onMerged,
}: {
  target: Product;
  candidates: Product[];
  fixedSource?: Product;
  onSwap?: () => void;
  onClose: () => void;
  onMerged: () => void;
}) {
  const [sourceId, setSourceId] = useState(fixedSource?.id || 0);
  const [revision, setRevision] = useState(0);
  const [check, setCheck] = useState<{
    request: MergeRequest;
    preview: Preview;
    sizes: string[];
  } | null>(null);
  const [confirmed, setConfirmed] = useState(false);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    if (!sourceId) return;
    const controller = new AbortController();
    const read = async () => {
      const [to, from] = await Promise.all(
        [target.id, sourceId].map((id) =>
          api<{ variants: AdminVariant[] }>(`/api/v1/admin/products/${id}/variants`, {
            signal: controller.signal,
          }),
        ),
      );
      const active = from.variants.filter((row) => !row.archived);
      const request: MergeRequest = {
        mergeCards: true,
        targetProductId: target.id,
        sourceProductIds: [sourceId],
        reviewedIdentity: target.name,
        expectedSkus: [...to.variants.filter((row) => !row.archived), ...active].map(
          (row) => row.sku,
        ),
      };
      const preview = await api<Preview>("/api/v1/admin/products/merge-published/preview", {
        method: "POST",
        body: JSON.stringify(request),
        signal: controller.signal,
      });
      if (!controller.signal.aborted)
        setCheck({ request, preview, sizes: active.map((row) => row.label || row.sku) });
    };
    void read().catch((cause) => {
      if (!controller.signal.aborted) setError((cause as Error).message);
    });
    return () => controller.abort();
  }, [sourceId, target.id, target.name, revision]);
  const choose = (value: string) => {
    setSourceId(Number(value));
    setCheck(null);
    setConfirmed(false);
    setError("");
  };
  const merge = async () => {
    if (!check?.preview.ready || (check.preview.identityWarning && !confirmed) || saving) return;
    setSaving(true);
    setError("");
    try {
      const { targetRevision, sourceRevision, identityWarning } = check.preview;
      await api("/api/v1/admin/products/merge-published", {
        method: "POST",
        body: JSON.stringify({
          ...check.request,
          targetRevision,
          sourceRevision,
          identityConfirmation: identityWarning || "",
        }),
      });
      onMerged();
    } catch (cause) {
      setCheck(null);
      setConfirmed(false);
      setError((cause as Error).message);
      setSaving(false);
    }
  };
  return (
    <Dialog
      title="Объединить карточки"
      className="editor-merge-cards"
      onClose={() => {
        if (!saving) onClose();
      }}
    >
      <p>
        Основная карточка · <strong>{target.name}</strong>
      </p>
      {fixedSource ? (
        <div>
          <p>
            Добавить · <strong>{fixedSource.name}</strong>
          </p>
          <button type="button" className="text-button" disabled={saving} onClick={onSwap}>
            Поменять местами
          </button>
        </div>
      ) : (
        <label>
          Какую карточку добавить
          <AdminProductSearch
            label="Какую карточку добавить"
            value={sourceId ? String(sourceId) : ""}
            clearOnSearch
            disabled={saving}
            options={candidates
              .filter((row) => row.id !== target.id && row.status !== "archived")
              .map((row) => ({
                value: String(row.id),
                name: row.name,
                detail: [row.variantLabel, row.sku].filter(Boolean).join(" · "),
                search: row.latinName,
              }))}
            onChange={choose}
          />
        </label>
      )}
      {sourceId > 0 && !check && !error && <p role="status">Проверяем размеры…</p>}
      {check && <p>Перейдут в основную карточку · {check.sizes.join(", ")}</p>}
      {check?.preview.identityWarning && (
        <label className="admin-checkbox">
          <input
            type="checkbox"
            checked={confirmed}
            disabled={saving}
            onChange={(event) => setConfirmed(event.target.checked)}
          />
          Виды различаются. Подтверждаю объединение.
        </label>
      )}
      {check?.preview.blockers.map((reason) => (
        <p role="alert" key={reason}>
          {reason}
        </p>
      ))}
      {error && (
        <p role="alert">
          {error}{" "}
          <button
            type="button"
            onClick={() => {
              setError("");
              setRevision((v) => v + 1);
            }}
          >
            Проверить ещё раз
          </button>
        </p>
      )}
      <div className="dialog-actions">
        <button type="button" disabled={saving} onClick={onClose}>
          Отмена
        </button>
        <button
          type="button"
          className="admin-primary"
          disabled={
            saving || !check?.preview.ready || Boolean(check.preview.identityWarning && !confirmed)
          }
          onClick={() => void merge()}
        >
          Объединить
        </button>
      </div>
    </Dialog>
  );
}
