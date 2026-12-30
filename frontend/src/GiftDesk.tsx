import { useEffect, useState } from "react";
import { api } from "./adminShared";
import { giftWidget } from "./lib/giftShop";
import { formatMoney } from "./lib/money";

export type GiftSale = { number: string; time: string; amount: number; receipt: string };
type Feed = { items: Payment[]; issues?: GiftSale[]; links?: Record<string, string> };
type Payment = {
  receipt: string;
  time: string;
  paymentOrder: string;
  amount: number;
  mixed?: boolean;
};
type Archive = { day: string; items: GiftSale[]; links: Record<string, string> };

function GiftArchive() {
  const [day, choose] = useState("");
  const [sales, show] = useState<Archive>();
  const [loading, wait] = useState(false);
  const [failed, fail] = useState(false);
  async function load() {
    if (!day || loading) return;
    wait(true);
    fail(false);
    show(undefined);
    try {
      const result = await api<Archive>("/api/v1/admin/gifts/sales?day=" + encodeURIComponent(day));
      if (result.day !== day || !Array.isArray(result.items) || !result.links) fail(true);
      else show(result);
    } catch {
      fail(true);
    } finally {
      wait(false);
    }
  }
  return (
    <details>
      <summary>Продажи СБИС за другую дату</summary>
      <div className="gift-stack">
        <div className="gift-tools">
          <label>
            Дата продажи по Москве
            <input
              type="date"
              min="2000-01-01"
              max={new Date().toLocaleDateString("sv-SE", { timeZone: "Europe/Moscow" })}
              disabled={loading}
              value={day}
              onChange={(e) => {
                choose(e.target.value);
                show(undefined);
                fail(false);
              }}
            />
          </label>
          <button type="button" disabled={!day || loading} onClick={load}>
            {loading ? "Запрашиваем…" : "Показать продажи"}
          </button>
        </div>
        {failed && (
          <small role="alert">
            Не удалось загрузить продажи. Проверьте дату и повторите запрос.
          </small>
        )}
        {sales && (
          <>
            <small>
              Данные по чекам за {sales.day.split("-").reverse().join(".")}. В выборке до 500 продаж
              за день. Текущий остаток и возвраты смотрите в{" "}
              <a
                href="https://ret.saby.ru/page/composite-sale-page"
                target="_blank"
                rel="noopener noreferrer"
              >
                реестре СБИС ↗
              </a>
              .
            </small>
            {!sales.items.length && <small>Подходящих чеков за эту дату не найдено.</small>}
            {sales.items.map((sale) => {
              const linked = sales.links[sale.receipt];
              return (
                <div key={sale.receipt} className="gift-row">
                  <b>
                    № {sale.number} · {sale.time} · номинал {formatMoney(sale.amount / 100)}
                  </b>
                  <span>ФД {sale.receipt.split("/")[1]}</span>
                  <small>
                    {!linked
                      ? "Отдельного бланка на сайте нет"
                      : linked === sale.number
                        ? "Бланк уже создан"
                        : "Расхождение с № " + linked}
                  </small>
                </div>
              );
            })}
          </>
        )}
      </div>
    </details>
  );
}

