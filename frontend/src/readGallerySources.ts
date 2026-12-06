import { api } from "./adminShared";
import { noGallerySources, type GallerySources } from "./unifiedGallery";
export async function readGallerySources(
  productId: number | undefined,
  variantId: number | undefined,
  query: string | null,
  signal: AbortSignal,
  skipMatching = false,
): Promise<GallerySources> {
  if (query === null) return noGallerySources;
  const scoped = !!(productId && variantId && variantId > 0);
  const path = scoped
    ? `/api/v1/admin/products/${productId}/marketplace-gallery`
    : "/api/v1/admin/catalog-editor/marketplace-gallery";
  const params = new URLSearchParams(query);
  params.set("importWBPhotos", "1");
  if (scoped) params.set("variantId", String(variantId));
  if (skipMatching) params.set("galleryMatch", "skip");
  const result = await api<GallerySources>(path + "?" + params, { signal });
  if (!result.cards) throw new Error("Не удалось прочитать галереи маркетплейсов.");
  const wb = result.cards.wb;
  if (
    wb?.photos.length &&
    (wb.photoSources?.length !== wb.photos.length ||
      wb.photoSources.some((url) => !url?.startsWith("https://")))
  )
    throw new Error("Не удалось сохранить копии фотографий Wildberries. Перечитайте галерею.");
  return result;
}
