import { useEffect, useState } from "react";
import { api } from "./adminShared";
import { formatMoney, toKopecks } from "./lib/money";
import GiftArtwork from "./GiftArtwork";
import "./styles/gifts.css";
import { GiftReceipts, GiftWidgetSettings, type GiftSale as Sale } from "./GiftDesk";

const labels: Record<string, string> = {
  issue: "Выпуск",
  hold: "Резерв на сайте",
  claim: "Расчёт на кассе",
  release: "Резерв снят",
  cancel: "Заказ отменён",
  spend: "Списание",
  restore: "Возврат на сертификат",
  refund: "Возврат остатка",
  block: "Блокировка",
  unblock: "Разблокировка",
  repin: "Замена PIN",
};
type EventRow = {
  previous?: string;
  kind: string;
  amount: number;
  order: string;
  actor: string;
  receipt: string;
  at: string;
};
type Card = {
  code: string;
  pin?: string;
  saby: string;
  face: number;
  balance: number;
  held: number;
  claimed: boolean;
  mine: boolean;
  order: string;
  version: number;
  blocked: boolean;
  recipient: string;
  sender: string;
  greeting: string;
  events: EventRow[];
};

type Sales = {
  payments?: (Sale & { paymentOrder: string })[];
  items: Sale[];
  links: Record<string, string>;
};
const path = "/api/v1/admin/gifts";
const rub = (v: number) => formatMoney(v / 100);
const cents = (s: string) =>
  /^\d{1,7}([.,]\d{1,2})?$/.test(s) ? toKopecks(Number(s.replace(",", "."))) : 0;
const status = (c: Card) =>
  c.claimed
    ? "На кассе"
    : c.held
      ? "В резерве"
      : !c.balance
        ? c.blocked
          ? "Исчерпан · Заблокирован"
          : "Исчерпан"
        : c.blocked
          ? "Заблокирован"
          : "Активен";
