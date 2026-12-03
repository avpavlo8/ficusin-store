import type { ProcurementActionBatch } from "./adminTypes";

import { priceActionMessage } from "./lib/procurement-state";

type Channel = "wb" | "ozon";

const states = [
  ["queued", "В очереди"],
  ["processing", "Обрабатывается"],
  ["completed", "Выгружено"],
  ["skipped", "Пропущено"],
  ["failed", "Ошибки"],
  ["not_configured", "Канал не подключён"],
  ["draft", "Подготовлено"],
] as const;

export default function ProcurementMarketplacePriceResult({
  channel,
  batch,
}: {
  channel: Channel;
  batch: ProcurementActionBatch;
}) {
  const name = channel === "wb" ? "Wildberries" : "Ozon";
  const created = new Date(batch.createdAt);
  const items = batch.items.filter((item) => item.channel === channel);
  const omissions = (batch.priceOmissions ?? []).filter((item) => item.channel === channel);
  return (
    <section className="procurement-marketplace-result" aria-label={`Последняя выгрузка в ${name}`}>
      <strong>{name}</strong>
      {!Number.isNaN(created.getTime()) && (
        <time dateTime={batch.createdAt}>
          {created.toLocaleString("ru-RU", {
            day: "numeric",
            month: "short",
            hour: "2-digit",
            minute: "2-digit",
          })}
        </time>
      )}
      {states.map(([status, label]) => {
        const products = items
          .filter((item) => item.status === status)
          .map((item) => ({
            key: String(item.id),
            name:
              item.productName ||
              item.productCode ||
              item.externalArticle ||
              `Строка № ${item.lineId}`,
            message: priceActionMessage(item),
          }));
        if (status === "skipped") {
          products.push(
            ...omissions.map((item) => ({
              key: `omitted-${item.lineId}-${item.variantId ?? 0}`,
              name: item.name,
              message: item.reason.includes("нет норматива Ozon")
                ? `${item.reason}. Проверьте габариты упаковки в карточке товара.`
                : item.reason,
            })),
          );
        }
        if (!products.length) return null;
        return (
          <details key={status}>
            <summary>
              {label} · {products.length}
            </summary>
            <ul>
              {products.map((product) => (
                <li key={product.key}>
                  {product.name}
                  {product.message && <> — {product.message}</>}
                </li>
              ))}
            </ul>
          </details>
        );
      })}
      {!!batch.measurementsQueued && <small>Размеры в очереди · {batch.measurementsQueued}</small>}
    </section>
  );
}
