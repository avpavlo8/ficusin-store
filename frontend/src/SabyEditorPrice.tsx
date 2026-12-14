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
  executionMode: string;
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

  if (!price || price.targetId !== code || price.expectedSitePriceMinor !== sitePriceMinor)
    return null;
  const amount = money.format(price.priceMinor / 100);

  async function retry(publication: PricePublication) {
    setPending(true);
    setError("");
    try {
      const updated = await api<PricePublication>(`${path}/${publication.id}/retry`, {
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

  let statusMessage = price.message || price.blockReason || `Цена для СБИС — ${amount}`;
  if (price.status === "synced") {
    statusMessage =
      price.executionMode === "mock"
        ? `Цена ${amount} подтверждена в тестовом обмене с СБИС`
        : `СБИС подтвердил цену ${amount}`;
  } else if (price.blockReason) {
    statusMessage = `Цена ${amount}. ${price.blockReason}`;
  } else if (isSending(price)) {
    statusMessage = price.message
      ? `Цена ${amount}. ${price.message}`
      : `Цена ${amount} отправляется в СБИС`;
  } else if (price.status === "draft" && price.canApprove) {
    statusMessage = `Цена ${amount} будет отправлена в СБИС при сохранении карточки`;
  }

  return (
    <div>
      <p className="editor-secondary" role="status">
        {statusMessage}
      </p>
      {error && <p role="alert">{error}</p>}
      {price.canRetry && (
        <button
          type="button"
          className="admin-action"
          disabled={pending}
          onClick={() => void retry(price)}
        >
          {price.status === "needs_attention"
            ? "Проверить цену в СБИС"
            : "Повторить обмен цены с СБИС"}
        </button>
      )}
    </div>
  );
}

// A stopped verification can only read the existing approved command.
export function MarketplacePriceReadback({
  productId,
  variantId,
  channel,
  target,
}: {
  productId: number;
  variantId: number;
  channel: string;
  target: string;
}) {
  const [message, setMessage] = useState("");
  const [pending, setPending] = useState(false);
  const path = `/api/v1/admin/products/${productId}/editor-prices`;
  async function verify() {
    setPending(true);
    setMessage("");
    try {
      const { prices } = await api<{ prices: PricePublication[] }>(path);
      const current = prices.find(
        (p) =>
          p.variantId === variantId &&
          p.channel === channel &&
          p.targetId === target &&
          p.executionMode === "live" &&
          p.status === "needs_attention" &&
          p.canRetry,
      );
      if (!current) {
        setMessage("Состояние цены изменилось. Откройте карточку заново.");
        return;
      }
      const updated = await api<PricePublication>(`${path}/${current.id}/retry`, {
        method: "POST",
        body: JSON.stringify({ fingerprint: current.fingerprint }),
      });
      setMessage(
        isSending(updated) ? "Запрошена проверка цены без повторной отправки." : updated.message,
      );
    } catch (error) {
      setMessage((error as Error).message);
    } finally {
      setPending(false);
    }
  }
  return (
    <span>
      {message ? (
        <span role="status">{message}</span>
      ) : (
        <button
          type="button"
          className="admin-action"
          disabled={pending}
          onClick={() => void verify()}
        >
          Проверить цену без отправки
        </button>
      )}
    </span>
  );
}
