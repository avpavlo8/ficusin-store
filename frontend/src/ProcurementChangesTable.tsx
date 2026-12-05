import { useId, useState } from "react";
import ProcurementMarketplacePriceResult from "./ProcurementMarketplacePriceResult";
import { marketplaceQuoteIssue } from "./lib/procurement-state";
import {
  flowwowPriceLabels,
  useProcurementFlowwowPrices,
  type FlowwowPrice,
} from "./useProcurementFlowwowPrices";
import { money } from "./adminShared";
import type {
  ProcurementOrderDetail,
  ProcurementOrderLine,
  ProcurementUnifiedPreview,
} from "./adminTypes";

const channels = [
  { id: "site", name: "Сайт", action: "Сохранить на сайте" },
  { id: "saby_price", name: "СБИС", action: "Скачать цены для СБИС" },
  { id: "ozon", name: "Ozon", action: "Выгрузить на Ozon" },
  { id: "wb", name: "Wildberries", action: "Выгрузить на Wildberries" },
] as const;

type Channel = (typeof channels)[number]["id"];
export type PublicationNotice = {
  text: string;
  error?: boolean;
  batchId?: number;
  previousBatchId?: number;
};

type ChangesRow = {
  key: string;
  name: string;
  line?: ProcurementOrderLine;
  fromUnified?: boolean;
  unified?: ProcurementUnifiedPreview["lines"][number];
  retail?: number;
  wb?: number;
  ozon?: number;
  pot?: number;
  height?: number;
  conflictingMeasurements: boolean;
};

const formatSize = (value: number) => `${value.toLocaleString("ru-RU")} см`;
const maxValue = (previous?: number, next?: number) =>
  next == null ? previous : previous == null ? next : Math.max(previous, next);

function changeRows(detail: ProcurementOrderDetail) {
  const received = detail.order.status === "received";
  const unifiedByVariant = new Map(
    (detail.unifiedPreview?.lines ?? []).map((line) => [line.variantId, line]),
  );
  const result = new Map<string, ChangesRow>();
  for (const line of detail.lines) {
    if (
      line.invoiceExcluded ||
      line.reconciliationStatus === "superseded" ||
      line.matchStatus !== "confirmed" ||
      (line.invoicedQuantity ?? line.orderedQuantity) <= 0 ||
      (!line.canonicalVariantId && !line.sabyId)
    )
      continue;
    const key = line.canonicalVariantId
      ? `variant-${line.canonicalVariantId}`
      : `saby-${line.sabyId}`;
    const unified =
      received && line.canonicalVariantId
        ? unifiedByVariant.get(line.canonicalVariantId)
        : undefined;
    const pot =
      line.receiptPotDiameterCm ?? (line.dimensionsReviewed ? line.potDiameterCm : undefined);
    const height = line.receiptHeightCm ?? (line.dimensionsReviewed ? line.heightCm : undefined);
    const retail = line.proposedRetailRub;
    const wb = (unified ? unified.quotes.wb : line.channelQuotes?.wb)?.priceRub;
    const ozon = (unified ? unified.quotes.ozon : line.channelQuotes?.ozon)?.priceRub;
    const current = result.get(key);
    if (!current) {
      result.set(key, {
        key,
        name: line.catalogueName || line.sabyName || line.rawName,
        line,
        unified,
        retail,
        wb,
        ozon,
        pot,
        height,
        conflictingMeasurements: false,
      });
      continue;
    }
    if ((retail ?? 0) > (current.retail ?? 0)) current.line = line;
    current.retail = maxValue(current.retail, retail);
    current.wb = maxValue(current.wb, wb);
    current.ozon = maxValue(current.ozon, ozon);
    current.conflictingMeasurements ||= current.pot != null && pot != null && current.pot !== pot;
    current.conflictingMeasurements ||=
      current.height != null && height != null && current.height !== height;
    current.pot ??= pot;
    current.height ??= height;
  }
  if (received) {
    for (const unified of unifiedByVariant.values()) {
      const key = `variant-${unified.variantId}`;
      if (!unified.variantId || result.has(key)) continue;
      const source = detail.lines.find((line) => line.id === unified.sourceLineId);
      const legacy = source?.sabyId ? result.get(`saby-${source.sabyId}`) : undefined;
      // A received line may resolve to multiple site variants after an assortment was split.
      if (legacy && source?.sabyId) result.delete(`saby-${source.sabyId}`);
      result.set(key, {
        key,
        name: unified.name,
        line: source,
        fromUnified: true,
        unified,
        wb: unified.quotes.wb?.priceRub,
        ozon: unified.quotes.ozon?.priceRub,
        retail: legacy?.retail,
        conflictingMeasurements: false,
      });
    }
  }
  return [...result.values()];
}

