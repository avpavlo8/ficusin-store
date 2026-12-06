import { marketplaceMissing, marketplaceOf, type OzonAttribute } from "./catalogEditorChannels.ts";
import { attributeRole, marketplaceSiteAttribute } from "./marketplaceAttributes.ts";
import { flowwowDimension } from "./flowwowDimensions.ts";
import type { FlowwowField } from "./flowwowTypes";
import type { DraftVariant, ProductCreationDraft } from "./productCreationDraft";
import { editorContent } from "./variantContent.ts";
import { photoChannelNames, type GalleryLinks } from "./unifiedGallery.ts";

function filled(value: unknown): boolean {
  if (typeof value === "string") return Boolean(value.trim());
  if (Array.isArray(value)) return value.length > 0 && value.every(filled);
  if (value && typeof value === "object") {
    if ("value" in value) return filled(value.value);
    if ("quantity" in value)
      return (
        "name" in value &&
        filled(value.name) &&
        Number(value.quantity) > 0 &&
        "measure" in value &&
        filled(value.measure)
      );
    if ("link" in value || "type" in value) return "type" in value && filled(value.type);
    if ("val" in value || "measure" in value)
      return "val" in value && filled(value.val) && "measure" in value && filled(value.measure);
    return Object.keys(value).length > 0;
  }
  return value !== undefined && value !== null;
}

function missingMarketplace(
  row: DraftVariant,
  name: string,
  description: string,
  channel: "wb" | "ozon",
  fields: OzonAttribute[],
  creating: boolean,
) {
  const market = row.marketplace,
    ch = market[channel];
  const missing: string[] = [];
  for (const field of fields) {
    if (!field.required && !field.is_required) continue;
    const role = attributeRole(field, channel);
    const code = marketplaceSiteAttribute(field.name),
      id = String(field.id || field.charcID);
    let value: unknown;
    if (role === "description") {
      if (!creating && ch.description === undefined) continue;
      value =
        ch.description ??
        (market.contentFromMarketplace ? market.description : market.description || description);
    } else if (
      role === "common" &&
      /^(название|наименование)( товара)?$/i.test(field.name.trim())
    ) {
      if (!creating && ch.name === undefined) continue;
      value = ch.name ?? (market.contentFromMarketplace ? market.name : market.name || name);
    } else if (role === "type") {
      value = ch.category.typeId || undefined;
    } else if (role) {
      // Category, article, brand, model and units are checked by marketplaceMissing.
      continue;
    } else if (code) {
      value = row.attributes[code] ?? (!creating ? ch.attributes?.[id] : undefined);
      if (!creating && value == null) continue;
    } else {
      if (!creating && !Object.hasOwn(ch.attributes || {}, id)) continue;
      value = ch.attributes?.[id];
    }
    if (!filled(value)) missing.push(field.name);
  }
  return missing;
}

function missingFlowwow(
  row: DraftVariant,
  name: string,
  description: string,
  fields: FlowwowField[],
  creating: boolean,
  hasPhotos: boolean,
) {
  const ch = row.flowwow!;
  const attributes: Record<string, unknown> = { ...ch.remoteDimensions, ...ch.attributes };
  for (const field of fields) attributes[field.field] ??= flowwowDimension(field, row.attributes);
  Object.assign(attributes, {
    name: ch.name ?? name,
    description: ch.description ?? description,
    offerId: ch.article ?? row.sku,
    subCategoryId: ch.category.id,
    productType: 1,
    stock: true,
    images: hasPhotos || undefined,
    discount: "0",
    price: row.price,
  });
  return fields
    .filter((field) => {
      if (
        !field.required ||
        filled(attributes[field.field]) ||
        field.dependsOn?.some((key) => filled(attributes[key]))
      )
        return false;
      // Unspecified properties of an existing product come from its live snapshot.
      return (
        creating ||
        Object.hasOwn(ch.attributes || {}, field.field) ||
        (field.field === "description" && ch.description !== undefined) ||
        (field.field === "name" && ch.name !== undefined)
      );
    })
    .map((field) => field.name);
}

