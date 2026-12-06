import { useEffect, useEffectEvent } from "react";
import { lookupMarketplaceArticle } from "./lookupMarketplaceArticle";

export function FlowwowArticleLookup({
  candidate,
  productId,
  variantId,
  onResult,
}: {
  candidate: string;
  productId?: number;
  variantId?: number;
  onResult: (error?: string) => void;
}) {
  const finish = useEffectEvent(onResult);
  useEffect(() => {
    const controller = new AbortController();
    void lookupMarketplaceArticle("flowwow", candidate, productId, variantId, controller.signal)
      .then(({ card }) => {
        if (!controller.signal.aborted)
          finish(card ? "Этот артикул занят. Сгенерируйте другой." : undefined);
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted)
          finish(error.message || "Не удалось проверить артикул Flowwow.");
      });
    return () => controller.abort();
  }, [candidate, productId, variantId]);
  return null;
}
