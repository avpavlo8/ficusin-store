import { api } from "./adminShared";
import type { RemoteMarketplaceCard } from "./marketplaceAutofill";

export async function lookupMarketplaceArticle(
  channel: "wb" | "ozon" | "flowwow",
  article: string,
  productId: number | undefined,
  variantId: number | undefined,
  signal: AbortSignal,
) {
  const path =
    productId && variantId && variantId > 0
      ? `/api/v1/admin/products/${productId}/marketplace-cards?variantId=${variantId}&`
      : "/api/v1/admin/catalog-editor/article?";
  const result = await api<{
    found: boolean;
    card: RemoteMarketplaceCard | null;
    staleLinks?: { wb?: { status: "missing" | "replaced"; previousId: string; article: string } };
  }>(path + new URLSearchParams({ channel, article }), { signal });
  if (
    !(result.found === false && result.card === null) &&
    !(
      result.found === true &&
      result.card?.externalIds?.offerId === article &&
      result.card.externalIds.productId &&
      result.card.card?.channel?.category &&
      (channel === "flowwow" || result.card.card.marketplace)
    )
  ) {
    throw new Error("Площадка вернула неполную карточку. Повторите поиск.");
  }
  return result;
}
