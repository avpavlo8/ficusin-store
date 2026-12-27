import { useState } from "react";
import { api, money } from "./adminShared";
type State = {
  claim: string;
  status: string;
  version: number;
  feeKopecks: number;
  paidFee: number;
  due: string;
};
const labels: Record<string, string> = {
  new: "Курьер ещё не вызван",
  estimating: "Яндекс рассчитывает стоимость",
  ready_for_approval: "Ожидает подтверждения",
  accepted: "Вызов подтверждён",
  performer_lookup: "Ищем курьера",
  performer_found: "Курьер найден",
  pickup_arrived: "Курьер у магазина",
  pickuped: "Заказ у курьера",
  delivery_arrived: "Курьер у получателя",
  delivered: "Доставлено",
  delivered_finish: "Завершено",
  checking: "Проверьте вызов в Яндексе",
  failed: "Не удалось оформить доставку",
  estimating_failed: "Расчёт недоступен",
};
export function AdminExpress({ id, ready }: { id: number; ready: boolean }) {
  const [state, set] = useState<State | null>(null);
  const [busy, wait] = useState(false);
  const [error, fail] = useState("");
  async function run(action: string) {
    wait(true);
    fail("");
    try {
      set(
        await api<State>(`/api/v1/admin/orders/${id}/yandex`, {
          method: "POST",
          body: JSON.stringify({
            action,
            claim: state?.claim,
            version: state?.version,
            feeKopecks: state?.feeKopecks,
          }),
        }),
      );
    } catch (e) {
      set(null);
      fail(e instanceof Error ? e.message : "Проверьте заявку");
    } finally {
      wait(false);
    }
  }
  return (
    <div>
      <strong>Яндекс Доставка</strong>
      {state && (
        <p role="status">
          {labels[state.status] || state.status} · забор{" "}
          {new Date(state.due).toLocaleTimeString("ru-RU", {
            timeZone: "Europe/Moscow",
            hour: "2-digit",
            minute: "2-digit",
          })}
          <br />
          Доставка в заказе {money.format(state.paidFee / 100)}{" "}
          {state.claim && <>· № {state.claim}</>}
        </p>
      )}
      <button type="button" disabled={busy} onClick={() => void run("info")}>
        Обновить статус
      </button>
      {ready && state?.status === "new" && (
        <button type="button" disabled={busy} onClick={() => void run("prepare")}>
          Подготовить заявку без вызова
        </button>
      )}
      {ready && state?.status === "ready_for_approval" && state.feeKopecks > 0 && (
        <>
          {state.feeKopecks > state.paidFee && (
            <p role="alert">
              За счёт магазина дополнительно{" "}
              {money.format((state.feeKopecks - state.paidFee) / 100)}
            </p>
          )}
          <button type="button" disabled={busy} onClick={() => void run("accept")}>
            Вызвать курьера за {money.format(state.feeKopecks / 100)}
          </button>
        </>
      )}
      {error && <p role="alert">{error}</p>}
      <small>
        Вызов доступен после оплаты и сборки. Отменяйте вызов отдельно в кабинете Яндекса.
      </small>
    </div>
  );
}
