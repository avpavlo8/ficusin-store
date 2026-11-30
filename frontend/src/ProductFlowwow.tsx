import { useEffect, useId, useState } from "react";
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
  "name",
  "description",
  "price",
  "discount",
  "images",
  "stock",
  "productionTime",
]);
export function ProductFlowwow({
  value,
  linked,
  sku,
  stock,
  onChange,
}: {
  value: FlowwowChannel;
  linked?: string;
  sku: string;
  stock: number;
  onChange: (value: FlowwowChannel) => void;
}) {
  const categoryId = useId();
  const [categories, setCategories] = useState<Array<{ id: string; name: string }>>([]);
  const [fields, setFields] = useState<FlowwowField[]>([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [revision, setRevision] = useState(0);
  const [lookupError, setLookupError] = useState("");
  const [checking, setChecking] = useState(false);
  const [identifier, setIdentifier] = useState(value.existingId ? `id:${value.existingId}` : "");

  const check = async () => {
    setChecking(true);
    setLookupError("");
    try {
      const { data } = await api<{
        data: {
          productId: number;
          offerId: string;
          name: string;
          description: string;
          subCategoryId: number;
          price: string;
          properties: Record<string, unknown>;
        };
      }>(
        `/api/v1/admin/flowwow/references?kind=existing&category=${encodeURIComponent(identifier.trim())}`,
      );
      const id = String(data.subCategoryId);
      onChange({
        ...value,
        existingId: String(data.productId),
        article: data.offerId || value.article,
        category: categories.find((category) => category.id === id) || { id, name: id },
        content: { name: data.name || "", description: data.description || "" },
        attributes: Object.fromEntries(
          Object.entries(data.properties || {}).filter(([key]) => !managed.has(key)),
        ),
      });
    } catch (error) {
      setLookupError((error as Error).message);
    } finally {
      setChecking(false);
    }
  };
  useEffect(() => {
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
  }, [revision]);
  useEffect(() => {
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
  }, [value.category.id, revision]);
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
    <div
      className="editor-fields editor-marketplace-specific"
      role="group"
      aria-label="Настройки Flowwow"
    >
      {linked ? (
        <p className="editor-secondary">Связана · Артикул {linked}</p>
      ) : (
        <>
          <div className="editor-channel-mode" role="group" aria-label="Создание или связь Flowwow">
            <button
              type="button"
              className="admin-action"
              aria-pressed={value.mode === "create"}
              onClick={() => {
                if (value.content) setIdentifier("");
                change(
                  value.content
                    ? {
                        mode: "create",
                        existingId: "",
                        content: undefined,
                        article: undefined,
                        category: { id: "", name: "" },
                        attributes: {},
                      }
                    : { mode: "create" },
                );
              }}
            >
              Создать новый
            </button>
            <button
              type="button"
              className="admin-action"
              aria-pressed={value.mode === "link"}
              onClick={() => change({ mode: "link" })}
            >
              Уже есть на Flowwow
            </button>
          </div>
          {value.mode === "link" && (
            <div className="editor-existing-card">
              <label>
                Артикул существующей карточки Flowwow
                <input
                  placeholder="Артикул продавца или id:…"
                  disabled={checking}
                  value={identifier}
                  onChange={(e) => {
                    setLookupError("");
                    setIdentifier(e.target.value);
                    change({ existingId: "", content: undefined });
                  }}
                />
              </label>
              <button
                type="button"
                className="admin-action"
                disabled={checking || !identifier.trim()}
                onClick={() => void check()}
              >
                {checking ? "Проверяем…" : "Проверить товар"}
              </button>
              {value.content && (
                <p className="editor-existing-found" role="status">
                  ✓ Карточка Flowwow найдена
                </p>
              )}
              {lookupError && (
                <p className="editor-secondary" role="alert">
                  {lookupError}
                </p>
              )}
            </div>
          )}
          <label>
            Артикул Flowwow
            <input
              value={value.article ?? sku}
              placeholder="Артикул сайта"
              maxLength={50}
              onChange={(e) => change({ article: e.target.value })}
            />
          </label>
        </>
      )}
      {!linked && value.mode === "link" && !value.content ? null : (
        <label htmlFor={categoryId}>
          Подкатегория Flowwow{linked ? "" : " *"}
          <select
            id={categoryId}
            disabled={Boolean(linked || (value.mode === "link" && value.content))}
            value={value.category.id}
            onChange={(e) =>
              change({
                category: categories.find((c) => c.id === e.target.value) || { id: "", name: "" },
                attributes: {},
              })
            }
          >
            <option value="">{linked ? "По карточке Flowwow" : "Выберите подкатегорию"}</option>
            {value.category.id && !categories.some((c) => c.id === value.category.id) && (
              <option value={value.category.id}>{value.category.name || value.category.id}</option>
            )}
            {categories.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </label>
      )}
      <p className="editor-secondary">Доступно на сайте · {stock} шт.</p>
      {value.content ? (
        <>
          <label>
            Название Flowwow
            <input
              value={value.content.name}
              onChange={(event) =>
                change({ content: { ...value.content!, name: event.target.value } })
              }
            />
          </label>
          <label>
            Описание Flowwow
            <textarea
              value={value.content.description}
              onChange={(event) =>
                change({ content: { ...value.content!, description: event.target.value } })
              }
            />
          </label>
        </>
      ) : (
        <p className="editor-secondary">Название, описание и до 6 фото берутся с сайта.</p>
      )}
      {loading && <p role="status">Загружаем поля Flowwow…</p>}
      {error && (
        <p role="alert">
          {error}{" "}
          <button type="button" className="admin-action" onClick={() => setRevision((v) => v + 1)}>
            Повторить загрузку
          </button>
        </p>
      )}
      {(linked || value.mode === "create" || value.content) &&
        fields
          .filter((f) => !managed.has(f.field))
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
