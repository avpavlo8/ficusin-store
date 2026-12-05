import type { DraftMedia } from "./productCreationDraft";
import type { RemoteMarketplaceCard } from "./marketplaceAutofill";

export type GalleryBase = { productId: string; offerId: string; photos: string[] };
export type ChannelGallery = {
  gallery?: string[];
  galleryBase?: GalleryBase;
  galleryEdited?: boolean;
};
export const galleryLimits = { wb: 30, ozon: 15, flowwow: 6 };

export function gallerySnapshot(card: RemoteMarketplaceCard): GalleryBase | undefined {
  if (!Array.isArray(card.gallery)) return undefined;
  return {
    productId: card.externalIds.productId,
    offerId: card.externalIds.offerId,
    photos: card.gallery,
  };
}

export function galleryPhotoRef(item: DraftMedia) {
  return item.source || `draft-photo:${item.id}/${encodeURIComponent(item.name)}`;
}

export function galleryPhoto(ref: string, index: number): DraftMedia {
  if (ref.startsWith("draft-photo:")) {
    const [id, name] = ref.slice("draft-photo:".length).split("/");
    return { id, name: decodeURIComponent(name || ""), type: "image/jpeg" };
  }
  return { id: ref, source: ref, name: `Фото ${index + 1}`, type: "image/jpeg" };
}
