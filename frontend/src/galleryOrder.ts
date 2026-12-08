import type { DraftMedia, ProductCreationDraft } from "./productCreationDraft";

export function moveGalleryPhoto(items: DraftMedia[], id: string, targetId: string): DraftMedia[] {
  if (id === targetId) return items;
  const moved = items.find((item) => item.id === id);
  if (!moved) return items;
  const rest = items.filter((item) => item.id !== id);
  const index = items.findIndex((item) => item.id === targetId);
  if (index < 0) return items;
  return [...rest.slice(0, index), moved, ...rest.slice(index)];
}

export function commonCover(draft: ProductCreationDraft): DraftMedia | undefined {
  return draft.cover === undefined
    ? draft.media.find((item) => item.type.startsWith("image/"))
    : draft.cover || undefined;
}

const samePhoto = (a: DraftMedia, b: DraftMedia) =>
  a.id === b.id || Boolean(a.source && a.source === b.source);

export function variantGallery(draft: ProductCreationDraft, variantId: string): DraftMedia[] {
  const variant = draft.variants?.find((item) => item.id === variantId);
  const photos =
    variant?.siteGalleryExplicit || variant?.mediaCustomized || variant?.media?.length
      ? variant.media || []
      : draft.media;
  const cover = commonCover(draft);
  return cover ? photos.filter((item) => !samePhoto(item, cover)) : photos;
}

export function variantMediaToPersist(
  draft: ProductCreationDraft,
  variantId: string,
): DraftMedia[] {
  const owned = draft.variants?.find((row) => row.id === variantId)?.media || [];
  const cover = commonCover(draft);
  return cover ? owned.filter((item) => !samePhoto(item, cover)) : owned;
}

export function selectGalleryCover(
  draft: ProductCreationDraft,
  photo: DraftMedia,
): Partial<ProductCreationDraft> {
  const existing = draft.media.find((item) => samePhoto(item, photo));
  return {
    cover: existing || photo,
    media: existing ? draft.media : [...draft.media, photo],
  };
}

export function replaceVariantGallery(
  draft: ProductCreationDraft,
  variantId: string,
  media: DraftMedia[],
): Partial<ProductCreationDraft> {
  return {
    variants: draft.variants?.map((row) =>
      row.id === variantId ? { ...row, media, mediaInitialized: true, mediaCustomized: true } : row,
    ),
  };
}

export function appendGalleryMedia(
  draft: ProductCreationDraft,
  variantId: string,
  photo: DraftMedia,
): Partial<ProductCreationDraft> {
  return replaceVariantGallery(draft, variantId, [...variantGallery(draft, variantId), photo]);
}
