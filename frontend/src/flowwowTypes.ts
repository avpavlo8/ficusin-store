import type { ChannelGallery } from "./marketplaceGallery";
import type { ArticleCheck } from "./MarketplaceSellerArticle";
export type FlowwowChannel = ChannelGallery & {
  enabled: boolean;
  mode: "create" | "link";
  existingId: string;
  article?: string;
  name?: string;
  description?: string;
  articleCheck?: ArticleCheck;
  remoteDimensions?: Record<string, unknown>;
  articleGeneration?: {
    candidate: string;
    error?: string;
    retryable?: boolean;
    retrySeconds?: number;
  };
  publicationPaused?: boolean;
  replaceLink?: boolean;
  category: { id: string; name: string };
  attributes?: Record<string, unknown>;
};
export const blankFlowwow = (): FlowwowChannel => ({
  enabled: false,
  mode: "create",
  existingId: "",
  category: { id: "", name: "" },
});
export type FlowwowField = {
  field: string;
  name: string;
  type: string;
  required: boolean;
  maxItems?: number;
  dependsOn?: string[];
  minValue?: number;
  maxValue?: number;
  maxDecimalPlaces?: number;
  values?: Array<{ id: number | string; name: string }>;
  measure?: Array<{ id: number; minValue?: number; maxValue?: number; maxDecimalPlaces?: number }>;
};

export function flowwowPlan(value: FlowwowChannel) {
  const copy = { ...value };
  delete copy.articleCheck;
  delete copy.galleryEdited;
  delete copy.articleGeneration;
  delete copy.remoteDimensions;
  return copy;
}
