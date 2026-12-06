import { useEffect, useEffectEvent, useState } from "react";
import { lookupMarketplaceArticle } from "./lookupMarketplaceArticle";
import type { RemoteMarketplaceCard } from "./marketplaceAutofill";

export type ArticleCheck = "pending" | "failed" | "found" | "absent";
export function MarketplaceSellerArticle({
  channel,
  article,
  check,
  productId,
  variantId,
  onInput,
  onResult,
  onFailure,
  onLinkedRead,
  verifiedArticle,
  readLinkedArticle,
  existingOnly = false,
  readOnly = false,
}: {
  channel: "wb" | "ozon" | "flowwow";
  article: string;
  check?: ArticleCheck;
  productId?: number;
  variantId?: number;
  verifiedArticle?: string;
  readLinkedArticle?: string;
  existingOnly?: boolean;
  readOnly?: boolean;
  onInput: (article: string) => void;
  onResult: (card: RemoteMarketplaceCard | null, previousId?: string) => void;
  onFailure: () => void;
  onLinkedRead?: (card: RemoteMarketplaceCard | null) => void;
}) {
  const title = { wb: "Wildberries", ozon: "Ozon", flowwow: "Flowwow" }[channel];
  const reportResult = useEffectEvent(onResult);
  const reportFailure = useEffectEvent(onFailure);
  const reportLinked = useEffectEvent((card: RemoteMarketplaceCard | null) => onLinkedRead?.(card));
  const [failure, setFailure] = useState("");
  const [manualReceipt, setManualReceipt] = useState("");
  const [linkedReceipt, setLinkedReceipt] = useState<{ key: string; error?: string }>();
  const [readRevision, setReadRevision] = useState(0);
  const identity = JSON.stringify([productId, variantId, channel, article.trim()]);
  const linkedKey = JSON.stringify([identity, readLinkedArticle, readRevision]);
  useEffect(() => {
    const manual = check === "pending";
    const readLinked = !check && readLinkedArticle === article.trim() && !!readLinkedArticle;
    if ((!manual && !readLinked) || !article.trim()) return;
    let active = true;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const { card, staleLinks } = await lookupMarketplaceArticle(
          channel,
          article.trim(),
          productId,
          variantId,
          controller.signal,
        );
        if (!active) return;
        if (manual) {
          setManualReceipt(card ? identity : "");
          const stale = staleLinks?.wb;
          reportResult(
            card,
            channel === "wb" &&
              stale?.article === article.trim() &&
              stale.status === (card ? "replaced" : "missing")
              ? stale.previousId
              : undefined,
          );
        } else {
          reportLinked(card);
          setLinkedReceipt({
            key: linkedKey,
            ...(!card && { error: "Связанная карточка Flowwow не найдена на площадке." }),
          });
        }
      } catch (e) {
        if (active) {
          if (manual) {
            setFailure((e as Error).message);
            reportFailure();
          } else setLinkedReceipt({ key: linkedKey, error: (e as Error).message });
        }
      }
    }, 350);
    return () => {
      active = false;
      clearTimeout(timer);
      controller.abort();
    };
  }, [article, channel, check, productId, variantId, identity, linkedKey, readLinkedArticle]);
  return (
    <div className="editor-existing-card">
      <label>
        Артикул
        <span className="editor-article-control">
          <input
            aria-label={`Артикул ${title}`}
            value={article}
            readOnly={readOnly}
            onChange={(e) => {
              setManualReceipt("");
              setLinkedReceipt(undefined);
              onInput(e.target.value);
            }}
          />
          {article.trim() &&
            ((check === "found" && manualReceipt === identity) ||
              ((!check || check === "found") && verifiedArticle === article.trim()) ||
              (!check && linkedReceipt?.key === linkedKey && !linkedReceipt.error)) && (
              <span
                className="editor-article-linked"
                role="status"
                aria-label={`Карточка ${title} найдена`}
              >
                ✓
              </span>
            )}
          {check === "absent" && (
            <span className="editor-article-new" role="status">
              {existingOnly ? "Не найден" : "Новая"}
            </span>
          )}
        </span>
      </label>
      {!check && linkedReceipt?.key === linkedKey && linkedReceipt.error && (
        <p role="alert">
          {linkedReceipt.error}{" "}
          <button
            type="button"
            className="admin-action"
            onClick={() => setReadRevision((n) => n + 1)}
          >
            Повторить проверку
          </button>
        </p>
      )}
      {check === "pending" && <p role="status">Проверяем артикул…</p>}
      {check === "failed" && (
        <p role="alert">
          {failure || "Не удалось проверить артикул."}{" "}
          <button type="button" className="admin-action" onClick={() => onInput(article)}>
            Повторить поиск
          </button>
        </p>
      )}
    </div>
  );
}
