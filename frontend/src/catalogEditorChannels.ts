import type { DraftVariant } from "./productCreationDraft";
export type ChannelCategory = { id: string; name: string; typeId?: number };
export type MarketplaceAttributeValue =
  | string
  | Array<{ value: string; dictionaryValueId?: number }>;
export type ChannelContent = Pick<
  MarketplaceCommon,
  "name" | "description" | "brand" | "brandId" | "model" | "tnved" | "tnvedId" | "units"
>;
export type MarketplaceChannel = {
  lookupVerified?: boolean;
  content?: ChannelContent;
  article?: string;
  linkedArticle?: string;
  replaceLink?: boolean;
  enabled: boolean;
  mode: "create" | "link";
  existingId: string;
  category: ChannelCategory;
  attributes?: Record<string, MarketplaceAttributeValue>;
};
export type MarketplaceCommon = {
  contentFromMarketplace?: boolean;
  name: string;
  article: string;
  description: string;
  brand: string;
  brandId?: number;
  model: string;
  tnved: string;
  tnvedId?: number;
  units: number;
  ozon: MarketplaceChannel;
  wb: MarketplaceChannel;
};
export type SabyEditorConfig = {
  category: ChannelCategory;
  folder: ChannelCategory;
  mode: "create" | "link";
  existingCode: string;
};
export type SabyEditorField = keyof SabyEditorConfig;
export type SabyEditorTouched = Partial<Record<SabyEditorField, true>>;
export type SabyReadLink = {
  id: string;
  code: string;
  category: ChannelCategory;
  folder: ChannelCategory;
};
export const blankCategory = (): ChannelCategory => ({ id: "", name: "" });
export const blankMarketplaceChannel = (): MarketplaceChannel => ({
  enabled: false,
  mode: "create",
  existingId: "",
  category: blankCategory(),
});
export function marketplaceOf(v: DraftVariant): MarketplaceCommon {
  const channel = (value: MarketplaceChannel): MarketplaceChannel => {
    const payload = { ...value };
    // This baseline belongs to the article picker, not the editor-plan API.
    delete payload.linkedArticle;
    return payload;
  };
  return { ...v.marketplace, wb: channel(v.marketplace.wb), ozon: channel(v.marketplace.ozon) };
}
export function sabyOf(v: DraftVariant): SabyEditorConfig {
  return v.sabyEditor;
}
export function marketplaceMissing(
  m: MarketplaceCommon,
  linked: Partial<Record<"wb" | "ozon", string>> = {},
): string[] {
  const missing: string[] = [];
  for (const [label, ch] of [
    ["Ozon", m.ozon],
    ["Wildberries", m.wb],
  ] as const) {
    if (linked[label === "Ozon" ? "ozon" : "wb"]) {
      if (ch.article !== undefined && !ch.article.trim()) missing.push(`Артикул продавца ${label}`);
      continue;
    }
    if (!ch.enabled && ch.mode !== "link") continue;
    if (ch.mode === "link") {
      if (!ch.existingId.trim() || !ch.lookupVerified || !ch.content) {
        missing.push(`Проверка существующей карточки ${label}`);
      } else if (!ch.content.name.trim()) {
        missing.push(`Название ${label}`);
      }
      continue;
    }
    if (!ch.category.id) missing.push(`Категория ${label}`);
    if (ch.article !== undefined && !ch.article.trim()) missing.push(`Артикул продавца ${label}`);
    const content = ch.content || m;
    for (const [value, title] of [
      [content.brand, `Бренд ${label}`],
      [content.tnved, `ТН ВЭД ${label}`],
    ] as const)
      if (!value.trim()) missing.push(title);
    if (label === "Ozon") {
      if (!content.model.trim()) missing.push("Название модели");
      if (content.units < 1) missing.push("Единиц в одном товаре");
    }
  }
  return [...new Set(missing)];
}
export type OzonAttribute = {
  id: number;
  name: string;
  is_required?: boolean;
  dictionary_id?: number;
  required?: boolean;
  charcID?: number;
  type?: string;
  charcType?: number;
  maxCount?: number;
  max_value_count?: number;
};
export function flattenCategories(channel: "ozon" | "wb", data: unknown): ChannelCategory[] {
  const raw = data as {
    result?: Array<Record<string, unknown>>;
    data?: Array<Record<string, unknown>>;
  };
  const result: ChannelCategory[] = [];
  const walk = (nodes: Array<Record<string, unknown>>, path: string[], parent: number) => {
    for (const n of nodes) {
      const title = String(n.category_name || n.type_name || n.subjectName || "");
      const category = Number(n.description_category_id || parent);
      const typeId = Number(n.type_id || 0);
      if (channel === "wb")
        result.push({
          id: String(n.subjectID),
          name: [n.parentName, title].filter(Boolean).join(" / "),
        });
      else if (typeId)
        result.push({
          id: String(category),
          typeId,
          name: [...path, title].filter(Boolean).join(" / "),
        });
      if (Array.isArray(n.children))
        walk(
          n.children as Array<Record<string, unknown>>,
          [...path, title].filter(Boolean),
          category,
        );
    }
  };
  walk(raw?.result || raw?.data || [], [], 0);
  return result;
}
