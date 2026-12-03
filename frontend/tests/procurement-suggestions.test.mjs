import test from "node:test";
import assert from "node:assert/strict";
import { invoiceSuggestions } from "../src/procurementSuggestions.ts";
const plan = {
  id: 1,
  rawName: "Ананас Корона",
  orderedQuantity: 12,
  expectedUnitPrice: 6.32,
  reconciliationStatus: "missing",
  canonicalVariantId: 501,
};
const invoice = {
  id: 2,
  invoiceRawName: "Ananas Mi Amigo",
  orderedQuantity: 0,
  invoicedQuantity: 12,
  unitPrice: 6.32,
  reconciliationStatus: "added",
};
test("suggests a unique price and count match despite different supplier names", () => {
  assert.deepEqual(invoiceSuggestions([invoice, plan]), [{ plan, invoice }]);
});
test("leaves repeated prices, incompatible site cards and classified rows for manual review", () => {
  for (const extra of [
    { ...plan, id: 3 },
    { ...invoice, id: 4 },
  ])
    assert.deepEqual(invoiceSuggestions([plan, invoice, extra]), []);
  for (const change of [
    { unitPrice: 6.31 },
    { invoicedQuantity: 11 },
    { canonicalVariantId: 502 },
    { receivingMode: "customer_handoff" },
    { comparisonAccepted: true },
    { invoiceExcluded: true },
  ])
    assert.deepEqual(invoiceSuggestions([plan, { ...invoice, ...change }]), []);
});
