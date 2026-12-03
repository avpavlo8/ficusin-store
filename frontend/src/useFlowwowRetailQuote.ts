import { useEffect, useState } from "react";
import { api } from "./adminShared";
import { toKopecks } from "./lib/money";

export function useFlowwowRetailQuote(categoryId: string, sitePrice: string, creating: boolean) {
  const rubles = Number(sitePrice.replace(",", "."));
  const retailMinor = rubles > 0 && rubles <= 1e9 ? toKopecks(rubles) : 0;
  const query =
    categoryId && retailMinor
      ? new URLSearchParams({
          category: categoryId,
          retailMinor: String(retailMinor),
          ...(creating && { operation: "create" }),
        }).toString()
      : "";
  const [result, setResult] = useState<{ query: string; price: string; placeholder: string }>();

  useEffect(() => {
    if (!query) return;
    const controller = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        const { priceMinor } = await api<{ priceMinor: number }>(
          "/api/v1/admin/flowwow/price-quote?" + query,
          { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]) },
        );
        if (!controller.signal.aborted)
          setResult({
            query,
            price: priceMinor > 0 ? String(priceMinor / 100) : "",
            placeholder: "Нет тарифа",
          });
      } catch {
        if (!controller.signal.aborted)
          setResult({ query, price: "", placeholder: "Расчёт недоступен" });
      }
    }, 300);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [query]);

  if (query && result?.query === query) return result;
  return {
    price: "",
    placeholder: !categoryId
      ? "Нет подкатегории Flowwow"
      : !retailMinor
        ? "Укажите цену сайта"
        : "Рассчитываем…",
  };
}
