export const priceChannels = [
  ["wb", "Wildberries"],
  ["ozon", "Ozon"],
  ["flowwow", "Flowwow"],
] as const;

export type PriceChannel = (typeof priceChannels)[number][0];

export type PriceConfirmationLine = {
  variantId: number;
  sitePriceMinor: number;
  name: string;
  amounts: Partial<Record<PriceChannel, string>>;
  formula?: boolean;
  initialWbTargetId?: string;
};

export type MarketplacePriceSelection = {
  variantId: number;
  sitePriceMinor: number;
  prices: Array<{
    channel: PriceChannel;
    priceMinor: number;
    formula?: boolean;
    initialWbTargetId?: string;
  }>;
};

export function positivePriceMinor(value: string | undefined) {
  if (!value || !/^\d+(?:\.\d{0,2})?$/.test(value)) return 0;
  const minor = Math.round(Number(value) * 100);
  return minor > 0 && minor <= 100_000_000_000 ? minor : 0;
}

export function automaticFlowwowPrice(sitePrice: string) {
  return positivePriceMinor(sitePrice.trim().replace(",", "."));
}
