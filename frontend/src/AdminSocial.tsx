import { useEffect, useState } from "react";
import { api } from "./adminShared";
import { formatMoney } from "./lib/money";
import "./styles/admin-social.css";

type Product = {
  sku: string;
  code: string;
  name: string;
  label: string;
  stock: number;
  minor: number;
  arrival: string | null;
};
type Brief = {
  id: number;
  revision: number;
  title: string;
  platform: string;
  publish_at: string;
  sku: string;
  brief: string;
  draft: string;
  status: string;
  product: Product | null;
};
type Plan = {
  products: Product[];
  plan: Brief[];
  service: null | { online: boolean; channels: Record<string, boolean>; seen: string };
  tasks: { id: string; title: string; date: string; platform: string; status: string }[];
};
const endpoint = "/api/v1/admin/social";
const labels: Record<string, string> = {
  draft: "Черновик",
  queued: "В очереди",
  sending: "Передаётся",
  sent: "Передано",
  review: "Сверить с рабочим чатом",
  new: "Новое",
  in_progress: "В работе",
  blocked: "Не удалось снять",
  materials_ready: "Материалы готовы",
  draft_ready: "Текст готов",
  awaiting_approval: "На согласовании",
  awaiting_revision: "На доработке",
  revising: "Правки",
  scheduled: "По расписанию",
  publishing: "Публикуется",
  publish_retry: "Повтор",
  publish_blocked: "Нужна проверка",
  published: "Опубликовано",
  cancelled: "Отменено",
};
const channels = ["Telegram", "VK", "MAX", "Instagram"];
const moscow = (date: string) => new Date(Date.parse(date) + 10800000).toISOString().slice(0, 16);
const when = (date: string) =>
  date && Number.isFinite(Date.parse(date))
    ? new Date(date).toLocaleString("ru-RU", {
        timeZone: "Europe/Moscow",
        day: "numeric",
        month: "short",
        year: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      })
    : "Без даты";
const details = (p: Product) =>
  [
    p.name,
    p.label,
    formatMoney(p.minor / 100),
    p.stock + " шт.",
    p.arrival && "Ожидается " + p.arrival,
  ]
    .filter(Boolean)
    .join(" · ");
