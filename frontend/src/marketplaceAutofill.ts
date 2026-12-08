import type { MarketplaceCommon, MarketplaceChannel } from "./catalogEditorChannels";
export type RemoteMarketplaceCard = {
  card: {
    name: string;
    description: string;
    marketplace: MarketplaceCommon;
    channel: MarketplaceChannel;
  };
  gallery?: string[];
  externalIds: { productId: string; offerId: string };
};
export function mergeMarketplaceCards(
  current: MarketplaceCommon,
  cards: Partial<Record<"wb" | "ozon", RemoteMarketplaceCard>>,
): MarketplaceCommon {
  const merged: MarketplaceCommon = {
    ...current,
    wb: { ...current.wb },
    ozon: { ...current.ozon },
  };
  const untouchedOzon = !current.ozon.category.id && !current.model;
  for (const channel of ["ozon", "wb"] as const) {
    const remote = cards[channel];
    if (!remote?.externalIds?.offerId || !remote.card?.channel || !remote.card.marketplace)
      continue;
    const source = remote.card.marketplace,
      local = merged[channel];
    if (local.publicationPaused) continue;
    const remoteArticle = remote.externalIds.offerId;
    const switching = local.replaceLink && local.article?.trim() !== remoteArticle;
    if (switching) continue;
    merged[channel] = {
      ...local,
      article: remoteArticle || local.article,
      remoteText: {
        name: remote.card.channel.name ?? (source.name || remote.card.name),
        description:
          remote.card.channel.description ?? (source.description || remote.card.description),
      },
      ...(channel === "wb" && {
        remoteExcludeDocuments: remote.card.channel.excludeDocuments,
        brand: local.brand ?? remote.card.channel.brand ?? (source.brand || undefined),
        tnved: local.tnved ?? remote.card.channel.tnved ?? (source.tnved || undefined),
      }),
      linkedArticle: remoteArticle,
      replaceLink: false,
      mode: "create",
      existingId:
        channel === "wb"
          ? remote.externalIds.productId
          : local.existingId || remote.externalIds.offerId,
      ...(channel === "wb" && { articleCheck: "found", confirmedNewArticle: undefined }),
      category: local.category.id ? local.category : remote.card.channel.category,
      attributes: { ...remote.card.channel.attributes, ...local.attributes },
    };
    if (channel === "ozon") {
      for (const key of ["brand", "tnved", "model"] as const)
        if (!merged[key] && source[key]) merged[key] = source[key];
      if (!merged.brandId && merged.brand === source.brand) merged.brandId = source.brandId;
      if (!merged.tnvedId && merged.tnved === source.tnved) merged.tnvedId = source.tnvedId;
      if (untouchedOzon && source.units > 0) merged.units = source.units;
    }
  }
  return merged;
}

// Switching identity replaces content rather than merging it with the old card.
export function replaceMarketplaceCard(
  current: MarketplaceCommon,
  channel: "wb" | "ozon",
  remote: RemoteMarketplaceCard,
): MarketplaceCommon {
  const local = current[channel];
  if (
    !remote?.externalIds?.offerId ||
    !remote.card?.channel ||
    !remote.card.marketplace ||
    local.article?.trim() !== remote.externalIds.offerId
  )
    return current;
  const source = remote.card.marketplace;
  return {
    ...current,
    ...(channel === "ozon" && {
      brand: source.brand || "",
      brandId: source.brandId,
      tnved: source.tnved || "",
      tnvedId: source.tnvedId,
      model: source.model || "",
      units: source.units || 0,
    }),
    [channel]: {
      ...local,
      ...(channel === "wb" && {
        brand: remote.card.channel.brand ?? source.brand,
        tnved: remote.card.channel.tnved ?? source.tnved,
      }),
      excludeDocuments: undefined,
      remoteExcludeDocuments: channel === "wb" ? remote.card.channel.excludeDocuments : undefined,
      gallery: undefined,
      galleryBase: undefined,
      galleryEdited: undefined,
      articleCheck: "found",
      enabled: true,
      mode: "link",
      name: remote.card.channel.name ?? (source.name || remote.card.name || ""),
      description:
        remote.card.channel.description ?? (source.description || remote.card.description || ""),
      existingId:
        channel === "wb" ? remote.externalIds.productId : `id:${remote.externalIds.productId}`,
      category: { ...remote.card.channel.category },
      attributes: { ...remote.card.channel.attributes },
    },
  };
}
