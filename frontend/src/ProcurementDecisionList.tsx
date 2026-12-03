import { invoiceIssue } from "./procurementInvoiceIssues";
import type { ProcurementOrderLine, ProcurementValidation } from "./adminTypes";
import { formatOrderUnitPrice } from "./procurementUX";
export type DecisionAction =
  | "pair"
  | "remove"
  | "create"
  | "card"
  | "receiving"
  | "accept"
  | "invoiceData";
export default function ProcurementDecisionList({
  lines,
  decisionFor,
  labels,
  validation,
  currency,
  canPair,
  saving,
  act,
}: {
  lines: ProcurementOrderLine[];
  decisionFor: (line: ProcurementOrderLine) => string;
  validation: ProcurementValidation;
  labels: Map<string, string>;
  currency: string;
  canPair: boolean;
  saving: boolean;
  act: (action: DecisionAction, line: ProcurementOrderLine) => void;
}) {
  return (
    <div className="admin-table-wrap">
      <table className="admin-table procurement-decisions" aria-label="Требуют решения">
        <thead>
          <tr>
            <th>Растение</th>
            <th>Что проверить</th>
            <th>Действие</th>
          </tr>
        </thead>
        <tbody>
          {lines.map((line) => {
            const reason = decisionFor(line);
            const issue =
              reason === "calculation_data" ? invoiceIssue(line, validation) : undefined;
            const changed = reason === "changed";
            return (
              <tr key={line.id}>
                <td data-label="Растение">
                  <strong>{line.catalogueName || line.rawName}</strong>
                  {line.supplierArticle && <small>{line.supplierArticle}</small>}
                  {line.invoiceRawName && line.invoiceRawName !== line.rawName && (
                    <small>{line.invoiceRawName}</small>
                  )}
                </td>
                <td data-label="Что проверить">
                  {issue?.text || labels.get(reason)}
                  {changed ? (
                    <>
                      {line.orderedQuantity !== line.invoicedQuantity && (
                        <small>
                          Количество {line.orderedQuantity} → {line.invoicedQuantity} шт.
                        </small>
                      )}
                      {line.expectedUnitPrice !== line.unitPrice && (
                        <small>
                          Цена {line.expectedUnitPrice ?? "—"} → {line.unitPrice} {currency}
                        </small>
                      )}
                      {line.matchAlias?.potDiameterCm != null &&
                        line.matchAlias.potDiameterCm !== line.potDiameterCm && (
                          <small>
                            Горшок {line.potDiameterCm ?? "—"} → {line.matchAlias.potDiameterCm} см
                          </small>
                        )}
                      {line.matchAlias?.heightCm != null &&
                        line.matchAlias.heightCm !== line.heightCm && (
                          <small>
                            Высота {line.heightCm ?? "—"} → {line.matchAlias.heightCm} см
                          </small>
                        )}
                    </>
                  ) : (
                    <small>
                      {line.invoicedQuantity ?? line.orderedQuantity} шт.
                      {line.invoicedQuantity != null &&
                        ` · ${formatOrderUnitPrice(line.unitPrice)} ${currency}`}
                    </small>
                  )}
                </td>
                <td data-label="Действие">
                  <div className="procurement-inline-actions">
                    {reason === "missing" ? (
                      <>
                        {canPair && (
                          <button disabled={saving} onClick={() => act("pair", line)}>
                            Выбрать из инвойса
                          </button>
                        )}
                        <button
                          disabled={saving}
                          aria-label={`Удалить из закупки: ${line.rawName}`}
                          title="Не поставлено"
                          onClick={() => act("remove", line)}
                        >
                          ×
                        </button>
                      </>
                    ) : reason === "unmatched" || reason === "invoice_only" ? (
                      <>
                        <button disabled={saving} onClick={() => act("card", line)}>
                          Выбрать карточку сайта
                        </button>
                        {!line.canonicalVariantId && (
                          <button disabled={saving} onClick={() => act("create", line)}>
                            Создать карточку
                          </button>
                        )}
                        <button disabled={saving} onClick={() => act("receiving", line)}>
                          Способ приёмки
                        </button>
                      </>
                    ) : changed && line.comparisonMismatch && !line.comparisonAccepted ? (
                      <button disabled={saving} onClick={() => act("accept", line)}>
                        Принять расхождение
                      </button>
                    ) : reason === "calculation_data" ? (
                      <button onClick={() => act("invoiceData", line)}>{issue?.action}</button>
                    ) : null}
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
