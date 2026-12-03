import type { ProcurementOrderLine } from "./adminTypes";
export type InvoiceSuggestion = { plan: ProcurementOrderLine; invoice: ProcurementOrderLine };

// A repeated price/quantity is common in flower invoices. Only offer a pair when
// both rows have a single compatible counterpart. Ambiguous rows stay available for manual selection.
export function invoiceSuggestions(lines: ProcurementOrderLine[]): InvoiceSuggestion[] {
  const available = lines.filter(
    (l) => !l.invoiceExcluded && (!l.receivingMode || l.receivingMode === "catalog"),
  );
  const invoices = available.filter(
    (l) =>
      l.reconciliationStatus === "added" &&
      !l.comparisonAccepted &&
      l.invoicedQuantity &&
      l.unitPrice > 0,
  );
  const plans = available.filter(
    (l) =>
      l.reconciliationStatus === "missing" &&
      l.orderedQuantity > 0 &&
      (l.expectedUnitPrice ?? 0) > 0,
  );
  const matches = plans.flatMap((plan) =>
    invoices
      .filter(
        (invoice) =>
          plan.orderedQuantity === invoice.invoicedQuantity &&
          plan.expectedUnitPrice === invoice.unitPrice &&
          (!plan.canonicalVariantId ||
            !invoice.canonicalVariantId ||
            plan.canonicalVariantId === invoice.canonicalVariantId) &&
          (!plan.sabyId || !invoice.sabyId || plan.sabyId === invoice.sabyId),
      )
      .map((invoice) => ({ plan, invoice })),
  );
  const planCount = new Map<number, number>(),
    invoiceCount = new Map<number, number>();
  for (const { plan, invoice } of matches) {
    planCount.set(plan.id, (planCount.get(plan.id) ?? 0) + 1);
    invoiceCount.set(invoice.id, (invoiceCount.get(invoice.id) ?? 0) + 1);
  }
  return matches.filter(
    ({ plan, invoice }) => planCount.get(plan.id) === 1 && invoiceCount.get(invoice.id) === 1,
  );
}