function ChangeValue({
  before,
  after,
  format,
  unavailable = false,
}: {
  before?: number;
  after?: number;
  format: (value: number) => string;
  unavailable?: boolean;
}) {
  if (unavailable) return <span className="procurement-change-muted">Недоступно</span>;
  if (after == null || before === after) return before == null ? "—" : format(before);
  return (
    <>
      <span
        className="procurement-change-muted"
        title={before == null ? "Прежнее значение неизвестно" : undefined}
      >
        {before == null ? "—" : format(before)}
      </span>
      {" → "}
      <strong>{format(after)}</strong>
    </>
  );
}

function FlowwowPriceCell({ item }: { item?: FlowwowPrice }) {
  if (!item) return "—";
  return (
    <>
      {item.status !== "unlinked" && (item.currentMinor != null || item.nextMinor != null) && (
        <div>
          <ChangeValue
            before={item.currentMinor}
            after={item.nextMinor}
            format={(minor) => money.format(minor / 100)}
          />
        </div>
      )}
      <span
        className={
          ["blocked", "failed", "needs_attention"].includes(item.status)
            ? "procurement-warning"
            : "procurement-change-muted"
        }
      >
        {flowwowPriceLabels[item.status]}
      </span>
      {item.message && item.message !== flowwowPriceLabels[item.status] && (
        <small>{item.message}</small>
      )}
    </>
  );
}

function FlowwowPriceSummary({
  items,
  onRefresh,
  canRefresh,
}: {
  items: FlowwowPrice[];
  onRefresh?: () => void;
  canRefresh: boolean;
}) {
  const counts = {
    synced: 0,
    queued: 0,
    processing: 0,
    ready: 0,
    failed: 0,
    needs_attention: 0,
    unlinked: 0,
    blocked: 0,
  };
  for (const { status } of items) counts[status]++;
  const active = counts.queued + counts.processing;
  return (
    <div
      className="procurement-marketplace-result procurement-flowwow-summary"
      role="group"
      aria-label="Результат выгрузки Flowwow"
    >
      <strong>Flowwow</strong>
      {counts.synced > 0 && <span>Цены совпадают · {counts.synced}</span>}
      {active > 0 && <span>В работе · {active}</span>}
      {counts.ready > 0 && <span>Готовы · {counts.ready}</span>}
      {counts.failed > 0 && (
        <details>
          <summary className="procurement-warning">Ошибки · {counts.failed}</summary>
          <ul>
            {items
              .filter(({ status }) => status === "failed")
              .map(({ variantId, name, message }) => (
                <li key={variantId}>
                  {name}
                  {message && <> — {message}</>}
                </li>
              ))}
          </ul>
        </details>
      )}
      {counts.needs_attention > 0 && (
        <span className="procurement-warning">Требуют проверки · {counts.needs_attention}</span>
      )}
      {counts.unlinked > 0 && <span>Без связи · {counts.unlinked}</span>}
      {counts.blocked > 0 && <span>Выгрузка недоступна · {counts.blocked}</span>}
      {counts.blocked > 0 && onRefresh && (
        <button type="button" disabled={!canRefresh} onClick={onRefresh}>
          Обновить цены Flowwow
        </button>
      )}
    </div>
  );
}

