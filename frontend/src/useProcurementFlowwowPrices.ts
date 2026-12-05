import { useEffect, useRef, useState } from "react";
import { api } from "./adminShared";

export const flowwowPriceLabels = {
  ready: "Готово к выгрузке",
  synced: "Цена совпадает",
  unlinked: "Нет связи",
  blocked: "Выгрузка недоступна",
  queued: "В очереди",
  processing: "Отправляется",
  failed: "Ошибка выгрузки",
  needs_attention: "Требует проверки",
};

export type FlowwowPrice = {
  variantId: number;
  name: string;
  currentMinor?: number;
  nextMinor?: number;
  status: keyof typeof flowwowPriceLabels;
  message?: string;
};

type Preview = { items: FlowwowPrice[]; fingerprint?: string };
type PublicationTarget = "ready" | "failed";

export function useProcurementFlowwowPrices(orderId: number, siteNotice?: object) {
  const path = `/api/v1/admin/procurement/orders/${orderId}/flowwow-prices`;
  const [preview, setPreview] = useState<Preview>();
  const [loadError, setLoadError] = useState("");
  const [sendError, setSendError] = useState("");
  const [loading, setLoading] = useState(true);
  const [sending, setSending] = useState<PublicationTarget>();
  const [revision, setRevision] = useState(0);
  const refresh = () => {
    setLoading(true);
    setRevision((value) => value + 1);
  };
  const activeRead = useRef<AbortController | null>(null);
  const activeSend = useRef<AbortController | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    activeRead.current = controller;
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      if (controller.signal.aborted) return;
      try {
        const result = await api<Preview>(path, { signal: controller.signal });
        if (controller.signal.aborted) return;
        if (!Array.isArray(result?.items))
          throw new Error("Не удалось загрузить список цен Flowwow.");
        setPreview(result);
        setLoadError("");
        if (result.items.some(({ status }) => status === "queued" || status === "processing")) {
          timer = setTimeout(read, 30_000);
        }
      } catch (error) {
        if (!controller.signal.aborted) setLoadError((error as Error).message);
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    }
    setLoading(true);
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [path, siteNotice, revision]);
  useEffect(() => () => activeSend.current?.abort(), [path]);

  const hasFailures = preview?.items.some(({ status }) => status === "failed") ?? false;
  const canRefresh = !loading && !sending;
  const canSubmit = canRefresh && !loadError && !!preview?.fingerprint;
  const canSend = canSubmit && preview.items.some(({ status }) => status === "ready");
  const canRetry = canSubmit && hasFailures;
  async function submit(target: PublicationTarget) {
    if (!(target === "ready" ? canSend : canRetry) || !preview?.fingerprint || activeSend.current)
      return;
    const controller = new AbortController();
    activeSend.current = controller;
    activeRead.current?.abort();
    setSending(target);
    setSendError("");
    try {
      const result = await api<Preview>(path, {
        method: "POST",
        body: JSON.stringify({
          fingerprint: preview.fingerprint,
          ...(target === "failed" ? { retryFailed: true } : {}),
        }),
        signal: controller.signal,
      });
      if (!controller.signal.aborted && Array.isArray(result?.items)) {
        setPreview({ items: result.items });
      }
    } catch (error) {
      if (!controller.signal.aborted) setSendError((error as Error).message);
    } finally {
      if (!controller.signal.aborted) {
        activeSend.current = null;
        setSending(undefined);
        refresh();
      }
    }
  }
  return {
    preview,
    publish: () => submit("ready"),
    retryFailed: () => submit("failed"),
    canSend,
    canRetry,
    canRefresh,
    hasFailures,
    checking: loading && !preview,
    sending,
    refresh,
    loadError,
    sendError,
  };
}
