import { useEffect, useState } from "react";
import { StoreHeader } from "./StoreHeader";
import GiftArtwork from "./GiftArtwork";
import { usePageTitle } from "./lib/usePageTitle";
import { apiJSON } from "./lib/api";
import { giftWidget } from "./lib/giftShop";
import { formatMoney } from "./lib/money";
import "./styles/certificates.css";

export default function CertificatesPage() {
  usePageTitle("Подарочные сертификаты");
  const [face, setFace] = useState("3000"),
    [recipient, to] = useState(""),
    [sender, from] = useState(""),
    [greeting, say] = useState(""),
    [paper, print] = useState(false),
    [online, setOnline] = useState(false),
    [failed, fail] = useState(false);
  const amount = /^[0-9]{1,7}$/.test(face) && Number(face) <= 1000000 ? Number(face) : 0;
  useEffect(() => {
    const ctrl = new AbortController();
    void apiJSON<{ enabled: boolean }>("/api/v1/gifts/widget", { signal: ctrl.signal })
      .then((r) => setOnline(r.enabled === true))
      .catch(() => {});
    return () => ctrl.abort();
  }, []);
  const request = [
    "Здравствуйте! Хочу купить подарочный сертификат на " + formatMoney(amount) + ".",
    paper ? "Формат — PDF для печати." : "Формат — электронный (PNG).",
    recipient.trim() && "Кому — " + recipient.trim(),
    sender.trim() && "От кого — " + sender.trim(),
    greeting.trim() && "Поздравление — " + greeting.trim(),
  ]
    .filter(Boolean)
    .join("\n");
  return (
    <>
      <StoreHeader />
      <main className="certificate-page">
        <nav aria-label="Хлебные крошки">
          <a href="/">Главная</a> / Сертификаты
        </nav>
        <h1>Подарочный сертификат</h1>
        <p>
          Подарите возможность выбрать своё растение. Сертификат бессрочный, его можно тратить
          частями.
        </p>
        {online && (
          <>
            <aside>
              <div>
                <strong>Электронный сертификат</strong>
                <p>
                  Выберите сумму и добавьте поздравление в СБИС. После оплаты СБИС отправит
                  получателю ссылку на сертификат по СМС или электронной почте.
                </p>
                <small>Чтобы узнать остаток, откройте ссылку и подтвердите номер телефона.</small>
              </div>
              <a href={giftWidget} target="_blank" rel="noopener noreferrer">
                Купить через СБИС ↗
              </a>
            </aside>
            <h2>Именной сертификат через магазин</h2>
            <p>
              Для печати или отправки картинкой сделайте макет и отправьте заявку в чат. Оплату
              согласуйте с сотрудником магазина.
            </p>
          </>
        )}
        <div className="certificate-grid">
          <div>
            <GiftArtwork
              recipient={recipient}
              sender={sender}
              greeting={greeting}
              face={amount * 100}
              saby=""
            />
            <p>Предпросмотр · Номер и PIN появятся после оплаты.</p>
          </div>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (amount)
                fail(
                  e.currentTarget.dispatchEvent(
                    new CustomEvent("ficusin:gift-request", {
                      detail: request,
                      bubbles: true,
                      cancelable: true,
                    }),
                  ),
                );
            }}
          >
            <fieldset>
              <legend>Сумма подарка</legend>
              <div>
                {[1000, 2000, 3000, 5000, 10000].map((v) => (
                  <button
                    type="button"
                    aria-pressed={amount === v}
                    key={v}
                    onClick={() => setFace(String(v))}
                  >
                    {formatMoney(v)}
                  </button>
                ))}
              </div>
            </fieldset>
            <label>
              Своя сумма, ₽
              <input
                type="text"
                inputMode="numeric"
                required
                pattern="[0-9]{1,7}"
                value={face}
                onChange={(e) => setFace(e.target.value)}
              />
            </label>
            {!amount && <small role="alert">Укажите целую сумму от 1 до 1 000 000 ₽.</small>}
            <fieldset>
              <legend>Как хотите подарить?</legend>
              <div>
                <button type="button" aria-pressed={!paper} onClick={() => print(false)}>
                  Электронный · PNG
                </button>
                <button type="button" aria-pressed={paper} onClick={() => print(true)}>
                  Для печати · PDF
                </button>
              </div>
            </fieldset>
            <div className="certificate-names">
              <label>
                Кому
                <input
                  maxLength={40}
                  value={recipient}
                  onChange={(e) => to(e.target.value)}
                  placeholder="Маме"
                />
              </label>
              <label>
                От кого
                <input
                  maxLength={40}
                  value={sender}
                  onChange={(e) => from(e.target.value)}
                  placeholder="Анны"
                />
              </label>
            </div>
            <label>
              Поздравление
              <textarea
                rows={2}
                maxLength={160}
                value={greeting}
                onChange={(e) => say(e.target.value)}
                placeholder="Пусть дома будет больше зелени!"
              />
            </label>
            <button className="certificate-order" disabled={!amount}>
              Заказать в чате{amount ? " · " + formatMoney(amount) : ""}
            </button>
            <small>
              Откроется черновик. Отправьте его в чат и согласуйте оплату с магазином. Сотрудник
              оформит сертификат после оплаты.
            </small>
            {failed && (
              <p role="alert">
                Чат пока недоступен. Повторите попытку или позвоните{" "}
                <a href="tel:+79156151100">+7 915 615-11-00</a>.
              </p>
            )}
          </form>
        </div>
        <section>
          <h2>Как воспользоваться</h2>
          <p>
            Покажите сертификат на телефоне или на бумаге в{" "}
            <a href="/contacts">магазине на Новосёлов, 40А в Рязани</a>. Если покупка дороже,
            разницу можно доплатить.
          </p>
          {online && (
            <p>
              Сертификат из СБИС откройте по ссылке и покажите кассиру. PIN сайта для этого не
              нужен.
            </p>
          )}
          <p>
            Если у вас есть бланк Фикусина с PIN, введите номер и PIN в корзине при самовывозе.
            Сумма резервируется до расчёта на кассе. При доставке сертификат пока не применяется.
          </p>
        </section>
      </main>
    </>
  );
}
