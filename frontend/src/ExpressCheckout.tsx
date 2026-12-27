import { formatMoney } from "./lib/money";
import { CourierAddressField } from "./CourierAddressField";
import type { useExpress } from "./useExpress";
const clock = new Intl.DateTimeFormat("ru-RU", {
  hour: "2-digit",
  minute: "2-digit",
  timeZone: "Europe/Moscow",
});
export function ExpressCheckout({ express: e }: { express: ReturnType<typeof useExpress> }) {
  return (
    <div className="cdek-picker">
      <CourierAddressField
        name="expressAddress"
        city="Рязань"
        value={e.address}
        onChange={e.setAddress}
        error=""
      />
      <label>
        Квартира, подъезд, этаж
        <input
          value={e.unit}
          maxLength={90}
          autoComplete="address-line2"
          onChange={(ev) => e.setUnit(ev.target.value)}
        />
      </label>
      <label>
        Когда отправить из магазина
        <select value={e.minutes} onChange={(ev) => e.setMinutes(Number(ev.target.value))}>
          <option value={40}>Как можно скорее · 40 минут на сборку</option>
          {[60, 90, 120, 150, 180, 210].map((m) => (
            <option key={m} value={m}>
              Через {m} мин
            </option>
          ))}
        </select>
      </label>
      <small>
        Сегодня с 08:00 до 20:00. Для расчёта передадим Яндексу улицу и дом. Время получения
        ориентировочное.
      </small>
      <button
        type="button"
        className="primary-button"
        disabled={e.busy || !e.address.trim()}
        onClick={() => void e.calculate()}
      >
        {e.busy ? "Рассчитываем…" : e.quote ? "Обновить расчёт" : "Рассчитать доставку"}
      </button>
      {e.error && (
        <p role="alert" className="field-error">
          {e.error}
        </p>
      )}
      {e.quote && (
        <p role="status">
          <strong>Автокурьер до двери · {formatMoney(e.quote.feeKopecks / 100)}</strong>
          <br />
          Ожидаемое получение сегодня с {clock.format(new Date(e.quote.from))} до{" "}
          {clock.format(new Date(e.quote.to))}. Расчёт до {clock.format(new Date(e.quote.expires))}.
        </p>
      )}
    </div>
  );
}
