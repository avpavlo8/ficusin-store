import type { ProcurementOrderLine, ProcurementValidation } from "./adminTypes";

export function invoiceIssue(line: ProcurementOrderLine, validation?: ProcurementValidation) {
  if (
    !validation ||
    line.invoiceExcluded ||
    !["confirmed", "deferred"].includes(line.matchStatus) ||
    line.reconciliationStatus === "missing"
  )
    return;
  const invalid = [];
  if (validation.invalidLines && (line.invoicedQuantity == null || line.quantity <= 0))
    invalid.push("количество");
  if (validation.invalidLines && line.unitPrice <= 0) invalid.push("закупочная цена");
  if (invalid.length)
    return {
      text: "В инвойсе отсутствуют или равны нулю: " + invalid.join(", "),
      action: "Открыть документы",
      target: "documents",
    };
  const fields = [];
  if (
    validation.missingDimensions &&
    !(line.deliveryPotDiameterCm || line.invoicePotDiameterCm || line.cataloguePotDiameterCm)
  )
    fields.push("диаметр");
  if (
    validation.missingDimensions &&
    !(line.deliveryHeightCm || line.invoiceHeightCm || line.catalogueHeightCm)
  )
    fields.push("высоту");
  if (fields.length)
    return {
      text: "Укажите " + fields.join(" и ") + " для расчёта места в телеге",
      action: "Ввести оценку",
      target: "estimate",
    };
  if (validation.missingLoadUnits && !/^\d+$/.test(line.loadUnit?.trim()))
    return {
      text: "В инвойсе отсутствует номер телеги",
      action: "Указать телегу",
      target: "dimensions",
    };
  if (
    line.reconciliationStatus !== "changed" &&
    line.comparisonMismatch &&
    !line.comparisonAccepted
  )
    return {
      text: "План и инвойс расходятся",
      action: "Принять расхождение",
      target: "comparison",
    };
}
