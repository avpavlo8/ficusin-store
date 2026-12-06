import type { DraftVariant } from "./productCreationDraft";
import type { GalleryLinks, PhotoChannel } from "./unifiedGallery";

export type MarketplaceTextEdits = { name?: string; description?: string };
export function textTarget(
  row: Pick<DraftVariant, "marketplace" | "flowwow">,
  channel: PhotoChannel,
  links: GalleryLinks,
) {
  const ch = channel === "flowwow" ? row.flowwow : row.marketplace[channel];
  if (!ch || ch.publicationPaused || ch.articleCheck === "pending" || ch.articleCheck === "failed")
    return false;
  const link = links[channel];
  if (
    link === "!ambiguous" &&
    ch.articleCheck !== "found" &&
    !(channel !== "flowwow" && row.marketplace[channel].confirmedNewArticle)
  )
    return false;
  return !!(ch.enabled || link || ch.article?.trim() || (ch.mode === "link" && ch.existingId));
}

// A shared edit belongs to one size. Project it only onto selected destinations;
// the raw channel values stay intact when the user disconnects a destination.
export function projectMarketplaceTexts(row: DraftVariant, links: GalleryLinks): DraftVariant {
  const edits = row.marketplaceTextEdits;
  if (!edits) return row;
  let m = row.marketplace;
  for (const key of ["wb", "ozon"] as const) {
    if (!textTarget(row, key, links)) continue;
    const ch = m[key];
    m = {
      ...m,
      [key]: { ...ch, ...edits, ...(ch.mode === "link" && { updateLinkedContent: true }) },
    };
  }
  const flowwow =
    edits.description !== undefined && row.flowwow && textTarget(row, "flowwow", links)
      ? { ...row.flowwow, description: edits.description }
      : row.flowwow;
  return { ...row, marketplace: m, flowwow };
}

export function sharedTextInput(
  values: (string | undefined)[],
  inherited: string,
  mixed: string,
  edited?: string,
) {
  if (edited !== undefined) return { value: edited, placeholder: "" };
  if (values.every((value) => value === undefined))
    return {
      value: "",
      placeholder: inherited ? "С сайта: " + inherited : "На сайте поле не заполнено",
    };
  const first = values[0] ?? inherited;
  if (values.some((value) => (value ?? inherited) !== first))
    return { value: "", placeholder: mixed };
  return { value: first, placeholder: first ? "" : "На площадке поле не заполнено" };
}
