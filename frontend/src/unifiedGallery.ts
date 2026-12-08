import {
  galleryLimits,
  galleryPhoto,
  galleryPhotoRef,
  type GalleryBase,
} from "./marketplaceGallery.ts";
import type { DraftMedia, DraftVariant } from "./productCreationDraft";

export const photoChannels = ["ozon", "wb", "flowwow"] as const;
export type PhotoChannel = (typeof photoChannels)[number];
export type PhotoOrder = { url: string; marketplaceOnly: boolean }[];
export type CoverChannel = "ozon" | "wb";
export type PhotoCovers = Partial<Record<CoverChannel, string>>;
export function coverFirst(urls: string[], cover?: string) {
  return cover ? [cover, ...urls.filter((url) => url !== cover)] : urls;
}

export function siteCoverRefs(order: PhotoOrder, sources?: GallerySources) {
  const cover =
    sources?.productCover !== undefined
      ? sources.productCover
      : order.find((photo) => !photo.marketplaceOnly)?.url;
  return coverPhotoRefs(undefined, sources, cover ? [cover] : []);
}

export function channelPhotoOrder(
  order: PhotoOrder,
  channel: PhotoChannel,
  cover?: string,
  sources?: GallerySources,
) {
  if (channel === "flowwow" && sources?.productCover !== undefined) {
    return coverFirst(
      order.map((photo) => photo.url),
      sources.productCover || undefined,
    ).slice(0, galleryLimits.flowwow);
  }
  if (channel === "flowwow") {
    const limit = galleryLimits.flowwow;
    const siteCover = order.findIndex((photo) => !photo.marketplaceOnly);
    return (
      siteCover >= limit ? [...order.slice(0, limit - 1), order[siteCover]] : order.slice(0, limit)
    ).map((photo) => photo.url);
  }
  const excluded = siteCoverRefs(order, sources);
  return coverFirst(
    order.map((photo) => photo.url).filter((url) => !excluded.has(url)),
    cover && !excluded.has(cover) ? cover : undefined,
  );
}

export function remainingPhotoCovers(covers: PhotoCovers | undefined, order: PhotoOrder) {
  return (
    covers &&
    Object.fromEntries(
      Object.entries(covers).filter(([, ref]) => order.some((photo) => photo.url === ref)),
    )
  );
}
export async function resolvePhotoCovers(
  covers: PhotoCovers,
  resolve: (item: DraftMedia) => Promise<string>,
): Promise<PhotoCovers> {
  const resolved: PhotoCovers = {};
  for (const channel of ["ozon", "wb"] as const) {
    const ref = covers[channel];
    if (ref) resolved[channel] = await resolve(galleryPhoto(ref, 0));
  }
  return resolved;
}

export function coverEditsAfterArticleChange(row: DraftVariant, next: DraftVariant["marketplace"]) {
  const covers = { ...row.photoCovers };
  const edits = { ...row.photoCoverEdits };
  let changed = false;
  for (const channel of ["ozon", "wb"] as const) {
    const before = row.marketplace[channel];
    const oldArticle = before.article?.trim() || before.linkedArticle;
    if (
      !oldArticle ||
      before.article === next[channel].article ||
      oldArticle === next[channel].article?.trim()
    )
      continue;
    // A provisional cover for a new card survives typing its first article.
    if (
      !before.gallery &&
      !before.galleryBase &&
      !before.linkedArticle &&
      !before.existingId &&
      !edits[channel]?.base
    )
      continue;
    if (edits[channel] || (!row.photoOrder && covers[channel])) {
      delete edits[channel];
      if (!row.photoOrder) delete covers[channel];
      changed = true;
    }
  }
  return changed ? { photoCovers: covers, photoCoverEdits: edits } : {};
}

