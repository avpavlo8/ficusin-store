import { ChannelReferencePicker } from "./ChannelReferencePicker";
import { flowwowDimension, isFlowwowDimension, changeDimensionUnit } from "./flowwowDimensions";
import type { RemoteMarketplaceCard } from "./marketplaceAutofill";
import { AutoTextarea } from "./AutoTextarea";
import { MarketplaceSellerArticle } from "./MarketplaceSellerArticle";
import { CatalogChannel } from "./CatalogChannel";
import { useEffect, useEffectEvent, useState } from "react";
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
  value,
  linked,
  productId,
  variantId,
  siteName,
  siteAttributes,
  onDescriptionRequired,
  onRemoteDescription,
  stock,
  onChange,
}: {
  value: FlowwowChannel;
  linked?: string;
  productId?: number;
  variantId?: number;
  siteName: string;
  siteAttributes: Record<string, unknown>;
  onDescriptionRequired: (required: boolean) => void;
  onRemoteDescription: (description: string | undefined) => void;
  stock: number;
  onChange: (value: FlowwowChannel) => void;
}) {
  const [categories, setCategories] = useState<Array<{ id: string; name: string }>>([]);
  const [fields, setFields] = useState<FlowwowField[]>([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [revision, setRevision] = useState(0);
  const article = value.publicationPaused ? "" : (value.article ?? linked ?? "");
  const [linkedCard, setLinkedCard] = useState<RemoteMarketplaceCard | null>(null);
  const readArticle =
    !value.publicationPaused && (article === linked || (value.mode === "link" && value.existingId))
      ? article
      : undefined;
  const live =
    linkedCard &&
    readArticle &&
    linkedCard.externalIds.offerId === readArticle &&
    (!value.existingId || value.existingId === linkedCard.externalIds.productId)
      ? linkedCard.card.channel
      : undefined;
  const category = value.category.id ? value.category : (live?.category ?? value.category);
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
      if (!category.id) return;
      setLoading(true);
      setError("");
      void api<{ data: FlowwowField[] }>(
        `/api/v1/admin/flowwow/references?kind=attributes&category=${encodeURIComponent(category.id)}`,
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
  }, [category.id, revision, showFields]);
  const requiredAlternatives = new Set(
    fields.filter((f) => f.required).flatMap((f) => f.dependsOn ?? []),
  );
  const reportDescription = useEffectEvent(onDescriptionRequired);
  useEffect(() => {
    reportDescription(
      showFields &&
        fields.some((f) => f.field === "description" && f.required && !f.dependsOn?.length),
    );
    return () => reportDescription(false);
  }, [fields, showFields]);
  const reportRemote = useEffectEvent(onRemoteDescription);
  const remoteDescription = live ? linkedCard?.card.description : undefined;
  useEffect(() => {
    reportRemote(remoteDescription);
    return () => reportRemote(undefined);
  }, [remoteDescription]);
  const change = (patch: Partial<FlowwowChannel>) => onChange({ ...value, ...patch });
  const attribute = (field: string, v: unknown) => {
    const attributes = { ...value.attributes };
    if (v === undefined || v === "") delete attributes[field];
    else {
      attributes[field] = v;
      // A linked product may still have the mutually exclusive old choice on
      // Flowwow. Persist an explicit clear when its replacement is selected.
      if (!Array.isArray(v) || v.length > 0) {
        const selected = fields.find((f) => f.field === field);
        for (const other of fields) {
          if (
            !managed.has(other.field) &&
            (selected?.dependsOn?.includes(other.field) || other.dependsOn?.includes(field))
          ) {
            attributes[other.field] = null;
          }
        }
      }
    }
    change({ attributes, category });
  };
  const control = (f: FlowwowField) => {
    const required = f.required && !f.dependsOn?.length;
    const manual = value.attributes?.[f.field];
    const automatic = flowwowDimension(f, siteAttributes);
    const v =
      manual === null
        ? undefined
        : (manual ?? automatic ?? value.remoteDimensions?.[f.field] ?? live?.attributes?.[f.field]);
    const reset = automatic !== undefined && manual !== undefined && (
      <button
        type="button"
        className="admin-action"
        aria-label={`Взять из размера: ${f.name}`}
        onClick={() => attribute(f.field, undefined)}
      >
        Взять из размера
      </button>
    );
    if (f.type === "compliance_documents")
      return (
        <FlowwowDocuments
          field={f}
          value={v}
          onChange={(documents) => attribute(f.field, documents)}
        />
      );
    if (f.type === "bool")
      return (
        <select
          aria-required={required}
          value={v === undefined ? "" : v === 0 ? "false" : v === 1 ? "true" : String(v)}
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
          aria-required={required}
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
      const selectedUnit = f.measure?.find((unit) => unit.id === m.measure) || f.measure?.[0];
      const min = Math.max(f.minValue ?? -Infinity, selectedUnit?.minValue ?? -Infinity);
      const max = Math.min(f.maxValue ?? Infinity, selectedUnit?.maxValue ?? Infinity);
      return (
        <span className="admin-form-grid">
          <input
            aria-required={required}
            aria-label={`${f.name}: значение`}
            type="number"
            min={Number.isFinite(min) ? min : undefined}
            max={Number.isFinite(max) ? max : undefined}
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
            onChange={(e) => {
              const measure = Number(e.target.value);
              attribute(f.field, {
                ...m,
                measure,
                ...(m.val !== undefined && {
                  val: changeDimensionUnit(f, m.val, m.measure, measure),
                }),
              });
            }}
          >
            {f.measure?.map((u) => (
              <option key={u.id} value={u.id}>
                {units[u.id] || String(u.id)}
              </option>
            ))}
          </select>
          {reset}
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
    if (f.type === "multitext" || f.type === "image")
      return (
        <textarea
          value={Array.isArray(v) ? v.join("\n") : ""}
          aria-required={required}
          placeholder={
            f.type === "image"
              ? "Публичная HTTPS-ссылка на каждое фото с новой строки"
              : "Каждое значение с новой строки"
          }
          onChange={(e) => attribute(f.field, e.target.value.split("\n"))}
          onBlur={(e) =>
            attribute(
              f.field,
              e.target.value
                .split("\n")
                .map((s) => s.trim())
                .filter(Boolean),
            )
          }
        />
      );
    if (f.type === "decimal")
      return (
        <>
          <input
            type="number"
            step="any"
            min={f.minValue}
            max={f.maxValue}
            value={typeof v === "number" ? v : ""}
            aria-label={f.name}
            aria-required={required}
            onChange={(e) =>
              attribute(f.field, e.target.value === "" ? undefined : Number(e.target.value))
            }
          />
          {reset}
        </>
      );
    if (f.type === "text")
      return (
        <input
          aria-required={required}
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
        readLinkedArticle={readArticle}
        check={value.articleCheck}
        productId={productId}
        variantId={variantId}
        onInput={(typed) => {
          const same = Boolean(linked) && typed.trim() === linked;
          change({
            gallery: undefined,
            galleryBase: undefined,
            remoteDimensions: undefined,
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
        onLinkedRead={setLinkedCard}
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
                  attributes: Object.fromEntries(
                    Object.entries(card.card.channel.attributes || {}).filter(
                      ([field]) => !isFlowwowDimension(field),
                    ),
                  ),
                  remoteDimensions: Object.fromEntries(
                    Object.entries(card.card.channel.attributes || {}).filter(([field]) =>
                      isFlowwowDimension(field),
                    ),
                  ),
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
            if (value.articleGeneration?.retryable) {
              change({ articleGeneration: { candidate: value.articleGeneration.candidate } });
              return;
            }
            // Five random bytes cover every 12-digit number equally. Retry
            // values outside the desired range instead of reducing them modulo it.
            const bytes = new Uint8Array(5);
            let number: number;
            do {
              crypto.getRandomValues(bytes);
              number = bytes.reduce((n, byte) => n * 256 + byte, 0);
            } while (number < 100_000_000_000 || number > 999_999_999_999);
            const candidate = String(number);
            change({ articleGeneration: { candidate } });
          }}
        >
          {value.articleGeneration && !value.articleGeneration.error
            ? "Проверяем новый артикул…"
            : value.articleGeneration?.retryable
              ? "Повторить проверку артикула"
              : "Сгенерировать артикул"}
        </button>
      )}
      {value.articleGeneration && (
        <p role={value.articleGeneration.error ? "alert" : "status"}>
          Артикул {value.articleGeneration.candidate}.{" "}
          {value.articleGeneration.error ||
            (value.articleGeneration.retrySeconds
              ? `Flowwow ограничил частоту запросов. Повторим проверку через ${value.articleGeneration.retrySeconds} сек.`
              : "Проверяем доступность на Flowwow.")}{" "}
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
            Название Flowwow *
            <AutoTextarea
              aria-label="Название Flowwow"
              aria-required="true"
              maxLength={255}
              rows={1}
              value={value.name ?? (live ? linkedCard?.card.name : undefined) ?? siteName}
              onChange={(e) => change({ name: e.target.value })}
            />
          </label>
          <p className="editor-secondary">Остаток {stock} шт.</p>

          <ChannelReferencePicker
            channel="flowwow"
            label="Подкатегория Flowwow *"
            ariaLabel="Подкатегория Flowwow"
            items={categories}
            required
            disabled={Boolean(
              ((linked && !value.replaceLink) || value.articleCheck === "found") && category.id,
            )}
            value={categories.find((option) => option.id === category.id) ?? category}
            onChange={(next) => {
              if (next.id !== category.id) change({ category: next, attributes: {} });
            }}
          />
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
                  (f.required ||
                    requiredAlternatives.has(f.field) ||
                    (isFlowwowDimension(f.field) &&
                      (flowwowDimension(f, siteAttributes) !== undefined ||
                        value.attributes?.[f.field] != null ||
                        value.remoteDimensions?.[f.field] != null ||
                        live?.attributes?.[f.field] != null))),
              )
              .map((f) => {
                const group = ["measure", "consist", "compliance_documents"].includes(f.type);
                const Wrapper = group ? "div" : "label";
                return (
                  <Wrapper
                    key={f.field}
                    role={group ? "group" : undefined}
                    aria-label={group ? f.name : undefined}
                  >
                    {f.name}
                    {f.required && !f.dependsOn?.length ? " *" : ""}
                    {control(f)}
                    {f.dependsOn?.length ? (
                      <small>
                        Выберите одно из полей:{" "}
                        {[
                          f.name,
                          ...f.dependsOn.map(
                            (id) => fields.find((other) => other.field === id)?.name || id,
                          ),
                        ].join(" / ")}
                        .
                      </small>
                    ) : null}
                  </Wrapper>
                );
              })}
          </div>
        </div>
      )}
    </section>
  );
}
type FlowwowDocument = { type?: string | number; link?: string | null };

function FlowwowDocuments({
  field,
  value,
  onChange,
}: {
  field: FlowwowField;
  value: unknown;
  onChange: (documents: FlowwowDocument[]) => void;
}) {
  const documents: FlowwowDocument[] = Array.isArray(value) ? value : [];
  const update = (index: number, patch: Partial<FlowwowDocument>) =>
    onChange(documents.map((doc, i) => (i === index ? { ...doc, ...patch } : doc)));
  return (
    <span>
      {documents.map((doc, i) => (
        <span className="admin-form-grid" key={i}>
          <select
            aria-label={`Документ ${i + 1}: тип`}
            value={doc.type ?? ""}
            onChange={(e) =>
              update(i, {
                type: field.values?.find((option) => String(option.id) === e.target.value)?.id,
              })
            }
          >
            <option value="">Выберите тип документа</option>
            {field.values?.map((option) => (
              <option key={option.id} value={option.id}>
                {option.name}
              </option>
            ))}
          </select>
          <input
            aria-label={`Документ ${i + 1}: ссылка`}
            maxLength={255}
            placeholder="Ссылка на документ"
            value={doc.link ?? ""}
            onChange={(e) => update(i, { link: e.target.value || null })}
          />
          <button
            type="button"
            className="admin-action"
            onClick={() => onChange(documents.filter((_, n) => n !== i))}
          >
            Удалить документ
          </button>
        </span>
      ))}
      {(!field.maxItems || documents.length < field.maxItems) && (
        <button type="button" className="admin-action" onClick={() => onChange([...documents, {}])}>
          Добавить документ
        </button>
      )}
    </span>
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
