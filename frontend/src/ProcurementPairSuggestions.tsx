import { useState } from "react";
import type { InvoiceSuggestion } from "./procurementSuggestions";
import { formatOrderUnitPrice } from "./procurementUX";
export default function ProcurementPairSuggestions({
  pairs,
  currency,
  saving,
  confirm,
  manual,
}: {
  pairs: InvoiceSuggestion[];
  currency: string;
  saving: boolean;
  confirm: (pairs: InvoiceSuggestion[]) => Promise<void>;
  manual: (id: number) => void;
}) {
  const [selected, setSelected] = useState<number[]>([]);
  const chosen = pairs.filter((p) => selected.includes(p.plan.id));
  if (!pairs.length) return null;
  return (
    <section className="admin-block procurement-suggestions" aria-label="Предложенные пары">
      <h3>Совпали количество и цена · {pairs.length}</h3>
      <div className="procurement-inline-actions">
        <label>
          <input
            type="checkbox"
            checked={chosen.length === pairs.length}
            disabled={saving}
            onChange={(e) => setSelected(e.target.checked ? pairs.map((p) => p.plan.id) : [])}
          />{" "}
          Выбрать все
        </label>
        <button disabled={saving || !chosen.length} onClick={() => void confirm(chosen)}>
          Подтвердить выбранные · {chosen.length}
        </button>
      </div>
      <div className="admin-table-wrap">
        <table className="admin-table">
          <thead>
            <tr>
              <th>В закупке</th>
              <th>В инвойсе</th>
              <th>Совпадение</th>
              <th>Действие</th>
            </tr>
          </thead>
          <tbody>
            {pairs.map(({ plan, invoice }) => (
              <tr key={plan.id}>
                <td data-label="В закупке">
                  <label>
                    <input
                      type="checkbox"
                      checked={selected.includes(plan.id)}
                      disabled={saving}
                      onChange={(e) =>
                        setSelected(
                          e.target.checked
                            ? [...selected, plan.id]
                            : selected.filter((id) => id !== plan.id),
                        )
                      }
                    />{" "}
                    {plan.rawName}
                  </label>
                </td>
                <td data-label="В инвойсе">{invoice.invoiceRawName || invoice.rawName}</td>
                <td data-label="Совпадение">
                  {plan.orderedQuantity} шт. × {formatOrderUnitPrice(invoice.unitPrice)} {currency}
                </td>
                <td data-label="Действие">
                  <button disabled={saving} onClick={() => void confirm([{ plan, invoice }])}>
                    Подтвердить пару
                  </button>{" "}
                  <button disabled={saving} onClick={() => manual(plan.id)}>
                    Выбрать другую
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
