import { useEffect, useState } from "react";
import { api } from "./adminShared";
import "./styles/admin-promos.css";
type Promo = {
  code: string;
  percent: number;
  createdAt: string;
  issuer: string;
  orderNumber: string;
  revoked: boolean;
};
const path = "/api/v1/admin/promo-codes";
export default function AdminPromos() {
  const [rows, setRows] = useState<Promo[]>([]);
  const [busy, setBusy] = useState(true);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [issued, setIssued] = useState<string[]>([]);
  async function refresh() {
    const data = await api<{ codes: Promo[] }>(path);
    setRows(data.codes);
  }
  useEffect(() => {
    void refresh()
      .catch((e) => setError(e.message))
      .finally(() => setBusy(false));
  }, []);
  async function run(action?: () => Promise<void>) {
    setBusy(true);
    setMessage("");
    setError("");
    try {
      await action?.();
      await refresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Не удалось выполнить запрос");
    } finally {
      setBusy(false);
    }
  }
  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      setMessage("Скопировано");
    } catch {
      setMessage("Выделите код и скопируйте вручную");
    }
  }
  const visible = rows.filter((p) =>
    (p.code + " " + p.orderNumber).includes(query.trim().toUpperCase()),
  );
  const active = issued.filter((code) =>
    rows.some((p) => p.code === code && !p.revoked && !p.orderNumber),
  );
  return (
    <section className="admin-promos">
      <h2>Выпустить промокоды</h2>
      <p>
        В каждом коде 5 цифр. Один код на один заказ. Срок не ограничен. После оформления код
        сгорает даже при отмене заказа. С персональной скидкой не суммируется. На доставку и уценку
        не действует.
      </p>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const form = new FormData(e.currentTarget);
          const percent = Number(form.get("percent")),
            count = Number(form.get("count"));
          if (
            (percent > 20 || count > 1) &&
            !window.confirm(`Выпустить ${count} шт. со скидкой ${percent}%?`)
          )
            return;
          void run(async () => {
            const result = await api<{ codes: string[] }>(path, {
              method: "POST",
              body: JSON.stringify({ percent, count }),
            });
            setQuery("");
            setIssued(result.codes);
            setMessage(`Выпущено кодов — ${result.codes.length}`);
          });
        }}
      >
        <label>
          Скидка, %<input type="number" name="percent" min={1} max={90} defaultValue={5} required />
        </label>
        <label>
          Количество
          <input type="number" name="count" min={1} max={100} defaultValue={1} required />
        </label>
        <button disabled={busy}>Выпустить</button>
      </form>
      <div role="status">{message}</div>
      {error && <p role="alert">{error}</p>}
      {active.length > 1 && (
        <button onClick={() => copy(active.join("\n"))}>
          Скопировать новые коды ({active.length})
        </button>
      )}
      <h2>Промокоды</h2>
      <p>Все активные и последние 200 выпущенных кодов</p>
      <div>
        <input
          aria-label="Поиск по коду или заказу"
          placeholder="Код или номер заказа"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <button disabled={busy} onClick={() => run()}>
          Обновить
        </button>
      </div>
      {visible.map((p) => (
        <article key={p.code}>
          <div>
            <strong>
              {p.code} · {p.percent}%
            </strong>
            <small>
              {new Date(p.createdAt).toLocaleString("ru-RU")} · {p.issuer}
            </small>
          </div>
          {p.revoked ? (
            "Отозван"
          ) : p.orderNumber ? (
            `Заказ № ${p.orderNumber}`
          ) : (
            <>
              <span>Активен</span>
              <button onClick={() => copy(p.code)}>Копировать</button>
              <button
                disabled={busy}
                onClick={() => {
                  if (window.confirm(`Отозвать код ${p.code}?`))
                    void run(async () => {
                      await api(path + "/revoke", {
                        method: "POST",
                        body: JSON.stringify({ code: p.code }),
                      });
                    });
                }}
              >
                Отозвать
              </button>
            </>
          )}
        </article>
      ))}
      {!visible.length && !error && <p>{busy ? "Загружаем…" : "Нет промокодов"}</p>}
    </section>
  );
}
