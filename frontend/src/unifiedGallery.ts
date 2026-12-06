import { galleryPhoto, galleryPhotoRef, type GalleryBase } from "./marketplaceGallery.ts";
import type { DraftMedia, DraftVariant } from "./productCreationDraft";

export const photoChannels = ["ozon", "wb", "flowwow"] as const;
export type PhotoChannel = (typeof photoChannels)[number];
export type PhotoOrder = { url: string; marketplaceOnly: boolean }[];
export type GalleryLinks = Partial<Record<PhotoChannel, string>>;
export type GallerySources = {
  cards: Partial<Record<PhotoChannel, GalleryBase>>;
  groups?: string[][];
  errors?: GalleryLinks;
  warnings?: string[];
};
export const noGallerySources: GallerySources = { cards: {} };
export const photoChannelNames = { ozon: "Ozon", wb: "Wildberries", flowwow: "Flowwow" };

export function galleryQuery(row: DraftVariant, links: GalleryLinks) {
  const params = new URLSearchParams();
  let needed = false;
  for (const channel of photoChannels) {
    const ch = channel === "flowwow" ? row.flowwow : row.marketplace[channel];
    const linked = links[channel] && links[channel] !== "!ambiguous";
    if (
      ch?.publicationPaused ||
      ch?.articleCheck === "absent" ||
      (ch?.replaceLink && ch.articleCheck !== "found") ||
      (links[channel] === "!ambiguous" && ch?.articleCheck !== "found")
    ) {
      params.set(channel + "Article", "");
    } else if (
      ch?.article &&
      (ch.articleCheck === "found" || (!linked && ch.mode === "link" && ch.existingId))
    ) {
      params.set(channel + "Article", ch.article);
      needed = true;
    } else if (linked) needed = true;
  }
  return needed ? params.toString() : null;
}

// WB reuses slot URLs when sellers change a card. Only use the live mapping for
// the current preview. Previously approved baselines keep their own photoSources.
function wbCopyMap(row: DraftVariant, sources: GallerySources) {
  const copies = new Map<string, string | undefined>();
  const saved = row.photoBases?.wb ?? row.marketplace.wb?.galleryBase;
  for (const [i, url] of sources.cards.wb?.photos.entries() || [])
    copies.set(url, sources.cards.wb?.photoSources?.[i]);
  // Use previously captured bytes for a legacy saved URL when available.
  // An old slot which no longer exists must be removed or replaced explicitly.
  for (const [i, url] of saved?.photos.entries() || [])
    copies.set(url, saved?.photoSources?.[i] || copies.get(url));
  return copies;
}

export function needsWBImport(row: DraftVariant, sources: GallerySources) {
  const copies = wbCopyMap(row, sources);
  return row.photoOrder?.some(({ url }) => copies.has(url) && copies.get(url) !== url);
}

export function unifiedPhotoOrder(
  site: DraftMedia[],
  row: DraftVariant,
  sources: GallerySources,
): PhotoOrder {
  if (row.photoOrderEdited) return row.photoOrder || [];
  const order: PhotoOrder = [];
  const groups = sources.groups || [];
  const key = (url: string) => groups.find((group) => group.includes(url))?.[0] || url;
  const wbCopies = wbCopyMap(row, sources);
  const storedByGroup = new Map(sources.cards.wb?.photoSources?.map((url) => [key(url), url]));
  const seen = new Set<string>();
  const add = (url: string, marketplaceOnly: boolean) => {
    url = wbCopies.get(url) || url;
    const id = key(url);
    if (seen.has(id)) return;
    seen.add(id);
    order.push({ url, marketplaceOnly });
  };
  if (row.photoOrder) for (const photo of row.photoOrder) add(photo.url, photo.marketplaceOnly);
  else for (const photo of site) add(galleryPhotoRef(photo), false);
  for (const channel of photoChannels) {
    const ch = channel === "flowwow" ? row.flowwow : row.marketplace[channel];
    const remote = sources.cards[channel];
    const base = row.photoBases?.[channel] ?? ch?.galleryBase;
    const previouslyKnown = new Set(
      row.photoOrder &&
      base &&
      remote &&
      base.productId === remote.productId &&
      base.offerId === remote.offerId
        ? (base.photoSources || base.photos).map(key)
        : [],
    );
    for (const url of remote?.photoSources ||
      remote?.photos ||
      (!row.photoOrder && !ch?.publicationPaused && ch?.gallery) ||
      [])
      if (!previouslyKnown.has(key(url))) add(storedByGroup.get(key(url)) || url, true);
  }
  return order;
}

export function orderMedia(order: PhotoOrder, site: DraftMedia[]) {
  return order.map(
    ({ url }, i) => site.find((p) => galleryPhotoRef(p) === url) || galleryPhoto(url, i),
  );
}

export function sameGalleryBases(a: GallerySources["cards"], b: GallerySources["cards"]) {
  return photoChannels.every((channel) => {
    const x = a[channel],
      y = b[channel];
    return (
      x?.offerId === y?.offerId &&
      x?.productId === y?.productId &&
      JSON.stringify(x?.photos) === JSON.stringify(y?.photos) &&
      JSON.stringify(x?.photoSources) === JSON.stringify(y?.photoSources)
    );
  });
}

export function needsCommonPhotoOrder(
  row: DraftVariant,
  order: PhotoOrder,
  sources: GallerySources,
) {
  const keys = (urls: string[]) =>
    urls.map((url) => sources.groups?.find((group) => group.includes(url))?.[0] || url);
  if (needsWBImport(row, sources)) return true;
  return photoChannels.some((channel) => {
    const base = sources.cards[channel];
    if (!base) return false;
    if (!row.photoOrder) return order.length > 0;
    const wanted = order.map((p) => p.url);
    const target = channel === "flowwow" ? wanted.slice(0, 6) : wanted;
    return JSON.stringify(keys(base.photoSources || base.photos)) !== JSON.stringify(keys(target));
  });
}
