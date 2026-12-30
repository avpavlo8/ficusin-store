import { useState } from "react";
import { formatMoney, toKopecks } from "./lib/money";

export type GiftChoice = { code: string; pin: string; balance: number };
export default function GiftCheckout({
  gift,
  change,
  total,
}: {
  gift: GiftChoice;
  change: (v: GiftChoice) => void;
  total: number;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  async function check() {
    setBusy(true);
    setError("");
    try {
      const res = await fetch("/api/v1/gifts/check", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code: gift.code, pin: gift.pin }),
      });
      const data = await res.json();
      if (!res.ok || !data.balance) throw Error(data.error || "Проверьте сертификат");
      change({ ...gift, balance: data.balance });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Не удалось проверить сертификат");
    } finally {
      setBusy(false);
    }
  }
  const sum = toKopecks(total),
    use = Math.min(sum, gift.balance);
  return (
    <div className="gift-checkout">
      <p>
        При оформлении зарезервируем сумму. Для списания покажите сертификат на кассе при
        самовывозе. Кассир уточнит остаток перед списанием. Если у вас электронный сертификат без
        PIN, покажите его при получении заказа и выберите оплату в магазине. Доплата картой или
        наличными.
      </p>
      {gift.balance ? (
        <>
          <strong>В резерв при заказе · {formatMoney(use / 100)}</strong>
          <span>К доплате при выдаче · {formatMoney((sum - use) / 100)}</span>
          <span>Останется · {formatMoney((gift.balance - use) / 100)}</span>
          <button type="button" onClick={() => change({ code: "", pin: "", balance: 0 })}>
            Изменить сертификат
          </button>
        </>
      ) : (
        <>
          <label>
            Номер сертификата
            <input
              type="text"
              autoComplete="off"
              disabled={busy}
              maxLength={64}
              placeholder="Как на сертификате, например 001"
              value={gift.code}
              onChange={(e) => {
                setError("");
                change({ ...gift, code: e.target.value.replace(/\s/g, "").toUpperCase() });
              }}
            />
          </label>
          <label>
            PIN
            <input
              type="password"
              autoComplete="off"
              disabled={busy}
              maxLength={8}
              inputMode="numeric"
              placeholder="8 цифр"
              value={gift.pin}
              onChange={(e) => {
                setError("");
                change({ ...gift, pin: e.target.value.replace(/\D/g, "") });
              }}
            />
          </label>
          <button
            type="button"
            disabled={busy || !gift.code || gift.pin.length !== 8}
            onClick={check}
          >
            {busy ? "Проверяем…" : "Проверить и применить"}
          </button>
          {error && <span role="alert">{error}</span>}
        </>
      )}
    </div>
  );
}
