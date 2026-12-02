import { useEffect, useState } from "react";
import { Dialog, api } from "./adminShared";
import type { Product } from "./adminTypes";
import type { AdminVariant } from "./AdminPim";

type Preview = {
  ready: boolean;
  identityWarning?: string;
  blockers: string[];
  sourceRevision: string;
  targetRevision: string;
};
export function AttachSizeDialog({
  products: [target, source],
  onClose,
  onMerged,
}: {
  products: Product[];
  onClose: () => void;
  onMerged: () => void;
}) {
  const [sizes, setSizes] = useState<AdminVariant[]>([]);
  const [selected, select] = useState(0);
  const [replace, setReplace] = useState(0);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [confirmed, confirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);
  const [working, setWorking] = useState(false);
  useEffect(() => {
    let active = true;
    setSizes([]);
    setPreview(null);
    confirm(false);
    setError("");
    setWorking(true);
    Promise.all(
      [target, source].map((p) =>
        api<{ variants: AdminVariant[] }>(`/api/v1/admin/products/${p.id}/variants`),
      ),
    )
      .then((result) => {
        if (!active) return;
        const [dest, src] = result.map((r) => r.variants.filter((v) => !v.archived));
        setSizes([...dest, ...src]);
        select((previous) =>
          src.some((v) => v.id === previous) ? previous : src.length === 1 ? src[0].id : 0,
        );
        if (!src.length) setError("В исходной карточке нет активных размеров.");
      })
      .catch((e: Error) => {
        if (active) setError(e.message);
      })
      .finally(() => {
        if (active) setWorking(false);
      });
    return () => {
      active = false;
    };
  }, [source, target, reload]);
  const sourceSizes = sizes.filter((s) => s.productId === source.id),
    targetSizes = sizes.filter((s) => s.productId === target.id);
  useEffect(() => {
    let active = true;
    setPreview(null);
    confirm(false);
    if (!sizes.some((v) => v.id === selected && v.productId === source.id)) return;
    setError("");
    setWorking(true);
    api<Preview>("/api/v1/admin/products/merge-published/preview", {
      method: "POST",
      body: JSON.stringify({
        targetProductId: target.id,
        sourceProductIds: [source.id],
        sourceVariantId: selected,
        replaceVariantId: replace,
        expectedSkus: sizes.map((v) => v.sku),
        reviewedIdentity: target.name,
      }),
    })
      .then((result) => {
        if (active) setPreview(result);
      })
      .catch((e: Error) => {
        if (active) setError(e.message);
      })
      .finally(() => {
        if (active) setWorking(false);
      });
    return () => {
      active = false;
    };
  }, [target, source, selected, replace, sizes]);
  async function merge() {
    if (!preview?.ready || busy || (preview.identityWarning && !confirmed)) return;
    setBusy(true);
    try {
      await api("/api/v1/admin/products/merge-published", {
        method: "POST",
        body: JSON.stringify({
          targetProductId: target.id,
          sourceProductIds: [source.id],
          sourceVariantId: selected,
          replaceVariantId: replace,
          expectedSkus: sizes.map((v) => v.sku),
          reviewedIdentity: target.name,
          targetRevision: preview.targetRevision,
          sourceRevision: preview.sourceRevision,
          identityConfirmation: confirmed ? preview.identityWarning : undefined,
        }),
      });
      onMerged();
    } catch (e) {
      setError((e as Error).message);
      setPreview(null);
      confirm(false);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      title="Добавление существующего размера"
      className="attach-size-dialog"
      onClose={() => {
        if (!busy) onClose();
      }}
    >
      <p>
        <strong>{source.name}</strong> → <strong>{target.name}</strong>
      </p>
      {sourceSizes.length === 1 ? (
        <p>
          Перенести {sourceSizes[0].label} · артикул {sourceSizes[0].sku}. Исходная карточка
          исчезнет из каталога.
        </p>
      ) : (
        sourceSizes.map((v) => (
          <label className="attach-choice" key={v.id}>
            <input
              disabled={busy}
              type="radio"
              name="attach-size"
              checked={selected === v.id}
              onChange={() => select(v.id)}
            />
            Перенести {v.label}
          </label>
        ))
      )}
      {targetSizes.length > 1 && (
        <details>
          <summary>Замена пустого размера</summary>
          <select
            disabled={busy}
            aria-label="Замена пустого размера"
            value={replace}
            onChange={(e) => setReplace(+e.target.value)}
          >
            <option value={0}>Сохранить все</option>
            {targetSizes.map((v) => (
              <option key={v.id} value={v.id}>
                {v.label} · {v.sku}
              </option>
            ))}
          </select>
        </details>
      )}
      {preview?.identityWarning && (
        <label className="attach-choice">
          <input
            type="checkbox"
            disabled={busy}
            checked={confirmed}
            onChange={(e) => confirm(e.target.checked)}
          />
          <span>
            Названия или виды различаются. Перенести размер с описанием основной карточки.
          </span>
        </label>
      )}
      {preview?.identityWarning && source.latinName !== target.latinName && (
        <small>
          {source.latinName || "Вид не указан"} → {target.latinName || "Вид не указан"}
        </small>
      )}
      {working && <small role="status">Проверяем размеры…</small>}
      {error && <p role="alert">{error}</p>}
      {preview?.blockers.map((b) => (
        <p role="alert" key={b}>
          {b.replace(/^некорректные данные:\s*/i, "")}
        </p>
      ))}
      <div className="dialog-actions">
        {error || preview?.blockers.length ? (
          <button disabled={busy || working} onClick={() => setReload((n) => n + 1)}>
            Обновить проверку
          </button>
        ) : null}
        <button
          disabled={
            busy || working || !preview?.ready || Boolean(preview.identityWarning && !confirmed)
          }
          onClick={() => void merge()}
        >
          Перенести размер
        </button>
      </div>
    </Dialog>
  );
}
