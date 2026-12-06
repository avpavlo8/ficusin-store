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
  if (variant?.siteGalleryExplicit || !cover || photos.some((item) => samePhoto(item, cover)))
    return photos;
  // A variant with its own photos also displays the shared product cover.
  return [cover, ...photos];
}

export function variantMediaToPersist(
  draft: ProductCreationDraft,
  variantId: string,
): DraftMedia[] {
  return draft.variants?.find((row) => row.id === variantId)?.media || [];
}

export function selectGalleryCover(
  draft: ProductCreationDraft,
  photo: DraftMedia,
): Partial<ProductCreationDraft> {
  const existing = draft.media.find((item) => samePhoto(item, photo));
  return {
    cover: existing || photo,
    media: existing ? draft.media : [...draft.media, photo],
    variants: draft.variants?.map((row) => {
      if (!row.media?.length || !row.media.some((item) => samePhoto(item, photo))) return row;
      return { ...row, media: variantGallery(draft, row.id) };
    }),
  };
}

export function replaceVariantGallery(
  draft: ProductCreationDraft,
  variantId: string,
  media: DraftMedia[],
): Partial<ProductCreationDraft> {
  const previous = commonCover(draft);
  const cover =
    (previous && media.find((item) => samePhoto(item, previous))) ||
    media.find((item) => item.type.startsWith("image/")) ||
    null;
  let shared = draft.media;
  if (previous && (!cover || !samePhoto(previous, cover)))
    shared = shared.filter((item) => !samePhoto(item, previous));
  if (cover && !shared.some((item) => samePhoto(item, cover))) shared = [...shared, cover];
  const variant = draft.variants?.find((row) => row.id === variantId);
  const owned = variant?.media || [];
  // An inherited cover at the front can continue to come from the product.
  // An explicitly moved cover, or one already belonging to this variant,
  // needs a gallery entry so its position survives saving and reopening.
  const scoped = media.filter(
    (item, i) =>
      !cover || i !== 0 || !samePhoto(item, cover) || owned.some((x) => samePhoto(x, item)),
  );
  return {
    cover,
    media: shared,
    variants: draft.variants?.map((row) =>
      row.id === variantId
        ? { ...row, media: scoped, mediaInitialized: true, mediaCustomized: true }
        : row,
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
