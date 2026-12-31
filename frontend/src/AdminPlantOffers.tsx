import { useState } from "react";
import { api } from "./adminShared";

type Plan = {
  Changed: number;
  Token: string;
  Lines:
    | {
        Stock: number;
        Variant: number;
        Name: string;
        Target: string;
        Original: number;
        Current: number;
        Next: number;
        Cost: number;
        State: string;
        Active: boolean;
        Saved: number;
      }[]
    | null;
};
export function AdminPlantOffers() {
  const [Channel, channel] = useState("ozon"),
    [individual, setIndividual] = useState(false),
    [stock, setStock] = useState(false),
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
        if (
          !match ||
          Limits[match[1]] ||
          (!stock && percent === "0") ||
          (stock && Number(match[2]) < 21)
        )
          throw Error("Проверьте пороги. Для отмены очистите список.");
        Limits[match[1]] = Number(match[2]);
      }
      if (stock && !Object.keys(Limits).length) throw Error("Укажите остатки от 21 шт.");
      const result = await api<Plan>("/api/v1/admin/plant-offers", {
        method: "POST",
        body: JSON.stringify(
          stock
            ? { Channel, Stock: Limits, Percent: 0, Confirm }
            : { Channel, Percent: Number(percent), Limits, Confirm },
        ),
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
        скидки сохраняются. В массовом режиме 0 отменяет все подтверждённые скидки. Для точечного
        изменения выберите «Отдельные товары». Участие в акциях оформляется отдельно.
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
          <input
            type="checkbox"
            checked={individual}
            onChange={(e) => {
              reset();
              setIndividual(e.target.checked);
            }}
          />{" "}
          Отдельные товары
        </label>
        {individual ? (
          <IndividualOffers key={Channel} channel={Channel} />
        ) : (
          <>
            <label>
              <input
                type="checkbox"
                checked={stock}
                onChange={(e) => {
                  reset();
                  setStock(e.target.checked);
                  setLimits("");
                }}
              />{" "}
              По остатку на площадке
            </label>
            {stock ? (
              <p>
                Только перечисленные позиции. При 21–30 шт. наценка 60%, от 31 шт. — 50% от
                себестоимости после плановых расходов. Итоговое снижение может превысить 15%. Цена
                не повышается. Остаток вводится разово.
              </p>
            ) : (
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
            )}
            <p>
              <label>
                {stock
                  ? "Остатки от 21 шт., по одному на строку"
                  : "Пороги акций до 15% общей скидки, по одному на строку"}
                <textarea
                  style={{ display: "block", width: "100%" }}
                  placeholder={
                    stock
                      ? "Артикул Ozon или номер WB = остаток"
                      : "Артикул Ozon или номер WB = цена в рублях"
                  }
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
                          <td>
                            {l.Name}
                            {l.Stock > 0 ? " · " + l.Stock + " шт." : ""}
                          </td>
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
          </>
        )}
      </fieldset>
      <p role="status">{busy ? "Обработка…" : message}</p>
    </details>
  );
}

