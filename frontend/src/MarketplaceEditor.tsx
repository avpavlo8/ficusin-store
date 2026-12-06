import { OzonModelField } from "./OzonModelField";
import { replaceMarketplaceCard, type RemoteMarketplaceCard } from "./marketplaceAutofill";
import { MarketplaceSellerArticle } from "./MarketplaceSellerArticle";
import { attributeRole, marketplaceSiteAttribute } from "./marketplaceAttributes";
import { CatalogChannel } from "./CatalogChannel";
import { useEffect, useState, type ReactNode } from "react";
import { AutoTextarea } from "./AutoTextarea";
import { NumericInput } from "./NumericInput";
import { ChannelReferencePicker } from "./ChannelReferencePicker";
import { api } from "./adminShared";
import { MarketplaceAttributeField, MarketplaceDictionary } from "./MarketplaceAttributeField";
import {
  wbDocumentsExcluded,
  type MarketplaceCommon,
  type MarketplaceChannel,
  type OzonAttribute,
} from "./catalogEditorChannels";

function ChannelAttributes({
  description,
  channel,
  value,
  onChange,
}: {
  description: string;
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
      (a.is_required || a.required) &&
      !attributeRole(a, channel) &&
      !marketplaceSiteAttribute(a.name),
  );
  const descriptionRequired =
    value.mode === "create" &&
    attributes.some(
      (a) => (a.is_required || a.required) && attributeRole(a, channel) === "description",
    );
  return (
    <>
      <label className="wide">
        Описание / аннотация{descriptionRequired && " *"}
        <AutoTextarea
          aria-label={`Описание ${channel === "wb" ? "Wildberries" : "Ozon"}`}
          aria-required={descriptionRequired}
          rows={3}
          value={value.description ?? description}
          onChange={(event) => onChange({ ...value, description: event.target.value })}
        />
      </label>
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
  onChange,
}: {
  label: string;
  kind: "brand" | "tnved";
  value: string;
  id?: number;
  marketplace: MarketplaceCommon;
  onChange: (value: string, id?: number) => void;
}) {
  const channel =
    !marketplace.ozon.publicationPaused &&
    (marketplace.ozon.enabled || !!marketplace.ozon.category.id || !marketplace.wb.category.id)
      ? "ozon"
      : "wb";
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
  flowwow,
  verifiedArticles = {},
  linked = {},
  candidates = {},
  productId,
  variantId,
  value,
  onChange,
  onArticleInput,
  onCardResolved,
  name,
  description,
}: {
  flowwow: ReactNode;
  linked?: Partial<Record<"wb" | "ozon", string>>;
  verifiedArticles?: Partial<Record<"wb" | "ozon", string>>;
  candidates?: Partial<Record<"wb" | "ozon", string[]>>;
  productId?: number;
  variantId?: number;
  value: MarketplaceCommon;
  onChange: (value: MarketplaceCommon) => void;
  onArticleInput: (channel: "wb" | "ozon", article: string) => void;
  onCardResolved: (channel: "wb" | "ozon", card: RemoteMarketplaceCard) => void;
  name: string;
  description: string;
}) {
  const patch = (p: Partial<MarketplaceCommon>) => onChange({ ...value, ...p });
  const editContent = (change: Partial<MarketplaceCommon>) => {
    const next = { ...value, ...change };
    const shared = !change.wb && !change.ozon;
    for (const channel of ["wb", "ozon"] as const) {
      if (
        (change[channel] || shared) &&
        next[channel].mode === "link" &&
        next[channel].articleCheck === "found"
      ) {
        next[channel] = { ...next[channel], updateLinkedContent: true };
      }
    }
    onChange(next);
  };
  const showFields = (channel: "wb" | "ozon") =>
    !value[channel].publicationPaused &&
    value[channel].articleCheck !== "pending" &&
    value[channel].articleCheck !== "failed" &&
    (linked[channel] !== "!ambiguous" ||
      value[channel].articleCheck === "found" ||
      Boolean(value[channel].confirmedNewArticle)) &&
    Boolean(
      linked[channel] ||
        value[channel].article?.trim() ||
        (value[channel].mode === "link" && value[channel].existingId),
    );

  return (
    <>
      <div className="editor-marketplace-grid" aria-label="Настройки площадок">
        {(["ozon", "wb"] as const).map((channel) => {
          const ch = value[channel],
            title = channel === "wb" ? "Wildberries" : "Ozon";
          const change = (v: MarketplaceChannel) => patch({ [channel]: v });
          const editArticle = (article: string) => {
            onArticleInput(channel, article);
            const same = Boolean(linked[channel]) && article.trim() === ch.linkedArticle;
            change({
              ...ch,
              article,
              gallery: undefined,
              galleryBase: undefined,
              galleryEdited: undefined,
              excludeDocuments: undefined,
              remoteExcludeDocuments: undefined,
              confirmedNewArticle: undefined,
              staleLinkId: undefined,
              publicationPaused: !article.trim() && (Boolean(linked[channel]) || undefined),
              mode: "create",
              enabled: Boolean(article.trim()) && !same,
              existingId: "",
              replaceLink: Boolean(linked[channel]) && !same && Boolean(article.trim()),
              articleCheck: article.trim() ? "pending" : undefined,
              updateLinkedContent: undefined,
            });
          };
          return (
            <section className="editor-marketplace-panel" key={channel} aria-label={title}>
              <h2>
                <CatalogChannel channel={channel} withName />
              </h2>
              {linked[channel] === "!ambiguous" && (
                <div className="editor-secondary">
                  <p>
                    У размера несколько артикулов {title}. Выберите один или введите другой для
                    проверки.
                  </p>
                  {(candidates[channel] || []).map((article) => (
                    <button
                      type="button"
                      className="admin-action"
                      key={article}
                      onClick={() => editArticle(article)}
                    >
                      {article}
                    </button>
                  ))}
                </div>
              )}
              <MarketplaceSellerArticle
                key={`${channel}:${variantId}`}
                channel={channel}
                article={
                  ch.article ?? ch.linkedArticle ?? (ch.mode === "link" ? ch.existingId : "")
                }
                existingOnly={linked[channel] === "!ambiguous" && !ch.confirmedNewArticle}
                check={ch.articleCheck}
                verifiedArticle={verifiedArticles[channel]}
                productId={productId}
                variantId={variantId}
                onInput={editArticle}
                onFailure={() => change({ ...ch, articleCheck: "failed" })}
                onResult={(remote, previousId) => {
                  const recovered =
                    channel === "wb" &&
                    !!previousId &&
                    previousId === linked.wb &&
                    ch.article?.trim() === ch.linkedArticle;
                  if (remote && recovered) {
                    const next = replaceMarketplaceCard(value, channel, remote);
                    if (next !== value)
                      onChange({
                        ...next,
                        wb: { ...next.wb, staleLinkId: previousId, replaceLink: true },
                      });
                  } else if (remote) onCardResolved(channel, remote);
                  else if (recovered)
                    change({
                      ...ch,
                      mode: "create",
                      enabled: true,
                      existingId: "",
                      replaceLink: true,
                      staleLinkId: previousId,
                      articleCheck: "absent",
                    });
                  else if (
                    channel === "wb" &&
                    linked.wb &&
                    linked.wb !== "!ambiguous" &&
                    ch.article?.trim() === ch.linkedArticle &&
                    !ch.staleLinkId
                  )
                    change({ ...ch, articleCheck: "failed", existingId: linked.wb });
                  else
                    change({
                      ...ch,
                      mode: "create",
                      enabled: true,
                      existingId: "",
                      articleCheck: "absent",
                      category: { id: "", name: "" },
                      attributes: {},
                    });
                }}
              />
              {ch.staleLinkId && ch.articleCheck === "absent" && (
                <p className="editor-secondary">Карточка будет создана после сохранения.</p>
              )}
              {linked[channel] === "!ambiguous" &&
                ch.articleCheck === "absent" &&
                ch.article?.trim() &&
                !ch.confirmedNewArticle &&
                !(candidates[channel] || []).includes(ch.article.trim()) && (
                  <button
                    type="button"
                    className="admin-action"
                    onClick={() =>
                      change({
                        ...ch,
                        enabled: true,
                        replaceLink: true,
                        confirmedNewArticle: ch.article?.trim(),
                      })
                    }
                  >
                    Создать по этому артикулу
                  </button>
                )}

              {showFields(channel) && (
                <div className="editor-marketplace-fields">
                  <ChannelReferencePicker
                    channel={channel}
                    label="Категория *"
                    ariaLabel={`Категория ${channel === "wb" ? "Wildberries" : "Ozon"} *`}
                    value={value[channel].category}
                    onChange={(category) =>
                      editContent({
                        [channel]: { ...value[channel], category, attributes: {} },
                      })
                    }
                  />
                  <label className="wide">
                    Название
                    <AutoTextarea
                      aria-label={`Название ${channel === "wb" ? "Wildberries" : "Ozon"}`}
                      rows={1}
                      value={
                        value[channel].name ??
                        (value.contentFromMarketplace ? value.name : value.name || name)
                      }
                      onChange={(event) =>
                        editContent({
                          [channel]: { ...value[channel], name: event.target.value },
                        })
                      }
                    />
                  </label>

                  {channel === "ozon" && (
                    <>
                      <OzonModelField
                        value={value.model}
                        onChange={(model) => editContent({ model })}
                      />
                      <label>
                        Единиц в одном товаре *
                        <NumericInput
                          min="1"
                          step="1"
                          value={value.units || ""}
                          onChange={(e) => editContent({ units: Number(e.target.value) })}
                        />
                      </label>
                    </>
                  )}

                  {channel === "wb" && (
                    <label className="wide editor-checkbox">
                      <input
                        type="checkbox"
                        checked={wbDocumentsExcluded(ch, linked.wb)}
                        onChange={(event) =>
                          editContent({ wb: { ...ch, excludeDocuments: event.target.checked } })
                        }
                      />
                      Документы, подтверждающие безопасность, не требуются
                    </label>
                  )}
                  <ChannelAttributes
                    description={
                      value.contentFromMarketplace
                        ? value.description
                        : value.description || description
                    }
                    key={`${channel}:${ch.category.id}:${ch.category.typeId}`}
                    channel={channel}
                    value={ch}
                    onChange={(next) => editContent({ [channel]: next })}
                  />
                </div>
              )}
            </section>
          );
        })}
        {flowwow}
      </div>
      {(showFields("ozon") || showFields("wb")) && (
        <fieldset className="editor-marketplace-common">
          <legend>Общие поля Ozon и Wildberries</legend>
          <div className="editor-fields">
            <DictionaryField
              key={`brand:${value.ozon.category.id}:${value.ozon.category.typeId}:${value.ozon.mode}`}
              label="Бренд"
              kind="brand"
              value={value.brand}
              id={value.brandId}
              marketplace={value}
              onChange={(brand, brandId) => editContent({ brand, brandId })}
            />
            <DictionaryField
              key={`tnved:${value.ozon.category.id}:${value.ozon.category.typeId}:${value.ozon.mode}`}
              label="ТН ВЭД"
              kind="tnved"
              value={value.tnved}
              id={value.tnvedId}
              marketplace={value}
              onChange={(tnved, tnvedId) => editContent({ tnved, tnvedId })}
            />
            <label>
              НДС
              <input readOnly value="Без НДС" />
            </label>
          </div>
        </fieldset>
      )}
    </>
  );
}
