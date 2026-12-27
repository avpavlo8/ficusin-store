import { useEffect, useState } from "react";
type Quote = {
  feeKopecks: number;
  from: string;
  to: string;
  expires: string;
  due: string;
  signature: string;
};
export function useExpress(items: { id: string; quantity: number }[]) {
  const [enabled, enable] = useState(false);
  const [address, setAddress] = useState("");
  const [unit, setUnit] = useState("");
  const [minutes, setMinutes] = useState(40);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<{ key: string; quote: Quote } | null>(null);
  const key = JSON.stringify({
    address,
    minutes,
    items: items.map(({ id, quantity }) => ({ id, quantity })),
  });
  const quote = result?.key === key ? result.quote : null;
  useEffect(() => {
    fetch("/api/v1/delivery/yandex", { cache: "no-store" })
      .then((r) => r.json())
      .then((data) => enable(data.enabled === true))
      .catch(() => enable(false));
  }, []);
  useEffect(() => {
    if (!quote) return;
    const timer = setTimeout(
      () => {
        setResult(null);
        setError("Тариф истёк. Рассчитайте доставку ещё раз.");
      },
      Math.max(0, Date.parse(quote.expires) - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [quote]);
  async function calculate() {
    setBusy(true);
    setError("");
    setResult(null);
    try {
      const r = await fetch("/api/v1/delivery/yandex", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: key,
      });
      const data = await r.json();
      if (!r.ok || !data.signature) throw new Error(data.error || "Нет доступных машин");
      setResult({ key, quote: data });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Не удалось рассчитать стоимость");
    } finally {
      setBusy(false);
    }
  }
  return {
    enabled,
    address,
    setAddress,
    minutes,
    setMinutes,
    unit,
    setUnit,
    quote,
    error,
    busy,
    calculate,
  };
}
