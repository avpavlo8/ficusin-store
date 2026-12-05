import { MarketplacePhotoGallery, type MarketplacePhotoProps } from "./MarketplacePhotoGallery";
import { AutoTextarea } from "./AutoTextarea";
import { MarketplaceSellerArticle } from "./MarketplaceSellerArticle";
import { CatalogChannel } from "./CatalogChannel";
import { useEffect, useState } from "react";
import { api } from "./adminShared";
import type { FlowwowChannel, FlowwowField } from "./flowwowTypes";
const units: Record<number, string> = {
  1: "шт.",
  2: "г",
  3: "см",
  4: "мл",
  5: "унции",
  6: "дюймы",
  7: "мин.",
  8: "ч",
  9: "дни",
  10: "недели",
  11: "месяцы",
  12: "годы",
};
const managed = new Set([
  "offerId",
  "productType",
  "subCategoryId",
  "name",
  "description",
  "price",
  "discount",
  "images",
  "stock",
  "productionTime",
]);
export function ProductFlowwow({
  sitePhotos,
  defaultPhotos,
  onPhotoBusy,
  value,
  linked,
  productId,
  variantId,
  siteName,
  siteDescription,
  stock,
  onChange,
}: {
  value: FlowwowChannel;
  linked?: string;
  productId?: number;
  variantId?: number;
  siteName: string;
  siteDescription: string;
  stock: number;
  onChange: (value: FlowwowChannel) => void;
} & MarketplacePhotoProps) {
  const [categories, setCategories] = useState<Array<{ id: string; name: string }>>([]);
  const [fields, setFields] = useState<FlowwowField[]>([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [revision, setRevision] = useState(0);
  const article = value.publicationPaused ? "" : (value.article ?? linked ?? "");
  const showFields = Boolean(
    !value.publicationPaused &&
      article.trim() &&
      (linked ||
        value.articleCheck === "found" ||
        value.articleCheck === "absent" ||
        value.category.id),
  );
  useEffect(() => {
    if (!showFields) return;
    let active = true;
    const timer = setTimeout(() => {
      setLoading(true);
      setError("");
      void api<{
        data: Array<{
          name: string;
          subCategories: Array<{ subCategoryId: number; name: string }>;
        }>;
      }>("/api/v1/admin/flowwow/references?kind=categories")
        .then((data) => {
          if (!Array.isArray(data.data)) throw new Error("Flowwow не вернул справочник категорий.");
          if (active)
            setCategories(
              data.data.flatMap((group) =>
                group.subCategories.map((c) => ({
                  id: String(c.subCategoryId),
                  name: `${group.name} / ${c.name}`,
                })),
              ),
            );
        })
        .catch((e) => {
          if (active) setError((e as Error).message);
        })
        .finally(() => {
          if (active) setLoading(false);
        });
    }, 0);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [revision, showFields]);
  useEffect(() => {
    if (!showFields) return;
    let active = true;
    const timer = setTimeout(() => {
      setFields([]);
      if (!value.category.id) return;
      setLoading(true);
      setError("");
      void api<{ data: FlowwowField[] }>(
        `/api/v1/admin/flowwow/references?kind=attributes&category=${encodeURIComponent(value.category.id)}`,
      )
        .then((data) => {
          if (!Array.isArray(data.data)) throw new Error("Flowwow не вернул поля подкатегории.");
          if (active) setFields(data.data);
        })
        .catch((e) => {
          if (active) setError((e as Error).message);
        })
        .finally(() => {
          if (active) setLoading(false);
        });
    }, 0);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [value.category.id, revision, showFields]);
  const creating = value.mode === "create" && (!linked || value.replaceLink);
  const requiredAlternatives = new Set(
    fields.filter((f) => f.required && !managed.has(f.field)).flatMap((f) => f.dependsOn ?? []),
  );
  const change = (patch: Partial<FlowwowChannel>) => onChange({ ...value, ...patch });
  const attribute = (field: string, v: unknown) => {
    const attributes = { ...value.attributes };
    if (v === undefined || v === "") delete attributes[field];
    else attributes[field] = v;
    change({ attributes });
  };
  const control = (f: FlowwowField) => {
    const v = value.attributes?.[f.field];
    if (f.type === "compliance_documents")
      return (
        <p>Документы сохраняются из карточки Flowwow. Изменить их можно в кабинете Flowwow.</p>
      );
    if (f.type === "bool")
      return (
        <select
          value={v === undefined ? "" : String(v)}
          onChange={(e) =>
            attribute(f.field, e.target.value === "" ? undefined : e.target.value === "true")
          }
        >
          <option value="">Не задано</option>
          <option value="true">Да</option>
          <option value="false">Нет</option>
        </select>
      );
    if (f.type === "select" || f.type === "multiselect")
      return (
        <select
          multiple={f.type === "multiselect"}
          value={
            f.type === "multiselect" ? (Array.isArray(v) ? v.map(String) : []) : String(v ?? "")
          }
          onChange={(e) => {
            const ids = Array.from(e.target.selectedOptions)
              .map((o) => f.values?.find((x) => String(x.id) === o.value)?.id)
              .filter((x) => x !== undefined);
            attribute(f.field, f.type === "select" ? ids[0] : ids);
          }}
        >
          {f.type === "select" && <option value="">Выберите значение</option>}
          {f.values?.map((o) => (
            <option key={o.id} value={String(o.id)}>
              {o.name}
            </option>
          ))}
        </select>
      );
    if (f.type === "measure") {
      const m = (v || {}) as { val?: number; measure?: number };
      return (
        <span className="admin-form-grid">
          <input
            aria-label={`${f.name}: значение`}
            type="number"
            min={f.minValue}
            max={f.maxValue}
            step="any"
            value={m.val ?? ""}
            onChange={(e) =>
              attribute(
                f.field,
                e.target.value === ""
                  ? undefined
                  : { val: Number(e.target.value), measure: m.measure ?? f.measure?.[0]?.id },
              )
            }
          />
          <select
            aria-label={`${f.name}: единица измерения`}
            value={m.measure ?? f.measure?.[0]?.id ?? ""}
            onChange={(e) => attribute(f.field, { ...m, measure: Number(e.target.value) })}
          >
            {f.measure?.map((u) => (
              <option key={u.id} value={u.id}>
                {units[u.id] || String(u.id)}
              </option>
            ))}
          </select>
        </span>
      );
    }
    if (f.type === "consist")
      return (
        <FlowwowComposition
          value={Array.isArray(v) ? v : []}
          units={f.measure || []}
          onChange={(v) => attribute(f.field, v)}
        />
      );
    if (f.type === "multitext")
      return (
        <textarea
          value={Array.isArray(v) ? v.join("\n") : ""}
          placeholder="Каждое значение с новой строки"
          onChange={(e) => attribute(f.field, e.target.value.split("\n").filter(Boolean))}
        />
      );
    if (f.type === "decimal")
      return (
        <input
          type="number"
          step="any"
          min={f.minValue}
          max={f.maxValue}
          value={typeof v === "number" ? v : ""}
          onChange={(e) =>
            attribute(f.field, e.target.value === "" ? undefined : Number(e.target.value))
          }
        />
      );
    if (f.type === "text")
      return (
        <input
          value={typeof v === "string" ? v : ""}
          onChange={(e) => attribute(f.field, e.target.value)}
        />
      );
    return <span role="status">Поле пока не поддерживается. Обратитесь к администратору.</span>;
  };
  return (
    <section className="editor-marketplace-panel" aria-label="Flowwow">
      <h2>
        <CatalogChannel channel="flowwow" withName />
      </h2>
      <MarketplaceSellerArticle
        channel="flowwow"
        article={article}
        readLinkedArticle={linked === article && !value.publicationPaused ? linked : undefined}
        check={value.articleCheck}
        productId={productId}
        variantId={variantId}
        onInput={(typed) => {
          const same = Boolean(linked) && typed.trim() === linked;
          change({
            gallery: undefined,
            galleryBase: undefined,
            galleryEdited: undefined,
            article: typed,
            articleGeneration: undefined,
            publicationPaused: !typed.trim() && (Boolean(linked) || undefined),
            articleCheck: typed.trim() ? "pending" : undefined,
            enabled: Boolean(typed.trim()) && !same,
            existingId: "",
            mode: "create",
            replaceLink: Boolean(linked && !same && typed.trim()),
          });
        }}
        onFailure={() => change({ articleCheck: "failed" })}
        onResult={(card) =>
          change(
            card
              ? {
                  enabled: true,
                  mode: "link",
                  existingId: card.externalIds.productId,
                  name: card.card.name,
                  description: card.card.description,
                  category: card.card.channel.category,
                  attributes: card.card.channel.attributes,
                  articleCheck: "found",
                }
              : {
                  enabled: true,
                  mode: "create",
                  existingId: "",
                  category: { id: "", name: "" },
                  attributes: {},
                  articleCheck: "absent",
                  name: undefined,
                  description: undefined,
                },
          )
        }
      />
      {!linked && value.mode === "create" && (
        <button
          type="button"
          className="admin-action"
          disabled={
            value.articleCheck === "pending" ||
            Boolean(value.articleGeneration && !value.articleGeneration.error)
          }
          onClick={() => {
            const digits = crypto.getRandomValues(new Uint32Array(2));
            const candidate =
              String(100000 + (digits[0] % 900000)) + String(digits[1] % 1000000).padStart(6, "0");
            change({ articleGeneration: { candidate } });
          }}
        >
          {value.articleGeneration && !value.articleGeneration.error
            ? "Проверяем новый артикул…"
            : "Сгенерировать артикул"}
        </button>
      )}
      {value.articleGeneration?.error && (
        <p role="alert">
          {value.articleGeneration.error}{" "}
          <button
            type="button"
            className="admin-action"
            onClick={() => change({ articleGeneration: undefined })}
          >
            Отменить генерацию
          </button>
        </p>
      )}
      {showFields && (
        <div className="editor-marketplace-fields">
          <label>
            Название Flowwow
            <AutoTextarea
              aria-label="Название Flowwow"
              rows={1}
              value={value.name ?? siteName}
              onChange={(e) => change({ name: e.target.value })}
            />
          </label>
          <label>
            Описание Flowwow
            <AutoTextarea
              aria-label="Описание Flowwow"
              rows={3}
              value={value.description ?? siteDescription}
              onChange={(e) => change({ description: e.target.value })}
            />
          </label>
          <p className="editor-secondary">Остаток {stock} шт.</p>
          <MarketplacePhotoGallery
            key={article}
            channel="flowwow"
            value={value}
            article={article}
            expectedID={value.existingId || undefined}
            existing={
              value.articleCheck === "found" ||
              (value.articleCheck !== "absent" && Boolean(linked || value.mode === "link"))
            }
            productId={productId}
            variantId={variantId}
            defaultPhotos={defaultPhotos}
            sitePhotos={sitePhotos}
            onPhotoBusy={onPhotoBusy}
            onChange={change}
          />
          <label>
            Подкатегория Flowwow
            <select
              aria-label="Подкатегория Flowwow"
              disabled={Boolean(
                ((linked && !value.replaceLink) || value.articleCheck === "found") &&
                  value.category.id,
              )}
              value={value.category.id}
              onChange={(e) =>
                change({
                  category: categories.find((c) => c.id === e.target.value) || { id: "", name: "" },
                  attributes: {},
                })
              }
            >
              <option value="">Выберите подкатегорию</option>
              {categories.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </label>
          {loading && <p role="status">Загружаем поля Flowwow…</p>}
          {error && (
            <p role="alert">
              {error}{" "}
              <button
                type="button"
                className="admin-action"
                onClick={() => setRevision((v) => v + 1)}
              >
                Повторить загрузку
              </button>
            </p>
          )}
          <div className="admin-form-grid">
            {fields
              .filter(
                (f) =>
                  !managed.has(f.field) &&
                  (!creating || f.required || requiredAlternatives.has(f.field)),
              )
              .map((f) => (
                <label key={f.field}>
                  {f.name}
                  {f.required ? " *" : ""}
                  {control(f)}
                  {f.dependsOn?.length ? (
                    <small>Заполните это поле либо альтернативное: {f.dependsOn.join(", ")}.</small>
                  ) : null}
                </label>
              ))}
          </div>
        </div>
      )}
    </section>
  );
}
function FlowwowComposition({
  value,
  units: options,
  onChange,
}: {
  value: unknown[];
  units: Array<{ id: number }>;
  onChange: (v: unknown[]) => void;
}) {
  const rows = value as Array<{ name: string; quantity: number; measure: number }>;
  return (
    <span>
      {rows.map((row, i) => (
        <span key={i} className="admin-form-grid">
          <input
            aria-label={`Состав ${i + 1}: название`}
            value={row.name}
            onChange={(e) =>
              onChange(rows.map((r, n) => (n === i ? { ...r, name: e.target.value } : r)))
            }
          />
          <input
            aria-label={`Состав ${i + 1}: количество`}
            type="number"
            min="1"
            value={row.quantity}
            onChange={(e) =>
              onChange(
                rows.map((r, n) => (n === i ? { ...r, quantity: Number(e.target.value) } : r)),
              )
            }
          />
          <select
            aria-label={`Состав ${i + 1}: единица`}
            value={row.measure}
            onChange={(e) =>
              onChange(
                rows.map((r, n) => (n === i ? { ...r, measure: Number(e.target.value) } : r)),
              )
            }
          >
            {options.map((o) => (
              <option key={o.id} value={o.id}>
                {units[o.id]}
              </option>
            ))}
          </select>
          <button
            type="button"
            className="admin-action"
            onClick={() => onChange(rows.filter((_, n) => n !== i))}
          >
            Удалить компонент
          </button>
        </span>
      ))}
      <button
        type="button"
        className="admin-action"
        onClick={() => onChange([...rows, { name: "", quantity: 1, measure: options[0]?.id ?? 1 }])}
      >
        Добавить компонент
      </button>
    </span>
  );
}
