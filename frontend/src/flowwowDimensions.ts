import type { FlowwowField } from "./flowwowTypes";

const dimensionCodes = { height: "height_cm", width: "pot_diameter_cm" } as const;

export function isFlowwowDimension(field: string): field is keyof typeof dimensionCodes {
  return field === "height" || field === "width";
}

function precision(field: FlowwowField, unit?: NonNullable<FlowwowField["measure"]>[number]) {
  const values = [field.maxDecimalPlaces, unit?.maxDecimalPlaces].filter(
    (n): n is number => typeof n === "number" && Number.isInteger(n) && n >= 0,
  );
  return values.length ? Math.min(...values) : undefined;
}

function roundDimension(value: number, places: number) {
  const scale = 10 ** Math.min(places, 15);
  return Math.round(value * scale) / scale;
}

export function flowwowDimension(field: FlowwowField, attributes: Record<string, unknown>) {
  if (!isFlowwowDimension(field.field) || /упаков/i.test(field.name)) return;
  const raw = attributes[dimensionCodes[field.field]];
  if (typeof raw !== "string" && typeof raw !== "number") return;
  const cm = Number(raw);
  if (!Number.isFinite(cm) || cm <= 0) return;
  const unit = field.measure?.find((u) => u.id === 3) || field.measure?.find((u) => u.id === 6);
  if (field.type !== "decimal" && !(field.type === "measure" && unit)) return;
  const measure = field.type === "measure" ? unit : undefined;
  const places = precision(field, measure);
  const val = measure?.id === 6 ? roundDimension(cm / 2.54, places ?? 2) : cm;
  if (
    val <= 0 ||
    (places !== undefined &&
      places < 16 &&
      Math.abs(val * 10 ** places - Math.round(val * 10 ** places)) > 0.000001) ||
    [field.minValue, measure?.minValue].some((min) => min != null && val < min) ||
    [field.maxValue, measure?.maxValue].some((max) => max != null && val > max)
  )
    return;
  return measure ? { val, measure: measure.id } : val;
}

export function changeDimensionUnit(
  field: FlowwowField,
  val: number,
  from: number | undefined,
  to: number,
) {
  const unit = field.measure?.find((u) => u.id === to);
  if (!isFlowwowDimension(field.field) || !((from === 3 && to === 6) || (from === 6 && to === 3)))
    return val;
  return roundDimension(
    to === 6 ? val / 2.54 : val * 2.54,
    precision(field, unit) ?? (to === 6 ? 2 : 8),
  );
}
