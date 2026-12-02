import type { PlantPassport, Product } from "./adminTypes";
import type { DraftVariant, ProductCreationDraft } from "./productCreationDraft";

export type VariantContent = Partial<
  Pick<
    Product,
    | "name"
    | "latinName"
    | "description"
    | "shortDescription"
    | "careInstructions"
    | "importantWarnings"
    | "plantKind"
    | "lightLevel"
    | "watering"
    | "heightClass"
    | "careLevel"
    | "placement"
    | "petSafety"
    | "growthHabit"
  >
> & {
  attributes?: DraftVariant["attributes"];
  passport?: Partial<PlantPassport>;
};

export function editorContent(draft: ProductCreationDraft, variant: DraftVariant) {
  const values = variant.contentOverrides;
  if (!values) return draft;
  return {
    ...draft,
    name: values.name ?? draft.name,
    latinName: values.latinName ?? draft.latinName,
    description: values.description ?? draft.description,
    care: values.careInstructions ?? draft.care,
    warnings:
      "importantWarnings" in values ? (values.importantWarnings || []).join("\n") : draft.warnings,
    attributes: { ...draft.attributes, ...values.attributes },
    passport: { ...draft.passport, ...values.passport },
    faq:
      values.passport && "faq" in values.passport
        ? (values.passport.faq || []).map((row, i) => ({ ...row, id: variant.id + "-faq-" + i }))
        : draft.faq,
  };
}

export function editContent(
  draft: ProductCreationDraft,
  row: DraftVariant,
  patch: Partial<ProductCreationDraft>,
): Partial<ProductCreationDraft> {
  const overrides: VariantContent = { ...row.contentOverrides };
  const common = { ...patch };
  for (const [field, key] of [
    ["name", "name"],
    ["latinName", "latinName"],
    ["description", "description"],
    ["care", "careInstructions"],
  ] as const) {
    if (field in patch && key in overrides) {
      overrides[key] = patch[field];
      delete common[field];
    }
  }
  if ("warnings" in patch && "importantWarnings" in overrides) {
    overrides.importantWarnings = (patch.warnings || "")
      .split("\n")
      .map((line) => line.trim())
      .filter(Boolean);
    delete common.warnings;
  }
  if (patch.faq && overrides.passport && "faq" in overrides.passport) {
    overrides.passport = {
      ...overrides.passport,
      faq: patch.faq.map(({ question, answer }) => ({ question, answer })),
    };
    delete common.faq;
  }
  if (patch.attributes && overrides.attributes) {
    const attrs = { ...draft.attributes };
    overrides.attributes = { ...overrides.attributes };
    for (const [key, value] of Object.entries(patch.attributes)) {
      if (key in overrides.attributes) overrides.attributes[key] = value;
      else attrs[key] = value;
    }
    common.attributes = attrs;
  }
  if (patch.passport && overrides.passport) {
    const values = { ...draft.passport };
    overrides.passport = { ...overrides.passport };
    for (const key of Object.keys(patch.passport) as (keyof NonNullable<
      ProductCreationDraft["passport"]
    >)[]) {
      if (key in overrides.passport) overrides.passport[key] = patch.passport[key];
      else values[key] = patch.passport[key];
    }
    common.passport = values;
  }
  if (JSON.stringify(overrides) !== JSON.stringify(row.contentOverrides || {})) {
    common.variants = draft.variants?.map((v) =>
      v.id === row.id ? { ...v, contentOverrides: overrides } : v,
    );
  }
  return common;
}