export function GiftReceipts({
  held,
  number,
  onSpend,
  onIssue,
}: {
  held?: number;
  number?: string;
  onIssue?: (sale: GiftSale) => void;
  onSpend?: (receipt: string) => void;
}) {
  const [feed, setFeed] = useState<Feed>(),
    [selected, pick] = useState<Payment>(),
    [refresh, update] = useState(0),
    [error, fail] = useState(false);
  useEffect(() => {
    let active = true;
    const timer = setTimeout(() => {
      void api<Feed>("/api/v1/admin/gifts/payments")
        .then((data) => {
          if (active) {
            if (Array.isArray(data.items)) setFeed(data);
            else fail(true);
          }
        })
        .catch(() => {
          if (active) fail(true);
        });
    }, 250);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [refresh]);
  const rows = feed?.items;
  const matches = rows?.filter((r) => !held || r.amount === held);
  return (
    <div className="gift-stack">
      <div className="gift-tools">
        <strong>{held ? "Чеки на сумму резерва" : "Чеки без привязки"} · сегодня</strong>
        <button
          onClick={() => {
            setFeed(undefined);
            pick(undefined);
            fail(false);
            update(refresh + 1);
          }}
          disabled={!rows && !error}
        >
          {rows || error ? "Обновить чеки СБИС" : "Ищем чеки…"}
        </button>
      </div>
      {onIssue && feed?.issues && feed.links && (
        <div className="gift-stack">
          <strong>Продано в СБИС сегодня · {feed.issues.length}</strong>
          {!!feed.issues.length && (
            <small>
              В чеке указан номинал. Текущий остаток проверьте в{" "}
              <a
                href="https://ret.saby.ru/page/composite-sale-page"
                target="_blank"
                rel="noopener noreferrer"
              >
                реестре СБИС ↗
              </a>
              . Если были списания или возвраты, не создавайте бланк на полный номинал.
            </small>
          )}
          {feed.issues.map((sale) => {
            const linked = feed.links?.[sale.receipt];
            return (
              <button
                className="gift-row"
                key={sale.receipt}
                disabled={!!linked}
                onClick={() => onIssue(sale)}
              >
                <b>
                  № {sale.number} · {sale.time} · номинал {formatMoney(sale.amount / 100)}
                </b>
                <span>
                  {linked
                    ? linked === sale.number
                      ? "Бланк уже создан"
                      : "Расхождение с № " + linked
                    : "Оформить по чеку СБИС"}
                </span>
              </button>
            );
          })}
        </div>
      )}
      {onIssue && <GiftArchive />}
      {error && <small>Список временно недоступен. Проверьте чек в СБИС.</small>}
      {matches?.length === 0 && (
        <small>
          {held
            ? "Чек ещё не найден. После оплаты обновите список или внесите чек вручную."
            : "Нет несверенных чеков в загруженных продажах."}
        </small>
      )}
      {!!matches?.length && (
        <p>
          {held
            ? "Сверьте номер продажи в истории сертификата СБИС. В чеке видна общая сумма по всем сертификатам."
            : "Проверьте эти продажи в СБИС. Не списывайте повторно. Для сверки найдите сертификат по номеру или QR."}
        </p>
      )}
      {matches?.map((r) => {
        const label =
          "Продажа № " +
          r.paymentOrder +
          " · " +
          r.time +
          " · " +
          formatMoney(r.amount / 100) +
          (r.mixed ? " с доплатой" : "") +
          " · ФД " +
          r.receipt.split("/")[1];
        return held ? (
          <button
            className="gift-row"
            key={r.receipt}
            onClick={() => pick(r)}
            aria-pressed={selected === r}
          >
            {label}
          </button>
        ) : (
          <small key={r.receipt}>{label}</small>
        );
      })}
      {selected && onSpend && (
        <>
          <strong>
            № {number} · продажа № {selected.paymentOrder} · {selected.receipt}
          </strong>
          <button onClick={() => onSpend(selected.receipt)}>
            Сверил в СБИС · учесть {formatMoney(selected.amount / 100)} на сайте
          </button>
        </>
      )}
    </div>
  );
}
export function GiftWidgetSettings() {
  const [enabled, setEnabled] = useState<boolean>(),
    [pending, wait] = useState(false),
    [error, fail] = useState(false);
  useEffect(() => {
    void api<{ enabled: boolean }>("/api/v1/gifts/widget")
      .then((r) => setEnabled(r.enabled))
      .catch(() => fail(true));
  }, []);
  async function change() {
    if (enabled === undefined || pending) return;
    if (
      !window.confirm(
        enabled
          ? "Скрыть оплату через СБИС со страницы сертификатов?"
          : "Проверили товар и возможность оплаты в СБИС? Покупатели увидят ссылку на виджет.",
      )
    )
      return;
    wait(true);
    fail(false);
    try {
      const r = await api<{ enabled: boolean }>("/api/v1/admin/gifts/widget", {
        method: "PUT",
        body: JSON.stringify({ enabled: !enabled }),
      });
      setEnabled(r.enabled);
    } catch {
      fail(true);
    } finally {
      wait(false);
    }
  }
  return (
    <details>
      <summary>Онлайн-продажа через СБИС</summary>
      <div className="gift-stack">
        <a href="/certificates" target="_blank" rel="noopener noreferrer">
          Страница сертификатов ↗
        </a>
        <a href={giftWidget} target="_blank" rel="noopener noreferrer">
          Проверить виджет СБИС ↗
        </a>
        <p>
          Покажите кнопку покупки, когда в виджете есть сертификат и настроена оплата. Именные
          заявки останутся в чате.
        </p>
        {error && <p role="alert">Проверьте настройку после обновления страницы.</p>}
        {enabled !== undefined && (
          <button disabled={pending} onClick={change}>
            {enabled ? "Скрыть виджет с сайта" : "Показать виджет на сайте"}
          </button>
        )}
      </div>
    </details>
  );
}
