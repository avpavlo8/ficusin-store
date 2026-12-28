import { useEffect, useState } from "react";
import { api, money } from "./adminShared";
type State = {
  tracking?: string;
  note: string;
  claim: string;
  status: string;
  version: number;
  feeKopecks: number;
  paidFee: number;
  due: string;
};
const labels: Record<string, string> = {
  queued: "Автовызов в очереди",
  scheduled: "Автовызов за 5 минут до отправки",
  retry: "Яндекс пока недоступен. Повторим расчёт в течение 3 минут",
  manual: "Нужна проверка сотрудника в Яндекс Доставке",
  over_limit: "Доплата больше 100 ₽. Автовызов остановлен",
  expired: "Время доставки прошло. Согласуйте новое время",
  performer_not_found: "Машина не найдена. Проверьте заявку в Яндексе",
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
  useEffect(() => {
    if (!ready || busy) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      try {
        const data = await api<State>(`/api/v1/admin/orders/${id}/yandex`, {
          method: "POST",
          body: JSON.stringify({ action: "info" }),
        });
        if (!active) return;
        set(data);
        fail("");
        if (
          ["manual", "over_limit", "expired"].includes(data.note) ||
          ["delivered", "delivered_finish"].includes(data.status)
        )
          return;
      } catch {
        if (active) fail("Не удалось обновить статус доставки");
      }
      if (active) timer = setTimeout(refresh, 15000);
    }
    void refresh();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [id, ready, busy]);
  const pending = state && ["queued", "scheduled", "retry", "estimating"].includes(state.note);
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
          {state.note && (
            <>
              {labels[state.note]}
              <br />
            </>
          )}
          {labels[state.status] || state.status} · план отправки{" "}
          {new Date(state.due).toLocaleTimeString("ru-RU", {
            timeZone: "Europe/Moscow",
            hour: "2-digit",
            minute: "2-digit",
          })}
          <br />
          Доставка в заказе {money.format(state.paidFee / 100)}{" "}
          {state.claim && <>· № {state.claim}</>}
          {state.tracking && (
            <>
              <br />
              <a href={state.tracking} target="_blank" rel="noreferrer">
                Отследить доставку
              </a>
            </>
          )}
        </p>
      )}
      <button type="button" disabled={busy} onClick={() => void run("info")}>
        Обновить статус
      </button>
      {ready && !pending && state?.note !== "expired" && state?.status === "new" && (
        <button type="button" disabled={busy} onClick={() => void run("prepare")}>
          Подготовить заявку без вызова
        </button>
      )}
      {ready && !pending && state?.status === "ready_for_approval" && state.feeKopecks > 0 && (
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
        При статусе «Готов» сайт вызовет автокурьера для оплаченного заказа. Доплата магазина до 100
        ₽ включительно. Если цена выше, подтвердите вызов вручную. Отмена вызова — в кабинете
        Яндекса.
      </small>
    </div>
  );
}