export default function AdminSocial() {
  const [data, setData] = useState<Plan>();
  const [edit, setEdit] = useState<Brief | null>();
  const [sku, setSku] = useState("");
  const [query, setQuery] = useState("");
  const [incoming, setIncoming] = useState(false);
  const [date, setDate] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [draft, setDraft] = useState("");
  useEffect(() => {
    let active = true;
    void api<Plan>(endpoint)
      .then((d) => {
        if (active) setData(d);
      })
      .catch((e) => {
        if (active) setError(e.message);
      });
    return () => {
      active = false;
    };
  }, []);
  function open(row: Brief | null) {
    setEdit(row);
    setSku(row?.sku || "");
    setQuery("");
    setIncoming(false);
    setDraft(row?.draft || "");
    setNotice("");
    setError("");
  }
  async function run(body?: Record<string, unknown>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      if (body) {
        await api(endpoint, { method: "POST", body: JSON.stringify(body) });
        setEdit(undefined);
        setNotice(
          body.action === "queue"
            ? "Задание добавлено в очередь Telegram"
            : body.action === "cancel"
              ? "Задание отменено"
              : "Черновик сохранён",
        );
      }
      setData(await api<Plan>(endpoint));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Не удалось обновить план");
    } finally {
      setBusy(false);
    }
  }
  const product = data?.products.find((p) => p.sku === sku);
  const online = data?.service?.online;
  const rows = data?.plan.filter((r) => !date || moscow(r.publish_at).startsWith(date)) || [];
  return (
    <section className="social-plan">
      <header>
        <div>
          <h2>План публикаций</h2>
          <small>Время московское · согласование в Telegram</small>
        </div>
        <button disabled={busy} onClick={() => void run()}>
          Обновить
        </button>
        {edit === undefined && data && (
          <button className="primary" onClick={() => open(null)}>
            Новое задание
          </button>
        )}
      </header>
      {error && <p role="alert">{error}</p>}
      {notice && <p role="status">{notice}</p>}
      {!data && !error && <p>Загружаем…</p>}
      {data && (
        <>
          <aside>
            {online
              ? "Бот на связи. Настроены площадки — " +
                (channels.filter((c) => data.service?.channels[c.toLowerCase()]).join(", ") ||
                  "нет")
              : "Бот не на связи. Можно готовить и сохранять черновики."}
            {data.service && <small>Последний сигнал · {when(data.service.seen)}</small>}
          </aside>
          {edit !== undefined && (
            <form
              key={edit?.id || 0}
              onSubmit={(e) => {
                e.preventDefault();
                const f = new FormData(e.currentTarget);
                void run({
                  action: "save",
                  id: edit?.id,
                  revision: edit?.revision,
                  title: f.get("title"),
                  brief: f.get("brief"),
                  draft,
                  platform: f.get("platform"),
                  sku,
                  publishAt: f.get("time") + ":00+03:00",
                });
              }}
            >
              <fieldset disabled={busy}>
                <h3>{edit ? "Редактирование" : "Новое задание"}</h3>
                <label>
                  Тема
                  <input name="title" defaultValue={edit?.title} maxLength={150} required />
                </label>
                <div>
                  <label>
                    Площадка
                    <select name="platform" defaultValue={edit?.platform}>
                      {channels.map((c) => (
                        <option key={c}>{c}</option>
                      ))}
                    </select>
                  </label>
                  <label>
                    Публикация, МСК
                    <input
                      type="datetime-local"
                      name="time"
                      required
                      defaultValue={edit ? moscow(edit.publish_at) : undefined}
                    />
                  </label>
                </div>
                <div>
                  <label>
                    Поиск в каталоге
                    <input
                      type="search"
                      value={query}
                      placeholder="Название или артикул"
                      onChange={(e) => setQuery(e.target.value)}
                    />
                  </label>
                  <label>
                    <span>
                      <input
                        type="checkbox"
                        checked={incoming}
                        onChange={(e) => setIncoming(e.target.checked)}
                      />{" "}
                      С ожидаемой поставкой
                    </span>
                  </label>
                </div>
                <label>
                  Вариант товара
                  <select value={sku} onChange={(e) => setSku(e.target.value)}>
                    <option value="">Без товара</option>
                    {sku && !product && <option value={sku}>Товар снят с витрины</option>}
                    {data.products
                      .filter(
                        (p) =>
                          p.sku === sku ||
                          ((!incoming || p.arrival) &&
                            [p.name, p.label, p.sku, p.code]
                              .join(" ")
                              .toLowerCase()
                              .includes(query.trim().toLowerCase())),
                      )
                      .map((p) => (
                        <option key={p.sku} value={p.sku}>
                          {details(p)} · {p.sku}
                        </option>
                      ))}
                  </select>
                </label>
                {product && (
                  <div>
                    <a href={"/product/" + product.code} target="_blank" rel="noreferrer">
                      {details(product)}
                    </a>
                    <button
                      type="button"
                      onClick={() =>
                        setDraft(
                          [
                            draft,
                            product.name +
                              " " +
                              product.label +
                              " — " +
                              formatMoney(product.minor / 100),
                            "https://ficusin.ru/product/" + product.code,
                          ]
                            .filter(Boolean)
                            .join("\n"),
                        )
                      }
                    >
                      Добавить в текст
                    </button>
                  </div>
                )}
                <label>
                  Что снять и рассказать
                  <textarea
                    name="brief"
                    defaultValue={edit?.brief}
                    required
                    rows={3}
                    maxLength={2000}
                  />
                </label>
                <label>
                  Текст публикации · можно оставить для ИИ
                  <textarea
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    rows={5}
                    maxLength={4000}
                  />
                </label>
                <div>
                  <button className="primary" disabled={!!sku && !product}>
                    Сохранить черновик
                  </button>
                  <button type="button" onClick={() => setEdit(undefined)}>
                    Закрыть
                  </button>
                </div>
              </fieldset>
            </form>
          )}
          <header>
            <h3>Задания · {rows.length}</h3>
            <label>
              Дата{" "}
              <input
                aria-label="Дата плана"
                type="date"
                value={date}
                onChange={(e) => setDate(e.target.value)}
              />
            </label>
            {date && <button onClick={() => setDate("")}>Все даты</button>}
          </header>
          {!rows.length && <p>Заданий на выбранный период пока нет.</p>}
          {rows.map((r) => {
            const task = data.tasks.find((t) => t.id === "shop-" + r.id);
            const enabled = online && data.service?.channels[r.platform.toLowerCase()];
            return (
              <article key={r.id}>
                <small>
                  {when(r.publish_at)} · {r.platform}
                </small>
                <strong>{r.title}</strong>
                <span>{labels[task?.status || r.status] || r.status}</span>
                <details>
                  <summary>Задание и текст</summary>
                  <p>{r.brief}</p>
                  {r.product && <p>При сохранении · {details(r.product)}</p>}
                  <p>{r.draft}</p>
                </details>
                {edit === undefined && (
                  <div>
                    {r.status === "draft" && (
                      <>
                        <button disabled={busy} onClick={() => open(r)}>
                          Изменить
                        </button>
                        <button
                          disabled={busy || !enabled}
                          onClick={() => {
                            if (
                              confirm(
                                "Передать задание в рабочий чат Telegram? Публикация потребует отдельного одобрения.",
                              )
                            )
                              void run({ action: "queue", id: r.id, revision: r.revision });
                          }}
                        >
                          Передать в Telegram
                        </button>
                      </>
                    )}
                    {["draft", "queued"].includes(r.status) && (
                      <button
                        disabled={busy}
                        onClick={() => {
                          if (confirm("Отменить задание?"))
                            void run({ action: "cancel", id: r.id, revision: r.revision });
                        }}
                      >
                        Отменить
                      </button>
                    )}
                  </div>
                )}
              </article>
            );
          })}
          <details>
            <summary>История бота · {data.tasks.length}</summary>
            {data.tasks.map((t) => (
              <article key={t.id}>
                <small>
                  {when(t.date)} · {t.platform}
                </small>
                <strong>{t.title}</strong>
                {labels[t.status] || t.status}
              </article>
            ))}
          </details>
        </>
      )}
    </section>
  );
}
