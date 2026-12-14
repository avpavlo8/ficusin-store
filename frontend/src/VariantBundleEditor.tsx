import { useEffect, useState } from "react";
import { AdminProductSearch } from "./AdminProductSearch";
import { api, money } from "./adminShared";

export type VariantBundle = {
  discount: number;
  parts: { sku: string; quantity: number }[];
  cost?: number;
};
type Option = { sku: string; name: string; priceMinor: number; cost: number | null };

function bundlePriceRubles(totalMinor: number, discount: number) {
  const discountBasisPoints = Math.round(discount * 100);
  return Math.round((totalMinor * (10000 - discountBasisPoints)) / 1000000);
}

export function VariantBundleEditor({
  value,
  sku,
  onChange,
}: {
  value?: VariantBundle | null;
  sku: string;
  onChange: (value: VariantBundle | null, price?: string) => void;
}) {
  const [options, setOptions] = useState<Option[]>([]);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const enabled = Boolean(value);
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    api<{ items: Option[] }>("/api/v1/admin/bundle-options", { signal: controller.signal })
      .then(({ items }) => {
        setOptions(items);
        setError("");
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(String(e.message));
      });
    return () => controller.abort();
  }, [enabled, retry]);
  const sum = (bundle: VariantBundle, field: "priceMinor" | "cost") => {
    let total = 0;
    for (const part of bundle.parts) {
      const amount = options.find((o) => o.sku === part.sku)?.[field];
      if (amount == null) return undefined;
      total += amount * part.quantity;
    }
    return total;
  };
  function edit(bundle: VariantBundle) {
    const total = sum(bundle, "priceMinor");
    onChange(
      bundle,
      total === undefined ? undefined : String(bundlePriceRubles(total, bundle.discount)),
    );
  }
  const available = options.filter(
    (o) => o.sku !== sku && !value?.parts.some((p) => p.sku === o.sku),
  );
  const total = value && sum(value, "priceMinor");
  const cost = value && sum(value, "cost");
  return (
    <section className="bundle-panel">
      <button
        type="button"
        className="bundle-switch"
        role="switch"
        aria-checked={enabled}
        onClick={() => onChange(enabled ? null : { parts: [], discount: 0 })}
      >
        <span aria-hidden="true" />
        Это комплект
      </button>
      {value && (
        <>
          {value.parts.map((part, index) => (
            <div className="bundle-part" key={part.sku}>
              <div className="bundle-part-name">
                <strong>{options.find((o) => o.sku === part.sku)?.name}</strong>
                <small>арт. {part.sku}</small>
              </div>
              <label>
                Количество
                <input
                  type="number"
                  min="1"
                  step="1"
                  value={part.quantity}
                  onChange={(e) =>
                    edit({
                      ...value,
                      parts: value.parts.map((p, i) =>
                        i === index ? { ...p, quantity: Number(e.target.value) } : p,
                      ),
                    })
                  }
                />
              </label>
              <button
                type="button"
                className="catalog-icon-button catalog-remove-button bundle-remove"
                aria-label={`Убрать артикул ${part.sku} из комплекта`}
                title="Убрать из комплекта"
                onClick={() => edit({ ...value, parts: value.parts.filter((_, i) => i !== index) })}
              >
                <svg
                  aria-hidden="true"
                  width="18"
                  height="18"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.8"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M3 6h18M9 6V3h6v3m-10 0 1 15h12l1-15M10 10v7m4-7v7" />
                </svg>
              </button>
            </div>
          ))}
          <AdminProductSearch
            label="Добавить товар в комплект"
            value=""
            options={available.map((o) => ({
              value: o.sku,
              name: o.name,
              detail: `арт. ${o.sku} · ${money.format(o.priceMinor / 100)}`,
            }))}
            onChange={(sku) => edit({ ...value, parts: [...value.parts, { sku, quantity: 1 }] })}
          />
          <label className="bundle-discount">
            Скидка комплекта, %
            <input
              type="number"
              min="0"
              max="100"
              step="0.01"
              value={value.discount}
              onChange={(e) => edit({ ...value, discount: Number(e.target.value) })}
            />
          </label>
          {total != null && (
            <p>
              По отдельности {money.format(total / 100)} · Цена комплекта{" "}
              <strong>{money.format(bundlePriceRubles(total, value.discount))}</strong>
            </p>
          )}
          <p>Себестоимость {cost == null ? "уточняется" : money.format(cost)}</p>
          {error && (
            <p role="alert">
              {error}{" "}
              <button type="button" onClick={() => setRetry(retry + 1)}>
                Повторить загрузку
              </button>
            </p>
          )}
        </>
      )}
    </section>
  );
}
