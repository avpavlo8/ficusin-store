import { useEffect, useEffectEvent } from "react";
import { lookupMarketplaceArticle } from "./lookupMarketplaceArticle";

export function FlowwowArticleLookup({
  candidate,
  productId,
  variantId,
  onResult,
  onWait,
}: {
  candidate: string;
  productId?: number;
  variantId?: number;
  onWait: (seconds: number) => void;
  onResult: (error?: string, retryable?: boolean) => void;
}) {
  const wait = useEffectEvent(onWait);
  const finish = useEffectEvent(onResult);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function check(retried: boolean) {
      try {
        const { card } = await lookupMarketplaceArticle(
          "flowwow",
          candidate,
          productId,
          variantId,
          controller.signal,
        );
        if (!controller.signal.aborted)
          finish(card ? "Этот артикул занят. Сгенерируйте другой." : undefined);
      } catch (error) {
        if (controller.signal.aborted) return;
        const failure = error as Error & { status?: number; retryAfter?: string };
        if (failure.status === 429) {
          const seconds = Number(failure.retryAfter ?? 30);
          const delay = Number.isFinite(seconds) ? Math.max(1, seconds) : 30;
          if (!retried && delay <= 120) {
            wait(delay);
            timer = setTimeout(() => void check(true), delay * 1000);
            return;
          }
          finish(
            `Flowwow ограничил частоту запросов. Повторите проверку через ${delay} сек.`,
            true,
          );
        } else {
          finish(failure.message || "Не удалось проверить артикул Flowwow.", true);
        }
      }
    }
    void check(false);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [candidate, productId, variantId]);
  return null;
}
