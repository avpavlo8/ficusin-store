import { useEffect, useId, useRef, useState } from "react";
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
  name,
  description,
  onChange,
}: {
  value: FlowwowChannel;
  linked?: string;
  sku: string;
  stock: number;
  name: string;
  description: string;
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
  const [identifier, setIdentifier] = useState(
    value.lookupVerified ? value.article || `id:${value.existingId}` : value.existingId,
  );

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
      setIdentifier(data.offerId || `id:${data.productId}`);
      onChange({
        ...value,
        existingId: String(data.productId),
        lookupVerified: true,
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
  const content = value.content || { name, description };
  const current = useRef({ value, onChange });
  useEffect(() => {
    current.current = { value, onChange };
  });
  const established = Boolean(value.category.id);
  useEffect(() => {
    if (!linked || linked === "!ambiguous" || established) return;
    const controller = new AbortController();
    void api<{ data: { subCategoryId: number; properties?: Record<string, unknown> } }>(
      `/api/v1/admin/flowwow/references?kind=existing&category=${encodeURIComponent("offer:" + linked)}`,
      { signal: controller.signal },
    )
      .then(({ data }) => {
        const { value, onChange } = current.current;
        if (controller.signal.aborted || value.category.id || !data?.subCategoryId) return;
        const id = String(data.subCategoryId);
        onChange({
          ...value,
          category: { id, name: "" },
          attributes: {
            ...Object.fromEntries(
              Object.entries(data.properties || {}).filter(([key]) => !managed.has(key)),
            ),
            ...value.attributes,
          },
        });
      })
      .catch(() => {});
    return () => controller.abort();
  }, [established, linked]);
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
    <div className="editor-marketplace-fields" role="group" aria-label="Настройки Flowwow">
      <div className="editor-existing-card">
        <label>
          Артикул
          <input
            aria-label="Артикул Flowwow"
            placeholder="Артикул продавца или id:…"
            readOnly={Boolean(linked)}
            disabled={checking}
            value={linked || identifier}
            onChange={(event) => {
              const identifier = event.target.value;
              setLookupError("");
              setIdentifier(identifier);
              change({
                mode: identifier.trim() ? "link" : "create",
                existingId: identifier,
                enabled: identifier.trim() ? false : value.enabled,
                content: undefined,
                lookupVerified: false,
                article: undefined,
              });
            }}
          />
        </label>
        {!linked && identifier.trim() && (
          <button
            type="button"
            className="admin-action"
            disabled={checking}
            onClick={() => void check()}
          >
            {checking ? "Проверяем…" : "Проверить товар"}
          </button>
        )}
        {!linked && value.mode === "link" && value.lookupVerified && (
          <p className="editor-existing-found" role="status">
            Карточка Flowwow найдена
          </p>
        )}
        {lookupError && (
          <p className="editor-secondary" role="alert">
            {lookupError}
          </p>
        )}
      </div>
      <label htmlFor={categoryId}>
        Подкатегория Flowwow{linked ? "" : " *"}
        <select
          id={categoryId}
          disabled={Boolean(linked || (value.mode === "link" && value.lookupVerified))}
          value={value.category.id}
          onChange={(event) =>
            change({
              category: categories.find((item) => item.id === event.target.value) || {
                id: "",
                name: "",
              },
              attributes: {},
            })
          }
        >
          <option value="">{linked ? "По карточке Flowwow" : "Выберите подкатегорию"}</option>
          {value.category.id && !categories.some((item) => item.id === value.category.id) && (
            <option value={value.category.id}>{value.category.name || value.category.id}</option>
          )}
          {categories.map((item) => (
            <option key={item.id} value={item.id}>
              {item.name}
            </option>
          ))}
        </select>
      </label>
      <label>
        Название
        <input
          aria-label="Название Flowwow"
          value={content.name}
          onChange={(event) => change({ content: { ...content, name: event.target.value } })}
        />
      </label>
      <label>
        Описание
        <textarea
          aria-label="Описание Flowwow"
          rows={3}
          value={content.description}
          onChange={(event) => change({ content: { ...content, description: event.target.value } })}
        />
      </label>
      <p className="editor-secondary">Доступно на сайте · {stock} шт.</p>
      {loading && <p role="status">Загружаем поля Flowwow…</p>}
      {error && (
        <p role="alert">
          {error}{" "}
          <button type="button" className="admin-action" onClick={() => setRevision((v) => v + 1)}>
            Повторить загрузку
          </button>
        </p>
      )}
      {fields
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
      {!linked && value.mode === "create" && (
        <button
          type="button"
          className="admin-action editor-create-destination"
          aria-pressed={value.enabled}
          disabled={!value.enabled && !value.category.id}
          onClick={() => change({ enabled: !value.enabled, article: undefined })}
        >
          {value.enabled ? "Flowwow · к созданию" : "Создать на Flowwow"}
        </button>
      )}
      {!linked && value.mode === "create" && value.enabled && sku && (
        <small className="editor-secondary">Артикул новой карточки · {sku}</small>
      )}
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
