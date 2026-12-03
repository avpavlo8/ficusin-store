import { useState, type ReactNode } from "react";
import type { ProcurementOrderDetail, ProcurementOrderLine } from "./adminTypes";
import { api } from "./adminShared";

function invoiceSize(l: ProcurementOrderLine) {
  if (l.invoiceDocumentId) return { pot: l.invoicePotDiameterCm, height: l.invoiceHeightCm };
  return {
    pot: l.invoicePotDiameterCm ?? l.matchAlias?.potDiameterCm ?? l.potDiameterCm,
    height: l.invoiceHeightCm ?? l.matchAlias?.heightCm ?? l.heightCm,
  };
}
const format = (pot?: number, height?: number) => `Ø ${pot ?? "—"} · ${height ?? "—"} см`;
export default function ProcurementReceiptSizes({
  detail,
  saved,
  download,
  onSplit,
  saving,
  prepareMixReceipt,
  mixReceipt,
}: {
  detail: ProcurementOrderDetail;
  saved: (detail: ProcurementOrderDetail) => void;
  download: () => void;
  onSplit: (line: ProcurementOrderLine) => void;
  saving: boolean;
  prepareMixReceipt: () => void;
  mixReceipt?: ReactNode;
}) {
  const [open, setOpen] = useState(false),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState("");
  const [edits, setEdits] = useState<Record<number, { pot: string; height: string }>>({});
  const lines = detail.lines.filter(
    (l) =>
      !l.invoiceExcluded &&
      (l.invoicedQuantity ?? 0) > 0 &&
      l.matchStatus !== "ignored" &&
      !["missing", "superseded"].includes(l.reconciliationStatus),
  );
  const mixes = lines.filter((line) => line.receivingMode === "assortment");
  const allocatedQuantity = (line: ProcurementOrderLine) =>
    (line.receivingAllocations || []).reduce((sum, item) => sum + item.quantity, 0);
  const pendingMixes = mixes.filter((line) => allocatedQuantity(line) !== line.invoicedQuantity);
  const differs = (l: ProcurementOrderLine) => {
    const s = invoiceSize(l);
    return s.pot !== l.cataloguePotDiameterCm || s.height !== l.catalogueHeightCm;
  };
  const editable = (l: ProcurementOrderLine) =>
    !!l.canonicalVariantId &&
    !!l.invoiceDocumentId &&
    l.matchStatus === "confirmed" &&
    (!l.receivingMode || l.receivingMode === "catalog");
  const values = (l: ProcurementOrderLine) =>
    edits[l.id] ?? {
      pot: String(l.receiptPotDiameterCm ?? invoiceSize(l).pot ?? ""),
      height: String(l.receiptHeightCm ?? invoiceSize(l).height ?? ""),
    };
  const changed = lines.filter((l) => {
    if (!editable(l)) return false;
    const { pot, height } = values(l);
    if (edits[l.id]) return true;
    if (l.receiptPotDiameterCm != null && l.receiptHeightCm != null) return false;
    return (
      !!pot &&
      !!height &&
      Number(pot) !== 0 &&
      Number(height) !== 0 &&
      (Number(pot) !== l.cataloguePotDiameterCm || Number(height) !== l.catalogueHeightCm)
    );
  });
  const apply = async () => {
    setNotice("");
    setBusy(true);
    try {
      const items = changed.map((l) => ({
        lineId: l.id,
        variantId: l.canonicalVariantId,
        documentId: l.invoiceDocumentId,
        potDiameterCm: Number(values(l).pot),
        heightCm: Number(values(l).height),
        previousPotDiameterCm: l.cataloguePotDiameterCm ?? null,
        previousHeightCm: l.catalogueHeightCm ?? null,
      }));
      if (items.some((i) => !(i.potDiameterCm > 0 && i.heightCm > 0)))
        throw new Error("Укажите положительный диаметр горшка и высоту в изменённых строках.");
      const result = await api<ProcurementOrderDetail>(
        `/api/v1/admin/procurement/orders/${detail.order.id}/measurements`,
        { method: "POST", body: JSON.stringify({ items }) },
      );
      saved(result);
      setEdits({});
      const names: Record<string, string> = {
        saby: "СБИС",
        wb: "Wildberries",
        ozon: "Ozon",
        flowwow: "Flowwow",
      };
      const queued = result.receiptSizeChannels?.map((c) => names[c] || c).join(", ");
      setNotice(
        queued
          ? `Размеры сохранены на сайте. В очереди на отправку: ${queued}.`
          : "Размеры сохранены на сайте. Новых отправок на площадки нет.",
      );
    } catch (error) {
      setNotice((error as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <section className="admin-block procurement-receipt-sizes">
      <h3>Приёмка</h3>
      <div className="procurement-inline-actions">
        <button onClick={download}>Скачать лист приёмки PDF</button>
        <button aria-expanded={open} onClick={() => setOpen(!open)}>
          Внести изменения в размерах
        </button>
      </div>
      {mixes.length > 0 && (
        <section aria-label="Разбор миксов">
          <h4>Разбор миксов</h4>
          {mixes.map((line) => (
            <div key={line.id} className="procurement-inline-actions">
              <span>
                {line.catalogueName || line.invoiceRawName || line.rawName} · распределено{" "}
                {allocatedQuantity(line)} из {line.invoicedQuantity} шт.
              </span>
              {!mixReceipt &&
                detail.order.status !== "received" &&
                detail.order.status !== "cancelled" && (
                  <button disabled={saving} onClick={() => onSplit(line)}>
                    {allocatedQuantity(line) === line.invoicedQuantity
                      ? "Изменить распределение"
                      : "Разобрать микс"}
                  </button>
                )}
            </div>
          ))}
          <div id="procurement-mix-receipt" tabIndex={-1}>
            {mixReceipt ||
              (!pendingMixes.length &&
                detail.order.status !== "received" &&
                detail.order.status !== "cancelled" && (
                  <>
                    <button
                      className="primary"
                      disabled={saving || !detail.validation.canPrepareMixReceipt}
                      onClick={prepareMixReceipt}
                    >
                      Подготовить поступление миксов в СБИС
                    </button>
                    {!!detail.validation.missingMixReceiptSabyCards && (
                      <p>
                        Без связи с СБИС: {detail.validation.missingMixReceiptSabyCards}. Проверьте
                        карточки, выбранные при разборе.
                      </p>
                    )}
                    {detail.order.status !== "ready_to_receive" && (
                      <p>Для поступления рассчитайте закупку.</p>
                    )}
                  </>
                ))}
          </div>
        </section>
      )}
      {open && (
        <>
          <p>
            Сверьте размеры с листом приёмки. В поля подставлены размеры из инвойса или сохранённый
            замер.
          </p>
          <div className="admin-table-wrap">
            <table className="admin-table">
              <thead>
                <tr>
                  <th>Растение</th>
                  <th>На сайте</th>
                  <th>В инвойсе</th>
                  <th>Горшок, см</th>
                  <th>Высота, см</th>
                </tr>
              </thead>
              <tbody>
                {[...lines]
                  .sort((a, b) => Number(differs(b)) - Number(differs(a)))
                  .map((l) => {
                    const s = invoiceSize(l),
                      v = values(l);
                    const name = l.catalogueName || l.invoiceRawName || l.rawName;
                    return (
                      <tr key={l.id}>
                        <td data-label="Растение">
                          <strong>{name}</strong>
                          {l.invoiceRawName && l.invoiceRawName !== name && (
                            <small>{l.invoiceRawName}</small>
                          )}
                        </td>
                        <td data-label="На сайте">
                          {format(l.cataloguePotDiameterCm, l.catalogueHeightCm)}
                        </td>
                        <td data-label="В инвойсе">{format(s.pot, s.height)}</td>
                        {editable(l) ? (
                          (["pot", "height"] as const).map((field) => (
                            <td
                              key={field}
                              data-label={field === "pot" ? "Горшок, см" : "Высота, см"}
                            >
                              <input
                                type="number"
                                step="any"
                                min="0.01"
                                disabled={busy}
                                aria-label={`${field === "pot" ? "Горшок" : "Высота"} · ${name}`}
                                value={v[field]}
                                onChange={(e) => {
                                  setNotice("");
                                  setEdits({ ...edits, [l.id]: { ...v, [field]: e.target.value } });
                                }}
                              />
                            </td>
                          ))
                        ) : (
                          <td colSpan={2}>
                            {l.receivingMode === "customer_handoff"
                              ? "Под заказ клиента"
                              : l.receivingMode === "assortment"
                                ? "Разбор микса"
                                : "Выберите карточку сайта при сверке"}
                          </td>
                        )}
                      </tr>
                    );
                  })}
              </tbody>
            </table>
          </div>
          <button
            className="admin-primary"
            disabled={busy || !changed.length}
            onClick={() => void apply()}
          >
            {busy ? "Сохраняем…" : "Сохранить на сайте и отправить на площадки"} · {changed.length}
          </button>
          {notice && <p role="status">{notice}</p>}
        </>
      )}
    </section>
  );
}
