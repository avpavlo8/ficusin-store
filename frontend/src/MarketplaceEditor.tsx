import { ProductFlowwow } from "./ProductFlowwow";
import { sharedTextInput, textTarget, type MarketplaceTextEdits } from "./marketplaceTexts";
import { OzonModelField } from "./OzonModelField";
import { replaceMarketplaceCard, type RemoteMarketplaceCard } from "./marketplaceAutofill";
import { MarketplaceSellerArticle } from "./MarketplaceSellerArticle";
import { attributeRole, marketplaceSiteAttribute } from "./marketplaceAttributes";
import { CatalogChannel } from "./CatalogChannel";
import { useEffect, useEffectEvent, useState, type ComponentProps } from "react";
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
  onRequired,
  channel,
  value,
  onChange,
}: {
  onRequired: (required: boolean) => void;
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
  const reportRequired = useEffectEvent(onRequired);
  useEffect(() => {
    reportRequired(
      attributes.some(
        (a) => (a.is_required || a.required) && attributeRole(a, channel) === "description",
      ),
    );
    return () => reportRequired(false);
  }, [attributes, channel]);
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
  onChange,
}: {
  label: string;
  kind: "brand" | "tnved";
  value: string;
  id?: number;
  marketplace: MarketplaceCommon;
  onChange: (value: string, id?: number) => void;
}) {
  const category = marketplace.ozon.category;
  const [attribute, setAttribute] = useState<number>();
  const [error, setError] = useState("");
  useEffect(() => {
    if (!category.id) return;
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
  }, [category.id, category.typeId, kind]);
  return (
    <div>
      {!attribute ? (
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
          key={`ozon:${category.id}:${category.typeId}:${attribute}`}
          label={`${label} *`}
          channel="ozon"
          category={category}
          kind="values"
          attribute={attribute}
          selected={value ? [{ value, id }] : []}
          onChange={(values) => onChange(values[0]?.value || "", values[0]?.id)}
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
  edits,
  onTextEdit,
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
  flowwow: Omit<
    ComponentProps<typeof ProductFlowwow>,
    "onDescriptionRequired" | "onRemoteDescription"
  >;
  edits?: MarketplaceTextEdits;
  onTextEdit: (field: keyof MarketplaceTextEdits, text: string) => void;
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
  const row = { marketplace: value, flowwow: flowwow.value };
  const targets = { ...linked, flowwow: flowwow.linked };
  const showFields = (channel: "wb" | "ozon" | "flowwow") => textTarget(row, channel, targets);
  const channels = (["ozon", "wb", "flowwow"] as const).filter(showFields);
  const titles = channels.filter((channel) => channel !== "flowwow");
  const [required, setRequired] = useState<Partial<Record<(typeof channels)[number], boolean>>>({});
  const [remoteDescription, setRemoteDescription] = useState<string>();
  const legacyText = (field: keyof MarketplaceTextEdits) =>
    value.contentFromMarketplace || value[field]?.trim() ? value[field] : undefined;
  const titleField = sharedTextInput(
    titles.map(
      (channel) => value[channel].name ?? legacyText("name") ?? value[channel].remoteText?.name,
    ),
    name,
    "На площадках разные названия",
    edits?.name,
  );
  const descField = sharedTextInput(
    channels.map((channel) =>
      channel === "flowwow"
        ? (flowwow.value.description ?? remoteDescription)
        : (value[channel].description ??
          legacyText("description") ??
          value[channel].remoteText?.description),
    ),
    description,
    "На площадках разные описания",
    edits?.description,
  );
  const descriptionRequired = channels.some((channel) => required[channel]);
  const reportRequired = (channel: (typeof channels)[number], flag: boolean) =>
    setRequired((prev) => (!!prev[channel] === flag ? prev : { ...prev, [channel]: flag }));

  return (
    <>
      {channels.length > 0 && (
        <div className="editor-fields">
          {titles.length > 0 && (
            <label className="wide">
              Название Ozon и Wildberries *
              <AutoTextarea
                aria-label="Название Ozon и Wildberries"
                aria-required="true"
                rows={1}
                {...titleField}
                onChange={(event) => onTextEdit("name", event.target.value)}
              />
            </label>
          )}
          <label className="wide">
            Описание для маркетплейсов{descriptionRequired && " *"}
            <AutoTextarea
              aria-label="Описание для маркетплейсов"
              maxLength={channels.includes("flowwow") ? 5000 : undefined}
              aria-required={descriptionRequired}
              rows={3}
              {...descField}
              onChange={(event) => onTextEdit("description", event.target.value)}
            />
          </label>
        </div>
      )}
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
              remoteText: undefined,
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
                        [channel]: {
                          ...ch,
                          category,
                          attributes: {},
                          ...(channel === "wb" && ch.category.id !== category.id
                            ? { brand: "", tnved: "" }
                            : {}),
                        },
                      })
                    }
                  />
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
                    <>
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
                      {(["brand", "tnved"] as const).map((field) => {
                        const selected = ch[field] ?? value[field];
                        return (
                          <MarketplaceDictionary
                            key={ch.category.id + ":" + field}
                            label={field === "brand" ? "Бренд Wildberries" : "ТН ВЭД Wildberries"}
                            channel="wb"
                            category={ch.category}
                            kind={field}
                            selected={selected ? [{ value: selected }] : []}
                            placeholder={field === "brand" ? "Без бренда" : undefined}
                            onChange={(values) =>
                              editContent({ wb: { ...ch, [field]: values[0]?.value || "" } })
                            }
                          />
                        );
                      })}
                    </>
                  )}
                  <ChannelAttributes
                    onRequired={(flag) => reportRequired(channel, flag)}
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
        <ProductFlowwow
          key={variantId}
          {...flowwow}
          onRemoteDescription={setRemoteDescription}
          onDescriptionRequired={(flag) => reportRequired("flowwow", flag)}
        />
      </div>
      {showFields("ozon") && (
        <fieldset className="editor-marketplace-common">
          <legend>Справочники Ozon</legend>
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
