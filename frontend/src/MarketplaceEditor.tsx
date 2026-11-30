import { marketplaceCardContent, type RemoteMarketplaceCard } from "./marketplaceAutofill";
import { MarketplaceSellerArticle } from "./MarketplaceSellerArticle";
import { MarketplaceExistingProductField } from "./MarketplaceExistingProductField";
import { attributeRole } from "./marketplaceAttributes";
import { useEffect, useState, type ReactNode } from "react";
import { AutoTextarea } from "./AutoTextarea";
import { NumericInput } from "./NumericInput";
import { ChannelReferencePicker } from "./ChannelReferencePicker";
import { api } from "./adminShared";
import { MarketplaceAttributeField, MarketplaceDictionary } from "./MarketplaceAttributeField";
import type {
  ChannelContent,
  MarketplaceCommon,
  MarketplaceChannel,
  OzonAttribute,
} from "./catalogEditorChannels";

function AdditionalAttributes({
  channel,
  value,
  onChange,
}: {
  channel: "ozon" | "wb";
  value: MarketplaceChannel;
  onChange: (v: MarketplaceChannel) => void;
}) {
  const [attributes, setAttributes] = useState<OzonAttribute[]>([]),
    [error, setError] = useState("");
  const id = value.category.id,
    typeId = value.category.typeId || 0;
  useEffect(() => {
    if (!id) return;
    let active = true;
    api<{ data: { result?: OzonAttribute[]; data?: OzonAttribute[] } }>(
      `/api/v1/admin/catalog-editor/references?channel=${channel}&kind=attributes&category=${id}&typeId=${typeId}`,
    )
      .then((r) => {
        if (active) {
          setAttributes(r.data.result || r.data.data || []);
          setError("");
        }
      })
      .catch((e) => {
        if (active) setError(e.message);
      });
    return () => {
      active = false;
    };
  }, [channel, id, typeId]);
  const extra = attributes.filter(
    (a) =>
      ((value.mode === "link" && value.content) || a.is_required || a.required) &&
      !attributeRole(a, channel) &&
      !/диаметр.*горш|диаметр.*кашпо/i.test(a.name),
  );
  return (
    <>
      {error && <p className="editor-secondary">{error}</p>}
      {extra.map((a) => (
        <MarketplaceAttributeField
          key={`${id}:${typeId}:${a.id || a.charcID}`}
          channel={channel}
          category={value.category}
          attribute={a}
          value={value.attributes?.[String(a.id || a.charcID)]}
          onChange={(newValue) =>
            onChange({
              ...value,
              attributes: { ...value.attributes, [String(a.id || a.charcID)]: newValue },
            })
          }
        />
      ))}
    </>
  );
}
function DictionaryField({
  label,
  kind,
  value,
  id,
  marketplace,
  channelOverride,
  onChange,
}: {
  label: string;
  kind: "brand" | "tnved";
  value: string;
  id?: number;
  marketplace: MarketplaceCommon;
  channelOverride?: "wb" | "ozon";
  onChange: (value: string, id?: number) => void;
}) {
  const channel =
    channelOverride ??
    (marketplace.ozon.mode === "create" &&
    (marketplace.ozon.enabled || !!marketplace.ozon.category.id || !marketplace.wb.category.id)
      ? "ozon"
      : "wb");
  const category = marketplace[channel].category;
  const [attribute, setAttribute] = useState<number>();
  const [error, setError] = useState("");
  useEffect(() => {
    if (channel !== "ozon" || !category.id) return;
    let active = true;
    api<{ data: { result: OzonAttribute[] } }>(
      `/api/v1/admin/catalog-editor/references?channel=ozon&kind=attributes&category=${category.id}&typeId=${category.typeId || 0}`,
    )
      .then((r) => {
        if (active) {
          setAttribute(r.data.result.find((a) => attributeRole(a, "ozon") === kind)?.id);
          setError("");
        }
      })
      .catch((e) => {
        if (active) setError(e.message);
      });
    return () => {
      active = false;
    };
  }, [channel, category.id, category.typeId, kind]);
  return (
    <div>
      {channel === "ozon" && !attribute ? (
        <label>
          {label} *
          <input
            value={value}
            onChange={(e) => onChange(e.target.value)}
            placeholder="Сначала выберите категорию Ozon"
          />
        </label>
      ) : (
        <MarketplaceDictionary
          key={`${channel}:${category.id}:${category.typeId}:${attribute}`}
          label={`${label} *`}
          channel={channel}
          category={category}
          kind={channel === "ozon" ? "values" : kind}
          attribute={attribute}
          selected={value ? [{ value, id }] : []}
          onChange={(values) =>
            onChange(values[0]?.value || "", channel === "ozon" ? values[0]?.id : undefined)
          }
        />
      )}
      {error && (
        <p className="editor-secondary" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
export function MarketplaceEditor({
  linked = {},
  productId,
  variantId,
  value,
  onChange,
  onCardResolved,
  name,
  description,
  sku,
  flowwow,
}: {
  linked?: Partial<Record<"wb" | "ozon", string>>;
  productId?: number;
  variantId?: number;
  value: MarketplaceCommon;
  onChange: (value: MarketplaceCommon) => void;
  onCardResolved: (channel: "wb" | "ozon", card: RemoteMarketplaceCard) => void;
  name: string;
  description: string;
  sku: string;
  flowwow: ReactNode;
}) {
  return (
    <div className="editor-marketplace-grid" aria-label="Настройки площадок">
      {(["ozon", "wb"] as const).map((channel) => {
        const ch = value[channel];
        const title = channel === "wb" ? "Wildberries" : "Ozon";
        const currentLink = linked[channel];
        const change = (patch: Partial<MarketplaceChannel>) =>
          onChange({ ...value, [channel]: { ...ch, ...patch } });
        const content = ch.content || {
          name: value.name || name,
          description: value.description || description,
          brand: value.brand,
          brandId: value.brandId,
          tnved: value.tnved,
          tnvedId: value.tnvedId,
          model: value.model,
          units: value.units,
        };
        const changeContent = (patch: Partial<ChannelContent>) =>
          change({ content: { ...content, ...patch } });
        return (
          <section className="editor-marketplace-panel" key={channel} aria-label={title}>
            <h2>{title}</h2>
            {currentLink === "!ambiguous" ? (
              <p className="editor-secondary">
                Найдено несколько связей. Проверьте соответствие карточек.
              </p>
            ) : currentLink ? (
              <MarketplaceSellerArticle
                channel={channel}
                value={ch}
                fallback={currentLink}
                linked
                productId={productId}
                variantId={variantId}
                onChange={change}
                onResolved={(remote) => onCardResolved(channel, remote)}
              />
            ) : (
              <MarketplaceExistingProductField
                channel={channel}
                value={
                  ch.mode === "link"
                    ? ch.lookupVerified
                      ? ch.article || ch.existingId
                      : ch.existingId
                    : ""
                }
                onChange={(existingId) =>
                  change({
                    existingId,
                    mode: existingId.trim() ? "link" : "create",
                    enabled: existingId.trim() ? false : ch.enabled,
                    content: undefined,
                    lookupVerified: false,
                    article: undefined,
                  })
                }
                onResolved={(remote) => {
                  change({
                    mode: "link",
                    lookupVerified: true,
                    existingId:
                      channel === "wb"
                        ? remote.externalIds.productId
                        : `id:${remote.externalIds.productId}`,
                    article: remote.externalIds.offerId,
                    category: remote.card.channel.category,
                    attributes: remote.card.channel.attributes,
                    content: marketplaceCardContent(remote),
                  });
                }}
              />
            )}
            <div className="editor-marketplace-fields">
              <ChannelReferencePicker
                channel={channel}
                label="Категория *"
                ariaLabel={`Категория ${title} *`}
                value={ch.category}
                onChange={(category) => change({ category, attributes: {} })}
              />
              <label>
                Название
                <AutoTextarea
                  aria-label={`Название ${title}`}
                  value={content.name}
                  rows={1}
                  onChange={(event) => changeContent({ name: event.target.value })}
                />
              </label>
              <label>
                Описание
                <AutoTextarea
                  aria-label={`Описание ${title}`}
                  value={content.description}
                  rows={3}
                  onChange={(event) => changeContent({ description: event.target.value })}
                />
              </label>
              <DictionaryField
                label="Бренд"
                kind="brand"
                value={content.brand}
                id={content.brandId}
                marketplace={value}
                channelOverride={channel}
                onChange={(brand, brandId) => changeContent({ brand, brandId })}
              />
              <DictionaryField
                label="ТН ВЭД"
                kind="tnved"
                value={content.tnved}
                id={content.tnvedId}
                marketplace={value}
                channelOverride={channel}
                onChange={(tnved, tnvedId) => changeContent({ tnved, tnvedId })}
              />
              {channel === "ozon" && (
                <>
                  <label>
                    Название модели *
                    <input
                      value={content.model}
                      onChange={(event) => changeContent({ model: event.target.value })}
                    />
                  </label>
                  <label>
                    Единиц в одном товаре *
                    <NumericInput
                      min="1"
                      step="1"
                      value={content.units || ""}
                      onChange={(event) =>
                        changeContent({ units: Number(event.target.value) || 0 })
                      }
                    />
                  </label>
                </>
              )}
              <AdditionalAttributes
                key={`${ch.category.id}:${ch.category.typeId}`}
                channel={channel}
                value={ch}
                onChange={change}
              />
            </div>
            {!currentLink && ch.mode === "create" && (
              <button
                type="button"
                className="admin-action editor-create-destination"
                aria-pressed={ch.enabled}
                disabled={!ch.enabled && !ch.category.id}
                onClick={() => change({ enabled: !ch.enabled, article: undefined })}
              >
                {ch.enabled ? `${title} · к созданию` : `Создать на ${title}`}
              </button>
            )}
            {!currentLink && ch.mode === "create" && ch.enabled && sku && (
              <small className="editor-secondary">Артикул новой карточки · {sku}</small>
            )}
          </section>
        );
      })}
      <section className="editor-marketplace-panel" aria-label="Flowwow">
        <h2>Flowwow</h2>
        {flowwow}
      </section>
    </div>
  );
}