type Item = NonNullable<Plan["Lines"]>[number];
function IndividualOffers({ channel }: { channel: string }) {
  const [rows, setRows] = useState<Item[]>([]),
    [preview, setPreview] = useState<Plan>(),
    [query, setQuery] = useState(""),
    [selected, select] = useState<Record<number, string>>({}),
    [busy, setBusy] = useState(false),
    [message, notify] = useState("");
  const limit = channel === "wb" ? 1 : 5;
  const picked = rows.filter((l) => Object.hasOwn(selected, l.Variant));
  const visible = rows.filter((l) =>
    (l.Name + " " + l.Target).toLowerCase().includes(query.trim().toLowerCase()),
  );
  function edit(id: number, value?: string) {
    const next = { ...selected };
    if (value === undefined) delete next[id];
    else next[id] = value;
    select(next);
    setPreview(undefined);
    notify("");
  }
  async function run(action: "load" | "preview" | "save") {
    setBusy(true);
    notify("");
    setPreview(undefined);
    try {
      const Selected: Record<number, { Target: string; Rubles: number }> = {};
      if (action !== "load") {
        if (!picked.length || picked.length > limit)
          throw Error("Проверьте количество выбранных товаров");
        for (const l of picked) {
          const value = selected[l.Variant];
          if (!/^(0|[1-9]\d{0,8})$/.test(value))
            throw Error("Укажите целую цену в рублях или 0 для возврата к формуле");
          Selected[l.Variant] = { Target: l.Target, Rubles: Number(value) };
        }
      }
      const result = await api<Plan>("/api/v1/admin/plant-offers", {
        method: "POST",
        body: JSON.stringify({
          Channel: channel,
          Individual: true,
          Percent: 0,
          Selected,
          Confirm: action === "save" ? preview?.Token : "",
        }),
      });
      if (action === "load") {
        setRows(result.Lines ?? []);
        select({});
        setQuery("");
        notify("Загружено товаров — " + (result.Lines?.length ?? 0));
      } else if (action === "save") {
        setRows([]);
        select({});
        notify(
          "Сохранено для сверки с площадкой — " +
            result.Changed +
            ". Проверьте цены после обработки.",
        );
      } else setPreview(result);
    } catch (e) {
      notify(e instanceof Error ? e.message : "Не удалось проверить цены");
    } finally {
      setBusy(false);
    }
  }
  return (
    <fieldset disabled={busy} style={{ minWidth: 0 }}>
      <p>
        {" "}
        {channel === "wb"
          ? "Из-за интервала проверки WB меняйте по одному товару."
          : "Выберите до пяти товаров."}{" "}
        Укажите цену продавца в рублях или 0 для возврата к формуле. Скидка от формулы до 15%. Перед
        сохранением сверим цены с площадкой.
      </p>
      <button type="button" onClick={() => void run("load")}>
        Загрузить товары
      </button>
      <p role="status">{busy ? "Проверяем цены…" : message}</p>
      {!!rows.length && (
        <>
          <label>
            Найти по названию или артикулу{" "}
            <input type="search" value={query} onChange={(e) => setQuery(e.target.value)} />
          </label>
          <div style={{ overflow: "auto", maxHeight: 340 }}>
            <table>
              <thead>
                <tr>
                  {[
                    "Товар",
                    "Артикул",
                    "Формула, ₽",
                    "Последняя цена, ₽",
                    "Сохранённая скидка",
                    "Состояние",
                  ].map((x) => (
                    <th key={x}>{x}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {visible.map((l) => (
                  <tr key={l.Variant}>
                    <td>
                      <label>
                        <input
                          type="checkbox"
                          checked={Object.hasOwn(selected, l.Variant)}
                          disabled={!Object.hasOwn(selected, l.Variant) && picked.length >= limit}
                          onChange={(e) => edit(l.Variant, e.target.checked ? "" : undefined)}
                        />
                        {l.Name}
                      </label>
                    </td>
                    <td>{l.Target}</td>
                    <td>{l.Original / 100 || "—"}</td>
                    <td>{l.Current / 100 || "—"}</td>
                    <td>
                      {l.Saved && l.Original
                        ? ((1 - l.Saved / l.Original) * 100).toFixed(1) + "%"
                        : "—"}
                    </td>
                    <td>{l.State}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p>
            Выбрано — {picked.length} из {limit}
          </p>
          {picked.map((l) => (
            <p key={l.Variant}>
              <label>
                {l.Name} · {l.Target} · Цена, ₽{" "}
                <input
                  inputMode="numeric"
                  placeholder="0 для отмены"
                  value={selected[l.Variant]}
                  onChange={(e) => edit(l.Variant, e.target.value)}
                />
              </label>{" "}
              <button type="button" onClick={() => edit(l.Variant, "0")}>
                Вернуть по формуле
              </button>{" "}
              <button type="button" onClick={() => edit(l.Variant)}>
                Убрать
              </button>
            </p>
          ))}
          <button type="button" disabled={!picked.length} onClick={() => void run("preview")}>
            Проверить выбранные цены
          </button>
          {preview && (
            <>
              <h3>Изменения на {channel === "wb" ? "WB" : "Ozon"}</h3>
              {preview.Lines?.map((l) => (
                <p key={l.Variant}>
                  {l.Name} · {l.Target} · {l.Current / 100} ₽ → <strong>{l.Next / 100} ₽</strong> ·{" "}
                  {l.Next === l.Original
                    ? "по формуле"
                    : "скидка " + ((1 - l.Next / l.Original) * 100).toFixed(1) + "%"}
                </p>
              ))}
              {preview.Changed > 0 ? (
                <button type="button" className="primary" onClick={() => void run("save")}>
                  Подтвердить выбранные цены ({preview.Changed})
                </button>
              ) : (
                <p>Изменений нет</p>
              )}
            </>
          )}
        </>
      )}
    </fieldset>
  );
}