// Before a shared order exists, retain the other photos of this particular card.
export function coverEditGallery(
  row: DraftVariant,
  channel: CoverChannel,
  order: PhotoOrder,
  sources: GallerySources,
  cover?: string,
) {
  const base = sources.cards[channel];
  const common = order.map((photo) => photo.url);
  const channelPhotos = base?.photoSources ?? base?.photos ?? row.marketplace[channel]?.gallery;
  const group = (url: string) => sources.groups?.find((urls) => urls.includes(url));
  const wbCopies = channel === "wb" ? wbCopyMap(row, sources) : undefined;
  const canonical = (url: string) => {
    const source = wbCopies?.get(url) || url;
    return common.find((ref) => ref === source || group(source)?.includes(ref)) || source;
  };
  const excluded = siteCoverRefs(order, sources);
  const eligible = (
    row.photoOrder || !channelPhotos ? common : [...new Set(channelPhotos.map(canonical))]
  ).filter((url) => !excluded.has(url));
  const wanted = cover || common.find((url) => !excluded.has(url));
  return coverFirst(eligible, wanted && !excluded.has(wanted) ? wanted : undefined);
}
export type GalleryLinks = Partial<Record<PhotoChannel, string>>;
export type GallerySources = {
  productCover?: string | null;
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

// A cover selected for a marketplace is excluded from the site and Saby.
// Include known aliases so a cached WB copy cannot expose the same site photo.
export function coverPhotoRefs(
  covers?: PhotoCovers,
  sources?: GallerySources,
  hidden: string[] = [],
) {
  const refs = new Set([...Object.values(covers || {}), ...hidden]);
  for (const group of sources?.groups || []) {
    if (group.some((url) => refs.has(url))) group.forEach((url) => refs.add(url));
  }
  return refs;
}
export function displayedPhotoCovers(
  covers: PhotoCovers | undefined,
  order: PhotoOrder,
  sources: GallerySources,
) {
  if (!covers) return undefined;
  const displayed: PhotoCovers = {};
  for (const channel of ["ozon", "wb"] as const) {
    const url = covers[channel];
    if (!url) continue;
    const refs = coverPhotoRefs({ [channel]: url }, sources);
    displayed[channel] = order.find((p) => refs.has(p.url))?.url || url;
  }
  return displayed;
}
export function coverScopedOrder(order: PhotoOrder, refs: Set<string>) {
  return order.map((photo) =>
    refs.has(photo.url) && !photo.marketplaceOnly ? { ...photo, marketplaceOnly: true } : photo,
  );
}

export function unifiedPhotoOrder(
  site: DraftMedia[],
  row: DraftVariant,
  sources: GallerySources,
): PhotoOrder {
  const coverRefs = coverPhotoRefs(row.photoCovers, sources, row.hiddenCoverPhotos);
  const shared = siteCoverRefs([], sources);
  const order: PhotoOrder = [];
  const groups = sources.groups || [];
  const key = (url: string) => groups.find((group) => group.includes(url))?.[0] || url;
  const wbCopies = wbCopyMap(row, sources);
  const storedByGroup = new Map(sources.cards.wb?.photoSources?.map((url) => [key(url), url]));
  const seen = new Set<string>();
  const add = (url: string, marketplaceOnly: boolean) => {
    url = wbCopies.get(url) || url;
    const id = key(url);
    if (seen.has(id) || shared.has(url)) return;
    seen.add(id);
    order.push({ url, marketplaceOnly });
  };
  if (row.photoOrderEdited) {
    for (const photo of row.photoOrder || []) add(photo.url, photo.marketplaceOnly);
    return coverScopedOrder(order, coverRefs);
  }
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
  // Legacy cover-only plans can have neither a common photo order nor a live
  // gallery (for example before entering the article of a new card).
  for (const url of Object.values(row.photoCovers || {})) add(url, true);
  return coverScopedOrder(order, coverRefs);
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
    const target = channelPhotoOrder(
      order,
      channel,
      channel === "flowwow" ? undefined : row.photoCovers?.[channel],
      sources,
    );
    return JSON.stringify(keys(base.photoSources || base.photos)) !== JSON.stringify(keys(target));
  });
}
