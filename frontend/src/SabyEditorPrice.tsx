import { useEffect, useState } from "react";
import { api, money } from "./adminShared";

type PricePublication = {
  id: number;
  variantId: number;
  channel: string;
  targetId: string;
  priceMinor: number;
  expectedSitePriceMinor: number;
  status: string;
  message: string;
  fingerprint: string;
  canApprove: boolean;
  canRetry: boolean;
  blockReason: string;
};

function isSending(price: PricePublication) {
  return price.status === "queued" || price.status === "processing";
}

export function SabyEditorPrice({
  productId,
  variantId,
  code,
  sitePriceMinor,
}: {
  productId: number;
  variantId: number;
  code: string;
  sitePriceMinor: number;
}) {
  const [price, setPrice] = useState<PricePublication>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  const path = `/api/v1/admin/products/${productId}/editor-prices`;

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const { prices } = await api<{ prices: PricePublication[] }>(path, {
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        const current = prices.find(
          (item) =>
            item.variantId === variantId && item.channel === "saby" && item.targetId === code,
        );
        setPrice(current);
        if (
          current &&
          (isSending(current) || current.blockReason === "Дождитесь публикации карточки")
        )
          timer = setTimeout(read, 5000);
      } catch {
        if (!controller.signal.aborted) timer = setTimeout(read, 15000);
      }
    }
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [path, variantId, code, revision]);

  if (!price || price.expectedSitePriceMinor !== sitePriceMinor || price.status === "synced")
    return null;
  const canSend = price.canApprove || price.canRetry;
  const amount = money.format(price.priceMinor / 100);

  async function send(publication: PricePublication) {
    setPending(true);
    setError("");
    try {
      const operation = publication.canApprove ? "approve" : "retry";
      const updated = await api<PricePublication>(`${path}/${publication.id}/${operation}`, {
        method: "POST",
        body: JSON.stringify({ fingerprint: publication.fingerprint }),
      });
      setPrice(updated);
    } catch (caught) {
      setError((caught as Error).message);
    } finally {
      setPending(false);
      setRevision((value) => value + 1);
    }
  }

  return (
    <div>
      <p className="editor-secondary" role="status">
        {isSending(price)
          ? `Цена ${amount} отправляется в СБИС`
          : error || price.message || price.blockReason || `Цена для СБИС — ${amount}`}
      </p>
      {canSend && (
        <button
          type="button"
          className="admin-action"
          disabled={pending}
          onClick={() => void send(price)}
        >
          {price.canApprove ? `Отправить ${amount} в СБИС` : "Повторить обмен цены с СБИС"}
        </button>
      )}
    </div>
  );
}
