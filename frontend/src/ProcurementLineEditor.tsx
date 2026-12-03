import { useState } from "react";
import { api } from "./adminShared";
import type { ProcurementOrderLine } from "./adminTypes";
import { useProcurementDialog, useProcurementError } from "./procurementUX";

export function ProcurementLineEditor({
  line,
  kind,
  currency,
  onClose,
  onSaved,
  onError,
}: {
  line: ProcurementOrderLine;
  kind: "loadUnit" | "dimensions" | "estimate" | "comparison" | "exclusion";
  currency: string;
  onClose: () => void;
  onSaved: () => void;
  onError: (message: string) => void;
}) {
  const estimate = kind === "estimate";
  const fixedPot = line.invoicePotDiameterCm || line.cataloguePotDiameterCm;
  const fixedHeight = line.invoiceHeightCm || line.catalogueHeightCm;
  const [pot, setPot] = useState(
    (estimate
      ? line.deliveryPotDiameterCm || fixedPot
      : line.invoiceDocumentId
        ? line.invoicePotDiameterCm
        : line.potDiameterCm
    )?.toString() || "",
  );
  const [height, setHeight] = useState(
    (estimate
      ? line.deliveryHeightCm || fixedHeight
      : line.invoiceDocumentId
        ? line.invoiceHeightCm
        : line.heightCm
    )?.toString() || "",
  );
  const [loadUnit, setLoadUnit] = useState(line.loadUnit || "");
  const [note, setNote] = useState(
    kind === "exclusion" ? line.invoiceExclusionReason || "" : line.comparisonNote || "",
  );
  const [saving, setSaving] = useState(false);
  const { error, errorRef, notify } = useProcurementError(onError);
  const close = () => {
    if (!saving) onClose();
  };
  const ref = useProcurementDialog(close);
  const siteDimensions = [
    line.cataloguePotDiameterCm && `горшок ${line.cataloguePotDiameterCm} см`,
    line.catalogueHeightCm && `высота ${line.catalogueHeightCm} см`,
  ]
    .filter(Boolean)
    .join(" · ");
  const trolley = kind === "loadUnit";
  const title = trolley
    ? "Указать телегу"
    : estimate
      ? "Размер для расчёта доставки"
      : kind === "dimensions"
        ? "Данные инвойса и размещение"
        : kind === "comparison"
          ? "Принять расхождение"
          : "Исключить позицию";
  const number = (value: string) => Number(value.replace(",", "."));
  const valid = trolley
    ? /^\d+$/.test(loadUnit.trim())
    : kind === "dimensions" || estimate
      ? Number.isFinite(number(height)) &&
        Number.isFinite(number(pot)) &&
        number(height) > 0 &&
        number(pot) > 0
      : Boolean(note.trim());
  const save = async () => {
    if (!valid || saving) return;
    setSaving(true);
    const body = trolley
      ? { loadUnit: loadUnit.trim() }
      : estimate
        ? {
            deliveryEstimate: {
              documentId: line.invoiceDocumentId,
              potDiameterCm: fixedPot ? undefined : number(pot),
              heightCm: fixedHeight ? undefined : number(height),
            },
          }
        : kind === "dimensions"
          ? {
              potDiameterCm: pot === "" ? null : number(pot),
              heightCm: number(height),
              loadUnit: loadUnit.trim(),
            }
          : kind === "comparison"
            ? { acceptComparison: true, comparisonNote: note.trim() }
            : { invoiceExcluded: true, exclusionReason: note.trim() };
    try {
      await api(`/api/v1/admin/procurement/order-lines/${line.id}`, {
        method: "PATCH",
        body: JSON.stringify(body),
      });
      onSaved();
    } catch (error) {
      notify((error as Error).message);
    } finally {
      setSaving(false);
    }
  };
  return (
    <>
      <button
        tabIndex={-1}
        className="admin-dialog-backdrop procurement-receiving-backdrop"
        aria-label="Закрыть изменение позиции"
        disabled={saving}
        onClick={close}
      />
      <div
        className="admin-dialog procurement-receiving-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby="line-editor-title"
      >
        <header>
          <div>
            <p className="eyebrow">{line.rawName}</p>
            <h2 id="line-editor-title">{title}</h2>
          </div>
          <button aria-label="Закрыть изменение позиции" disabled={saving} onClick={close}>
            ×
          </button>
        </header>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          <div className="procurement-receiving-body">
            {trolley ? (
              <label>
                Номер телеги
                <input
                  inputMode="numeric"
                  disabled={saving}
                  value={loadUnit}
                  onChange={(event) => setLoadUnit(event.target.value)}
                  required
                />
              </label>
            ) : kind === "dimensions" || estimate ? (
              <>
                {estimate && (
                  <p>
                    Введите примерный размер только для распределения доставки. Фактический размер
                    можно записать при приёмке.
                  </p>
                )}
                <p>
                  Инвойс:{" "}
                  {line.invoicePotDiameterCm
                    ? `горшок ${line.invoicePotDiameterCm} см`
                    : "горшок не указан"}
                  ,{" "}
                  {line.invoiceHeightCm ? `высота ${line.invoiceHeightCm} см` : "высота не указана"}
                  . Карточка сайта: {siteDimensions || line.catalogueLabel || "размеры не указаны"}.
                </p>
                {!estimate &&
                  Boolean(line.matchAlias?.potDiameterCm && line.matchAlias?.heightCm) && (
                    <button
                      type="button"
                      disabled={saving}
                      onClick={() => {
                        setPot(String(line.matchAlias!.potDiameterCm));
                        setHeight(String(line.matchAlias!.heightCm));
                      }}
                    >
                      Использовать размеры инвойса
                    </button>
                  )}
                <div className="admin-form-grid">
                  <label>
                    {estimate ? "Диаметр для расчёта, см" : "Диаметр горшка, см"}
                    <input
                      disabled={saving}
                      inputMode="decimal"
                      readOnly={estimate && !!fixedPot}
                      value={pot}
                      onChange={(event) => setPot(event.target.value)}
                      required
                    />
                  </label>
                  <label>
                    Высота растения, см
                    <input
                      disabled={saving}
                      inputMode="decimal"
                      readOnly={estimate && !!fixedHeight}
                      value={height}
                      onChange={(event) => setHeight(event.target.value)}
                      required
                    />
                  </label>
                  {!estimate && (
                    <label className="wide">
                      Телега / коробка
                      <input
                        disabled={saving}
                        value={loadUnit}
                        onChange={(event) => setLoadUnit(event.target.value)}
                        placeholder="Например, 2 или полка"
                      />
                    </label>
                  )}
                </div>
              </>
            ) : (
              <>
                <p>
                  {kind === "comparison"
                    ? `План: ${line.orderedQuantity} шт. × ${line.expectedUnitPrice} ${currency}. Инвойс: ${line.invoicedQuantity} шт. × ${line.unitPrice} ${currency}.`
                    : "Позиция не войдёт в поступление. Её можно вернуть в сверку."}
                </p>
                <label>
                  Причина
                  <textarea
                    disabled={saving}
                    value={note}
                    onChange={(event) => setNote(event.target.value)}
                    required
                    rows={3}
                  />
                </label>
              </>
            )}
            {error && (
              <div ref={errorRef} className="procurement-dialog-error" tabIndex={-1} role="alert">
                {error}
              </div>
            )}
          </div>
          <div className="dialog-actions">
            <button type="button" disabled={saving} onClick={close}>
              Отмена
            </button>
            <button className="primary" disabled={saving || !valid}>
              {saving
                ? "Сохраняем…"
                : estimate
                  ? "Сохранить оценку"
                  : kind === "dimensions"
                    ? "Сохранить данные инвойса"
                    : title}
            </button>
          </div>
        </form>
      </div>
    </>
  );
}