function ChannelChanges({
  row,
  channel,
  threshold,
}: {
  row: ChangesRow;
  channel: Channel;
  threshold: number;
}) {
  const { line } = row;
  const isSite = channel === "site";
  const isSaby = channel === "saby_price";
  const isMarketplace = channel === "wb" || channel === "ozon";
  const remote =
    row.fromUnified && isMarketplace && line?.canonicalVariantId !== row.unified?.variantId
      ? undefined
      : line?.publicationValues?.[channel];
  const oldPrice = isSite ? line?.currentRetailRub || undefined : remote?.priceRub;
  let price = isMarketplace ? row[channel] : row.retail;
  if (
    (isMarketplace &&
      !(
        row.unified?.marketplaceLinks?.[channel] ??
        remote?.linked ??
        (row.fromUnified && price != null)
      )) ||
    (isSaby && !remote?.linked && !(!line?.canonicalVariantId && line?.sabyId)) ||
    (isSite && !line?.canonicalVariantId && !row.fromUnified)
  ) {
    return <span className="procurement-change-muted">{remote?.issue || "Нет связи"}</span>;
  }
  const quote =
    isMarketplace && row.unified
      ? row.unified.quotes[channel]
      : line?.channelQuotes?.[isSaby ? "site" : channel];
  if ((isSite && !line?.priceChangeNeeded) || (isSaby && remote?.priceEligible === false))
    price = oldPrice;
  if (
    (channel === "wb" || channel === "ozon") &&
    oldPrice != null &&
    price != null &&
    !quote?.manual &&
    oldPrice > (quote?.breakEvenRub ?? 0) &&
    Math.abs(price - oldPrice) <= oldPrice * threshold
  ) {
    price = oldPrice;
  }
  const pot = row.conflictingMeasurements ? undefined : row.pot;
  const height = row.conflictingMeasurements ? undefined : row.height;
  const sizeAvailable = isSite || remote?.sizeLinked === true;
  return (
    <dl className="procurement-change-values">
      <dt>Цена</dt>
      <dd>
        {isMarketplace &&
        quote &&
        (!(quote.priceRub && quote.priceRub > 0) ||
          !!quote.missing?.length ||
          (quote.contributionRub != null && quote.contributionRub <= 0)) ? (
          <span className="procurement-warning">{marketplaceQuoteIssue(quote)}</span>
        ) : (
          <ChangeValue before={oldPrice} after={price} format={money.format} />
        )}
      </dd>
      <dt>Горшок</dt>
      <dd>
        <ChangeValue
          before={isSite ? line?.cataloguePotDiameterCm : remote?.potDiameterCm}
          after={sizeAvailable ? pot : undefined}
          format={formatSize}
          unavailable={!sizeAvailable}
        />
      </dd>
      <dt>Высота</dt>
      <dd>
        <ChangeValue
          before={isSite ? line?.catalogueHeightCm : remote?.heightCm}
          after={sizeAvailable ? height : undefined}
          format={formatSize}
          unavailable={!sizeAvailable}
        />
      </dd>
    </dl>
  );
}