export default function AdminGifts({ role }: { role: string }) {
  const owner = role === "owner";
  const [items, setItems] = useState<Card[]>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [query, setQuery] = useState(new URLSearchParams(location.search).get("giftOrder") || "");
  const [selected, select] = useState<Card>(),
    [issue, setIssue] = useState(false);
  const [amount, setAmount] = useState(""),
    [receipt, setReceipt] = useState(""),
    [pin, setPin] = useState(""),
    [saby, setSaby] = useState("");
  const [recipient, setRecipient] = useState(""),
    [sender, setSender] = useState(""),
    [greeting, setGreeting] = useState("");
  const [restore, setRestore] = useState("");
  const [sales, setSales] = useState<Sales>();
  const [fromSaby, setFromSaby] = useState(false);
  const [matched, setMatched] = useState("");
  const [verified, setVerified] = useState(false);
  const [ack, setAck] = useState(false);
  const list = async (q: string) => api<{ items: Card[] }>(path + "?q=" + encodeURIComponent(q));
  useEffect(() => {
    let active = true;
    list(new URLSearchParams(location.search).get("giftOrder") || "")
      .then((r) => {
        if (active) setItems(r.items);
      })
      .catch((e) => {
        if (active) setError(e.message);
      });
    return () => {
      active = false;
    };
  }, []);
  function fromSale(sale: Sale) {
    setAmount(String(sale.amount / 100));
    setSaby(sale.number);
    setReceipt(sale.receipt);
    setAck(false);
    setSales(undefined);
    setError("");
    setFromSaby(true);
    setIssue(true);
  }
  function reset() {
    setFromSaby(false);
    setError("");
    select(undefined);
    setIssue(false);
    setSales(undefined);
    setAmount("");
    setReceipt("");
    setPin("");
    setSaby("");
    setRecipient("");
    setSender("");
    setGreeting("");
    setRestore("");
    setMatched("");
    setVerified(false);
    setAck(false);
  }
  async function run(
    kind: string,
    g = selected,
    settlement?: { sale: Sale; payment: Sale },
    selectedReceipt?: string,
  ) {
    if (busy) return;
    if (
      ["release", "repin", "block", "unblock", "restore", "refund", "spend", "issue"].includes(
        kind,
      ) &&
      !window.confirm(
        kind === "release"
          ? "Точно не было списания в Saby? Резерв будет снят."
          : kind === "repin"
            ? "Старый PIN перестанет действовать. Передайте новый файл владельцу."
            : kind === "issue"
              ? "Продажа уже проведена в Saby на " + rub(cents(amount)) + "?"
              : kind === "spend"
                ? "Подтвердить списание " + rub(g!.held) + " по чеку " + receipt + "?"
                : labels[kind] + " — подтвердить операцию?",
      )
    )
      return;
    setBusy(true);
    setError("");
    try {
      if (kind === "sales") {
        setSales(undefined);
        setSales(await api<Sales>(path + "/sales"));
        return;
      }
      if (kind === "search" || kind === "list") {
        const result = await list(query.trim());
        setItems(result.items);
        if (
          kind === "search" &&
          result.items.length === 1 &&
          [result.items[0].code, result.items[0].saby].includes(query.trim().toUpperCase())
        ) {
          select(
            await api<Card>(path, {
              method: "POST",
              body: JSON.stringify({ kind: "view", code: result.items[0].code }),
            }),
          );
        }
        return;
      }
      const result = await api<Card>(path, {
        method: "POST",
        body: JSON.stringify({
          kind: kind === "issue" && fromSaby ? "sabyIssue" : kind,
          code: g?.code,
          version: g?.version,
          amount: settlement
            ? settlement.sale.amount
            : kind === "refund"
              ? g?.balance
              : kind === "restore"
                ? cents(restore)
                : kind === "claim" && g?.held
                  ? g.held
                  : cents(amount),
          pin,
          saby: settlement?.sale.number ?? saby.trim(),
          receipt: selectedReceipt ?? settlement?.payment.receipt ?? receipt.trim(),
          recipient,
          sender,
          greeting,
        }),
      });
      reset();
      select(kind === "reprint" && g ? { ...result, events: g.events } : result);
      setItems((prev) =>
        [result, ...prev.filter((i) => i.code !== result.code)].map(({ ...c }) => {
          delete c.pin;

          return c;
        }),
      );
    } catch (e) {
      window.scrollTo({ top: 0 });
      setError(e instanceof Error ? e.message : "Не удалось выполнить операцию");
    } finally {
      setBusy(false);
    }
  }
  const c = selected;
  const sale = sales?.items.find(
    (s) =>
      s.receipt === c?.events?.find((e) => e.kind === "issue")?.receipt &&
      s.number !== c?.saby &&
      s.amount === c?.face &&
      s.number.replace(/^0+/, "") === c?.saby.replace(/^0+/, ""),
  );
  const payments =
    sales?.payments?.filter((p) => sale && p.time > sale.time && p.amount === sale.amount) ?? [];
  const payment = payments.find((p) => p.receipt === matched);

  const receiptField = (
    <>
      <label>
        ФН/ФД из чека Saby
        <input
          placeholder="16 цифр ФН / номер ФД"
          readOnly={fromSaby}
          value={receipt}
          onChange={(e) => {
            setAck(false);
            const value = e.target.value.replace(/\s/g, "");
            const fields = new URLSearchParams(value);
            const fn = fields.get("fn"),
              fd = fields.get("i");
            setReceipt(fn && fd && fields.has("fp") && fields.has("t") ? fn + "/" + fd : value);
          }}
        />
      </label>
      <label className="gift-check">
        <input type="checkbox" checked={ack} onChange={(e) => setAck(e.target.checked)} /> Сверил
        сумму, номер сертификата и чек в Saby
      </label>
    </>
  );
  const payReady = ack && /^\d{16}\/[1-9]\d{0,9}$/.test(receipt);
  const amountField = (
    <label>
      {issue ? "Номинал" : "Списать"} в рублях
      <input
        type="number"
        step=".01"
        min={issue ? 1 : 0.01}
        max={issue ? 1000000 : (c?.balance ?? 0) / 100}
        readOnly={fromSaby}
        value={amount}
        onChange={(e) => {
          setAck(false);
          setAmount(e.target.value);
        }}
      />
    </label>
  );
  return (
    <section className="gift-admin">
      <fieldset disabled={busy}>
        <div className="gift-tools">
          <h2>Сертификаты</h2>
          {issue || c ? (
            <button
              onClick={() => {
                reset();
                void run("list");
              }}
            >
              К журналу
            </button>
          ) : (
            role !== "manager" && (
              <button
                onClick={() => {
                  reset();
                  setIssue(true);
                }}
              >
                Выпустить сертификат
              </button>
            )
          )}
        </div>
        {error && <p role="alert">{error}</p>}
        {issue ? (
          <div className="gift-layout">
            <div className="gift-stack">
              {fromSaby ? (
                <p>
                  Сертификат № {saby} уже продан. Сверьте в СБИС, что остаток равен номиналу. Не
                  принимайте оплату повторно.
                </p>
              ) : (
                <p>
                  Проведите в Saby отдельную продажу нового многоразового сертификата на
                  предъявителя. Один сертификат на чек. На сайте внесите данные после оплаты.
                  Повторно деньги не принимайте.
                </p>
              )}
              <button onClick={() => run("sales")}>
                {sales ? "Обновить продажи Saby" : "Выбрать продажу из Saby за сегодня"}
              </button>
              {sales && (
                <div className="gift-stack">
                  {sales.items.length === 0 && (
                    <p>Сегодня подходящих чеков пока нет. Можно заполнить форму вручную.</p>
                  )}
                  {sales.items.map((sale) => {
                    const linked = sales.links[sale.receipt];
                    return (
                      <button
                        key={sale.receipt}
                        className="gift-row"
                        disabled={!!linked}
                        onClick={() => fromSale(sale)}
                      >
                        <b>
                          {sale.time} · № {sale.number} · {rub(sale.amount)}
                        </b>
                        <span>
                          {linked
                            ? linked === sale.number
                              ? "Уже выпущен"
                              : "Расхождение — на сайте № " + linked
                            : "Заполнить по чеку"}
                        </span>
                      </button>
                    );
                  })}
                  <p>
                    Проверьте номер, номинал, остаток и ФН/ФД по чеку перед выпуском. Возвраты и
                    списания здесь не учитываются.
                  </p>
                </div>
              )}
              {amountField}
              <label>
                Номер проданного сертификата Saby
                <input
                  maxLength={64}
                  placeholder="Как в Saby, с нулями в начале"
                  readOnly={fromSaby}
                  value={saby}
                  onChange={(e) => {
                    setAck(false);
                    setSaby(e.target.value);
                  }}
                  autoComplete="off"
                />
              </label>
              <label>
                Кому
                <input
                  maxLength={40}
                  value={recipient}
                  onChange={(e) => setRecipient(e.target.value)}
                />
              </label>
              <label>
                От кого
                <input maxLength={40} value={sender} onChange={(e) => setSender(e.target.value)} />
              </label>
              <label>
                Поздравление
                <textarea
                  maxLength={160}
                  value={greeting}
                  onChange={(e) => setGreeting(e.target.value)}
                />
              </label>
              {receiptField}
              <button
                disabled={
                  !payReady || !saby.trim() || cents(amount) < 100 || cents(amount) > 100000000
                }
                onClick={() => run("issue")}
              >
                Выпустить на {rub(cents(amount))}
              </button>
            </div>
            <GiftArtwork
              saby={saby.trim().toUpperCase()}
              face={cents(amount)}
              recipient={recipient}
              sender={sender}
              greeting={greeting}
            />
          </div>
        ) : c ? (
          <div className="gift-layout">
            <div className="gift-stack">
              <h3>
                Сертификат № {c.saby} · {status(c)}
              </h3>
              <strong>
                {rub(c.balance)} из {rub(c.face)}
              </strong>
              {c.recipient && <span>{c.recipient}</span>}
              {c.pin && (
                <p>PIN {c.pin} · Скачайте файл. Для повторной печати введите этот же PIN.</p>
              )}
              {c.held > 0 && (
                <p>
                  Резерв {rub(c.held)} {c.order && "· Заказ " + c.order}
                </p>
              )}
              {!c.claimed && !c.blocked && c.balance > 0 && (
                <>
                  {c.held === 0 && amountField}
                  <label>
                    PIN с сертификата
                    <input
                      type="password"
                      autoComplete="off"
                      inputMode="numeric"
                      maxLength={8}
                      value={pin}
                      onChange={(e) => setPin(e.target.value)}
                    />
                  </label>
                  {!c.pin && (
                    <button disabled={pin.length !== 8} onClick={() => run("reprint")}>
                      Скачать повторно с тем же PIN
                    </button>
                  )}
                  <button
                    disabled={pin.length !== 8 || (!c.held && !(Number(amount) > 0))}
                    onClick={() => run("claim")}
                  >
                    Начать расчёт на кассе
                  </button>
                </>
              )}
              {c.claimed && !c.mine && (
                <p>Операцию начал другой сотрудник. Сверьте чек до снятия резерва.</p>
              )}
              {c.mine && (
                <>
                  <strong>Номер в Saby · {c.saby}</strong>
                  <p>
                    В окне оплаты Saby выберите «Сертификат», введите этот номер и сверьте остаток.
                    Спишите ровно {rub(c.held)}, примите доплату и пробейте чек. При расхождении
                    остановите расчёт и проверьте историю.
                  </p>
                  <GiftReceipts
                    key={c.code}
                    number={c.saby}
                    held={c.held}
                    onSpend={(value) => void run("receiptSpend", c, undefined, value)}
                  />
                  <details>
                    <summary>Ввести чек вручную или сканировать QR чека</summary>
                    {receiptField}
                    <button disabled={!payReady} onClick={() => run("spend")}>
                      Чек выдан · списать {rub(c.held)}
                    </button>
                  </details>
                </>
              )}
              {c.held > 0 && (c.mine || owner) && (
                <button onClick={() => run("release")}>Снять резерв без списания</button>
              )}
              {!c.held && (
                <div className="gift-tools">
                  {(!c.blocked || owner) && c.balance > 0 && (
                    <button onClick={() => run(c.blocked ? "unblock" : "block")}>
                      {c.blocked ? "Разблокировать" : "Заблокировать"} на сайте
                    </button>
                  )}
                  {owner && !c.blocked && c.balance > 0 && (
                    <button onClick={() => run("repin")}>Заменить утерянный PIN</button>
                  )}
                </div>
              )}
              {owner &&
                c.blocked &&
                c.balance === c.face &&
                !c.held &&
                c.events?.every((e) => ["issue", "block"].includes(e.kind)) && (
                  <details>
                    <summary>Сверить ошибку в нулях номера с Saby</summary>
                    <div className="gift-stack">
                      <p>
                        Только для полного списания в день выпуска. Проверьте номер продажи в
                        истории сертификата Saby и нулевой остаток. По сумме определить сертификат
                        нельзя.
                      </p>
                      <button
                        onClick={() => {
                          setMatched("");
                          setVerified(false);
                          void run("sales");
                        }}
                      >
                        Сверить чеки за сегодня
                      </button>
                      {sales && (!sale || !payments.length) && (
                        <p>Не найдена пара чеков. Проверьте данные в Saby.</p>
                      )}
                      {sale && payments.length > 0 && (
                        <>
                          <strong>
                            По чеку выпуска № {c.saby} → № {sale.number}
                          </strong>
                          {payments.map((pay) => (
                            <label key={pay.receipt}>
                              <input
                                type="radio"
                                name="settlement"
                                checked={pay.receipt === matched}
                                onChange={() => {
                                  setMatched(pay.receipt);
                                  setVerified(false);
                                }}
                              />
                              Продажа № {pay.paymentOrder} · {pay.time} · {rub(pay.amount)} ·{" "}
                              {pay.receipt}
                            </label>
                          ))}
                          {payment && (
                            <>
                              <label>
                                <input
                                  type="checkbox"
                                  checked={verified}
                                  onChange={(e) => setVerified(e.target.checked)}
                                />
                                В истории № {sale.number} в Saby проверил продажу №{" "}
                                {payment.paymentOrder} и остаток 0 ₽
                              </label>
                              <button
                                disabled={!verified}
                                onClick={() => run("reconcile", c, { sale, payment })}
                              >
                                Исправить номер на {sale.number} и учесть списание{" "}
                                {rub(payment.amount)} на сайте
                              </button>
                              <small>
                                Блокировка сохранится. Повторного списания в Saby не будет.
                              </small>
                            </>
                          )}
                        </>
                      )}
                    </div>
                  </details>
                )}
              {owner && !c.held && (
                <details>
                  <summary>Возвраты после операции в Saby</summary>
                  <div className="gift-stack">
                    {receiptField}
                    {c.balance > 0 && (
                      <button disabled={!payReady} onClick={() => run("refund")}>
                        Остаток {rub(c.balance)} возвращён деньгами
                      </button>
                    )}
                    {c.face > c.balance && (
                      <>
                        <label>
                          Возвращено на сертификат, ₽
                          <input
                            type="number"
                            step=".01"
                            value={restore}
                            onChange={(e) => setRestore(e.target.value)}
                          />
                        </label>
                        <button
                          disabled={!payReady || !(Number(restore) > 0)}
                          onClick={() => run("restore")}
                        >
                          Восстановить по чеку
                        </button>
                      </>
                    )}
                  </div>
                </details>
              )}
            </div>
            <div className="gift-stack">
              {c.pin && <GiftArtwork {...c} />}
              <h3>Операции</h3>
              {c.events?.map((e, i) => (
                <div className="gift-row" key={i}>
                  <b>
                    {e.previous && "Сверка № " + e.previous + " → № " + c.saby + " · "}
                    {labels[e.kind]} {e.amount ? rub(e.amount) : ""}
                  </b>
                  <span>
                    {e.order} {e.receipt}
                  </span>
                  <small>
                    {new Date(e.at).toLocaleString("ru-RU")} · {e.actor}
                  </small>
                </div>
              ))}
            </div>
          </div>
        ) : (
          <>
            <p>
              Введите номер Saby или отсканируйте QR в поиск. Старые файлы можно найти по прежнему
              номеру. После оплаты выберите чек СБИС.
            </p>
            <form
              className="gift-tools"
              onSubmit={(e) => {
                e.preventDefault();
                void run("search");
              }}
            >
              <input
                aria-label="Поиск сертификата"
                placeholder="Номер Saby, заказ или имя"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              <button>Найти</button>
            </form>
            <GiftReceipts onIssue={role === "manager" ? undefined : fromSale} />
            {owner && <GiftWidgetSettings />}
            {items.length === 0 && <p>На сайте нет подходящих бланков</p>}
            {items.map((i) => (
              <button className="gift-row" key={i.code} onClick={() => run("view", i)}>
                <b>
                  № {i.saby} · {i.recipient}
                </b>
                <span>
                  {status(i)} {i.order} {i.held ? rub(i.held) : ""}
                </span>
                <strong>{rub(i.balance)}</strong>
              </button>
            ))}
          </>
        )}
      </fieldset>
    </section>
  );
}
