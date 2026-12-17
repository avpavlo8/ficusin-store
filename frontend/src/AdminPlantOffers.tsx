import { useState } from "react";
import { api } from "./adminShared";

type Plan = {
  Changed: number;
  Token: string;
  Lines:
    | {
        Variant: number;
        Name: string;
        Target: string;
        Original: number;
        Current: number;
        Next: number;
        Cost: number;
        State: string;
        Active: boolean;
      }[]
    | null;
};
export function AdminPlantOffers() {
  const [Channel, channel] = useState("ozon"),
    [percent, setPercent] = useState("10"),
    [limits, setLimits] = useState(""),
    [plan, setPlan] = useState<Plan>(),
    [busy, setBusy] = useState(false),
    [message, notify] = useState("");
  const lines = plan?.Lines ?? [];
  function reset() {
    setPlan(undefined);
    notify("");
  }
  async function run(Confirm = "") {
    setBusy(true);
    reset();
    try {
      if (!/^([0-9]|1[0-5])$/.test(percent)) throw Error("Укажите целое число от 0 до 15");
      const Limits: Record<string, number> = Object.create(null);
      for (const line of limits
        .split("\n")
        .map((x) => x.trim())
        .filter(Boolean)) {
        const match = /^(.+?)\s*=\s*([1-9]\d*)$/.exec(line);
        if (!match || Limits[match[1]] || percent === "0")
          throw Error("Проверьте пороги. Для отмены очистите список.");
        Limits[match[1]] = Number(match[2]);
      }
      const result = await api<Plan>("/api/v1/admin/plant-offers", {
        method: "POST",
        body: JSON.stringify({ Channel, Percent: Number(percent), Limits, Confirm }),
      });
      if (Confirm)
        notify(
          "Сохранено для сверки с площадкой — " +
            result.Changed +
            ". Проверьте цены после обработки.",
        );
      else setPlan(result);
    } catch (e) {
      notify(e instanceof Error ? e.message : "Не удалось рассчитать цены");
    } finally {
      setBusy(false);
    }
  }
  return (
    <details>
      <summary>Скидки на растения для Ozon и WB</summary>
      <p>
        Для владельца. Скидка от формулы действует до смены исходной цены или привязки карточки.
        Учитываются размеры с автоценой и свежей сверкой, включая товары без остатка. Более глубокие
        скидки сохраняются. Введите 0 для отмены подтверждённых скидок. Участие в акциях оформляется
        отдельно.
      </p>
      <fieldset disabled={busy} style={{ minWidth: 0 }}>
        <label>
          Площадка{" "}
          <select
            value={Channel}
            onChange={(e) => {
              reset();
              channel(e.target.value);
              setLimits("");
            }}
          >
            <option value="ozon">Ozon</option>
            <option value="wb">WB</option>
          </select>
        </label>{" "}
        <label>
          Скидка, %{" "}
          <input
            style={{ width: 60 }}
            value={percent}
            inputMode="numeric"
            onChange={(e) => {
              reset();
              setPercent(e.target.value);
            }}
          />
        </label>
        <p>
          <label>
            Пороги акций до 15% общей скидки, по одному на строку
            <textarea
              style={{ display: "block", width: "100%" }}
              placeholder="Артикул Ozon или номер WB = цена в рублях"
              value={limits}
              onChange={(e) => {
                reset();
                setLimits(e.target.value);
              }}
            />
          </label>
        </p>
        <button type="button" onClick={() => void run()}>
          Рассчитать скидки
        </button>
        {plan && (
          <>
            <p>
              Всего {lines.length} · Изменится {plan.Changed} · Сохранено скидок{" "}
              {lines.filter((l) => l.Active).length} · Пропущено{" "}
              {lines.filter((l) => !l.Next).length} · Без закупочной цены{" "}
              {lines.filter((l) => !l.Cost).length}
            </p>
            <div style={{ overflow: "auto", maxHeight: 340 }}>
              <table>
                <thead>
                  <tr>
                    {[
                      "Растение",
                      "Код",
                      "База, ₽",
                      "Сейчас, ₽",
                      "Будет, ₽",
                      "Закупка, ₽",
                      "Сверка",
                    ].map((t) => (
                      <th key={t}>{t}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {lines.map((l) => (
                    <tr key={l.Variant}>
                      <td>{l.Name}</td>
                      <td>{l.Target}</td>
                      <td>{l.Original / 100}</td>
                      <td>{l.Current / 100 || "—"}</td>
                      <td>{l.Next / 100 || "—"}</td>
                      <td>{l.Cost || "—"}</td>
                      <td>{l.State}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {plan.Changed > 0 && (
              <button type="button" className="primary" onClick={() => void run(plan.Token)}>
                Подтвердить изменение {plan.Changed} цен на {Channel === "wb" ? "WB" : "Ozon"}
              </button>
            )}
          </>
        )}
      </fieldset>
      <p role="status">{busy ? "Обработка…" : message}</p>
    </details>
  );
}