export default function ProcurementChangesTable({
  detail,
  saving,
  notices,
  onPublish,
  onEditPrice,
  threshold,
}: {
  detail: ProcurementOrderDetail;
  saving: boolean;
  notices: Record<string, PublicationNotice>;
  onPublish: (channel: string) => void;
  onEditPrice: (line: ProcurementOrderLine) => void;
  threshold: number;
}) {
  const heading = useId();
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(20);
  const term = query.trim().toLocaleLowerCase("ru");
  const ready = detail.order.status === "ready_to_receive";
  const flowwow = useProcurementFlowwowPrices(detail.order.id, notices.site);
  const flowwowRows = new Map(
    flowwow.preview?.items.map((item) => [`variant-${item.variantId}`, item]),
  );
  const plants = changeRows(detail);
  const known = new Set(plants.map((row) => row.key));
  for (const [key, item] of flowwowRows) {
    if (!known.has(key)) plants.push({ key, name: item.name, conflictingMeasurements: false });
  }
  const rows = plants.filter(({ key, name, line }) =>
    [
      name,
      line?.rawName,
      line?.invoiceRawName,
      line?.supplierArticle,
      line?.sabyCode,
      flowwowRows.get(key)?.name,
    ]
      .join(" ")
      .toLocaleLowerCase("ru")
      .includes(term),
  );
  const priceJobs = detail.batches.flatMap((batch) =>
    batch.kind === "prices" && batch.status !== "cancelled" ? batch.items : [],
  );
  const canPublish = (channel: Channel) =>
    ready
      ? detail.validation.canPrepareActions
      : channel === "saby_price" ||
        ((channel === "ozon" || channel === "wb") &&
          Boolean(
            detail.unifiedPreview?.lines.some((line) => {
              const quote = line.quotes[channel];
              const linked =
                line.marketplaceLinks?.[channel] ??
                plants.find((row) => row.line?.canonicalVariantId === line.variantId)?.line
                  ?.publicationValues?.[channel]?.linked;
              return (
                line.variantId > 0 &&
                linked !== false &&
                (quote?.priceRub ?? 0) > 0 &&
                (quote?.contributionRub ?? 0) > 0 &&
                !quote?.missing?.length
              );
            }),
          ));
  return (
    <section className="procurement-price-review" aria-labelledby={heading}>
      <div className="procurement-changes-heading">
        <h3 id={heading}>Изменения по каналам</h3>
        {(rows.length > 10 || term) && (
          <input
            aria-label="Найти растение по названию или артикулу"
            placeholder="Название или артикул"
            type="search"
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              setLimit(20);
            }}
          />
        )}
      </div>
      <div className="procurement-price-channels">
        {channels.map(({ id, action }) => (
          <button
            key={id}
            type="button"
            className={id === "site" ? "admin-primary" : undefined}
            disabled={
              saving ||
              !canPublish(id) ||
              priceJobs.some(
                (item) => item.channel === id && ["queued", "processing"].includes(item.status),
              )
            }
            onClick={() => onPublish(id)}
          >
            {action}
          </button>
        ))}
        <button type="button" disabled={saving || !flowwow.canSend} onClick={flowwow.publish}>
          Выгрузить на Flowwow
        </button>
        {flowwow.hasFailures && (
          <button
            type="button"
            disabled={saving || !flowwow.canRetry}
            onClick={flowwow.retryFailed}
          >
            Повторить ошибки Flowwow
          </button>
        )}
        {ready && (
          <button
            type="button"
            disabled={saving || !detail.validation.canPrepareActions}
            onClick={() => onPublish("avito")}
          >
            Выгрузить на Авито
          </button>
        )}
      </div>
      <div className="procurement-publication-feedback" aria-live="polite">
        {!!flowwow.preview?.items.length && (
          <FlowwowPriceSummary
            items={flowwow.preview.items}
            onRefresh={flowwow.loadError ? undefined : flowwow.refresh}
            canRefresh={!saving && flowwow.canRefresh}
          />
        )}
        {(flowwow.loadError || flowwow.sendError) && (
          <p className="procurement-warning">
            Flowwow · {flowwow.loadError || flowwow.sendError}{" "}
            {flowwow.loadError && (
              <button
                type="button"
                disabled={saving || !flowwow.canRefresh}
                onClick={flowwow.refresh}
              >
                Обновить цены Flowwow
              </button>
            )}
          </p>
        )}
        {flowwow.checking && <p>Проверяем цены Flowwow…</p>}
        {flowwow.sending && (
          <p>
            {flowwow.sending === "failed"
              ? "Flowwow · Повторяем отправку цен с ошибками…"
              : "Flowwow · Отправляем цены…"}
          </p>
        )}
        {["site", "saby_price", "ozon", "wb", "avito"].map((channel) => {
          const notice = notices[channel];
          const namedBatch =
            notice?.batchId == null
              ? undefined
              : detail.batches.find((candidate) => candidate.id === notice.batchId);
          if (channel === "wb" || channel === "ozon") {
            const latest = detail.batches.find(
              (candidate) =>
                candidate.kind === "prices" &&
                !["draft", "cancelled"].includes(candidate.status) &&
                (candidate.items.some((item) => item.channel === channel) ||
                  candidate.priceOmissions?.some((item) => item.channel === channel)),
            );
            if (
              latest &&
              (!notice || latest.id >= (notice.batchId ?? (notice.previousBatchId ?? 0) + 1))
            ) {
              return (
                <ProcurementMarketplacePriceResult key={channel} channel={channel} batch={latest} />
              );
            }
            if (!notice || namedBatch?.status === "cancelled") return null;
            return (
              <p key={channel} className={notice.error ? "procurement-warning" : undefined}>
                {notice.text}
              </p>
            );
          }
          if (!notice) return null;
          const batch = namedBatch;
          const failed = batch?.items.find((item) =>
            ["failed", "not_configured", "skipped"].includes(item.status),
          );
          const name = channels.find(({ id }) => id === channel)?.name ?? "Авито";
          const sizeNote = batch?.measurementsQueued
            ? ` Обновление размеров в очереди (${batch.measurementsQueued}).`
            : "";
          const message = failed
            ? `${name} · ${failed.errorMessage || "Часть цен не удалось выгрузить."}${sizeNote}`
            : batch?.status === "completed" &&
                batch.items.length &&
                batch.items.every((item) => item.status === "completed")
              ? `${name} · Цены выгружены.${sizeNote}`
              : notice.text;
          return (
            <p key={channel} className={notice.error || failed ? "procurement-warning" : undefined}>
              {message}
            </p>
          );
        })}
      </div>
      {rows.length ? (
        <div className="admin-table-wrap">
          <table
            className="admin-table procurement-price-review-table"
            aria-label="Изменения цен и размеров по каналам"
          >
            <thead>
              <tr>
                <th scope="col">Растение</th>
                {channels.map(({ id, name }) => (
                  <th scope="col" key={id}>
                    {name}
                  </th>
                ))}
                <th scope="col">Flowwow</th>
              </tr>
            </thead>
            <tbody>
              {rows.slice(0, limit).map((row) => (
                <tr key={row.key}>
                  <th scope="row">
                    <strong>{row.name}</strong>
                    {row.conflictingMeasurements && (
                      <small className="procurement-warning">Сверьте замеры</small>
                    )}
                    {ready && row.line?.canonicalVariantId && (
                      <button
                        className="procurement-change-edit"
                        type="button"
                        disabled={saving}
                        onClick={() => row.line && onEditPrice(row.line)}
                      >
                        Изменить цену
                      </button>
                    )}
                  </th>
                  {channels.map(({ id, name }) => (
                    <td key={id} data-label={name}>
                      {row.line || row.unified ? (
                        <ChannelChanges row={row} channel={id} threshold={threshold} />
                      ) : (
                        "—"
                      )}
                    </td>
                  ))}
                  <td data-label="Flowwow">
                    <FlowwowPriceCell item={flowwowRows.get(row.key)} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : flowwow.checking ? null : (
        <p>
          {term ? "Таких растений нет в списке." : "Нет сопоставленных растений для публикации."}
        </p>
      )}
      {rows.length > limit && (
        <div className="procurement-inline-actions">
          <button type="button" onClick={() => setLimit(limit + 20)}>
            Показать ещё
          </button>
          <button type="button" onClick={() => setLimit(rows.length)}>
            Раскрыть всё
          </button>
        </div>
      )}
      <small className="procurement-change-note">
        Для СБИС цены выгружаются в XLSX. Цены Flowwow рассчитываются по сохранённой цене сайта.
        Тире означает, что значение неизвестно.
      </small>
    </section>
  );
}