export async function requiredEditorAttributes(
  draft: ProductCreationDraft,
  links: Record<string, GalleryLinks>,
  read: (path: string) => Promise<unknown>,
) {
  const rows = (draft.variants || []).filter((row) => !row.archived && !row.removePending);
  const basics = rows.flatMap((row) => {
    if (row.flowwow?.articleGeneration)
      return ["проверка нового артикула Flowwow для " + row.label];
    const pending = [row.marketplace.wb, row.marketplace.ozon, row.flowwow].find(
      (ch) => ch?.articleCheck === "pending" || ch?.articleCheck === "failed",
    );
    if (pending) return ["проверка артикула «" + pending.article + "»"];
    return marketplaceMissing(marketplaceOf(row), links[String(row.serverId)]);
  });
  if (basics.length) throw new Error("Заполните: " + [...new Set(basics)].join(", ") + ".");
  const missing: string[] = [];
  for (const row of rows) {
    const content = editorContent(draft, row);
    const market = marketplaceOf(row);
    for (const channel of ["ozon", "wb", "flowwow"] as const) {
      const ch = channel === "flowwow" ? row.flowwow : market[channel],
        link = links[String(row.serverId)]?.[channel];
      if (
        !ch ||
        ch.publicationPaused ||
        (!ch.enabled && ch.mode !== "link" && !link) ||
        (link === "!ambiguous" && !ch.replaceLink)
      )
        continue;
      const creating = ch.mode !== "link" && (!link || !!ch.replaceLink);
      if (
        !creating &&
        !(ch.name !== undefined && !filled(ch.name)) &&
        !(ch.description !== undefined && !filled(ch.description)) &&
        !Object.values(ch.attributes || {}).some((value) => !filled(value))
      )
        continue;
      const label = photoChannelNames[channel] + " · " + (row.label || row.sku || "вариант");
      if (!ch.category.id) {
        if (creating) missing.push(label + " — категория");
        continue;
      }
      let names: string[];
      if (channel === "flowwow") {
        const data = (await read(
          "/api/v1/admin/flowwow/references?kind=attributes&category=" +
            encodeURIComponent(ch.category.id),
        )) as { data: FlowwowField[] };
        if (!Array.isArray(data.data))
          throw new Error("Не удалось прочитать характеристики " + label + ".");
        const media = row.media?.length || row.mediaCustomized ? row.media : draft.media;
        const hasPhotos =
          (row.photoOrder?.length ??
            row.flowwow?.gallery?.length ??
            media?.filter((item) => item.type.startsWith("image/")).length ??
            0) > 0;
        names = missingFlowwow(
          row,
          content.name,
          content.description,
          data.data,
          creating,
          hasPhotos,
        );
      } else {
        const typeId = market[channel].category.typeId || 0;
        const data = (await read(
          `/api/v1/admin/catalog-editor/references?channel=${channel}&kind=attributes&category=${encodeURIComponent(ch.category.id)}&typeId=${typeId}`,
        )) as { data: { result?: OzonAttribute[]; data?: OzonAttribute[] } };
        const fields = data.data?.result ?? data.data?.data;
        if (!Array.isArray(fields))
          throw new Error("Не удалось прочитать характеристики " + label + ".");
        names = missingMarketplace(
          row,
          content.name,
          content.description,
          channel,
          fields,
          creating,
        );
      }
      if (names.length) missing.push(label + " — " + names.join(", "));
    }
  }
  return missing;
}

export async function validateEditorSubmission(
  current: () => ProductCreationDraft,
  links: Record<string, GalleryLinks>,
  canManage: boolean,
  read: (path: string) => Promise<unknown>,
) {
  const requests = new Map<string, Promise<unknown>>();
  const load = (path: string) => {
    const cached = requests.get(path);
    if (cached) return cached;
    const req = read(path);
    requests.set(path, req);
    return req;
  };
  // The form stays editable while a reference request is in flight. Validate the
  // final draft before allowing even the initial create request to leave.
  let snapshot: ProductCreationDraft;
  do {
    snapshot = current();
    const invalid = snapshot.variants?.find(
      (row) =>
        !row.archived &&
        !row.removePending &&
        (!row.price.trim() || !Number.isFinite(Number(row.price)) || Number(row.price) < 0),
    );
    if (invalid)
      throw new Error(
        `Укажите цену на сайте для варианта «${invalid.label || "Диаметр не указан"}».`,
      );
    const missing = canManage ? await requiredEditorAttributes(snapshot, links, load) : [];
    if (snapshot === current() && missing.length)
      throw new Error("Заполните обязательные характеристики: " + missing.join(". ") + ".");
  } while (snapshot !== current());
}
