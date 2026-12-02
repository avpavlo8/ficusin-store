import { useEffect, useRef, useState } from "react";
import { api } from "./adminShared";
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
  onResult: (card: RemoteMarketplaceCard | null) => void;
  onFailure: () => void;
}) {
  const title = { wb: "Wildberries", ozon: "Ozon", flowwow: "Flowwow" }[channel];
  const callbacks = useRef({ onResult, onFailure });
  callbacks.current = { onResult, onFailure };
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
        const path =
          productId && variantId && variantId > 0
            ? `/api/v1/admin/products/${productId}/marketplace-cards?variantId=${variantId}&`
            : "/api/v1/admin/catalog-editor/article?";
        const result = await api<{ found: boolean; card: RemoteMarketplaceCard | null }>(
          path + new URLSearchParams({ channel, article: article.trim() }),
          { signal: controller.signal },
        );
        if (!active) return;
        if (
          !(result.found === false && result.card === null) &&
          !(
            result.found === true &&
            result.card?.externalIds?.offerId === article.trim() &&
            result.card.externalIds.productId &&
            result.card.card?.channel?.category &&
            (channel === "flowwow" || result.card.card.marketplace)
          )
        ) {
          throw new Error("Площадка вернула неполную карточку. Повторите поиск.");
        }
        if (manual) {
          setManualReceipt(result.card ? identity : "");
          callbacks.current.onResult(result.card);
        } else {
          setLinkedReceipt({
            key: linkedKey,
            ...(!result.card && { error: "Связанная карточка Flowwow не найдена на площадке." }),
          });
        }
      } catch (e) {
        if (active) {
          if (manual) {
            setFailure((e as Error).message);
            callbacks.current.onFailure();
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
