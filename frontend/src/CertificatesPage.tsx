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
    [online, setOnline] = useState<boolean | null>(null),
    [assisted, assist] = useState(false),
    [failed, fail] = useState(false);
  const amount = /^[0-9]{1,7}$/.test(face) && Number(face) <= 1000000 ? Number(face) : 0;
  useEffect(() => {
    // Older iOS displays a system diagnostics screen instead of the form.
    const ios = navigator.userAgent.match(/CPU (?:iPhone )?OS (\d+)_/);
    const ctrl = new AbortController();
    void apiJSON<{ enabled: boolean }>("/api/v1/gifts/widget", { signal: ctrl.signal })
      .then((r) => setOnline(r.enabled === true && (!ios || Number(ios[1]) > 15)))
      .catch(() => {
        if (!ctrl.signal.aborted) setOnline(false);
      });
    return () => ctrl.abort();
  }, []);
  const request = [
    "Здравствуйте! Хочу купить подарочный сертификат на " + formatMoney(amount) + ".",
    paper
      ? "Бумажный сертификат. Заберу в магазине на Новосёлов, 40А. Сообщите, когда будет готов."
      : "Электронный сертификат. Пришлите его в этот чат.",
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
        <div className="certificate-formats" role="group" aria-label="Как получить сертификат">
          <button type="button" aria-pressed={!paper} onClick={() => print(false)}>
            Электронный<small>Получить онлайн</small>
          </button>
          <button type="button" aria-pressed={paper} onClick={() => print(true)}>
            Бумажный<small>Забрать в магазине</small>
          </button>
        </div>
        {online && !assisted && (
          <div hidden={paper}>
            <p>
              Выберите сумму и добавьте поздравление. После оплаты ссылка на сертификат придёт по
              СМС или электронной почте.
            </p>
            <iframe
              title="Электронный сертификат Фикусина"
              src={giftWidget}
              referrerPolicy="no-referrer"
            />
            <button type="button" className="certificate-help" onClick={() => assist(true)}>
              Не открывается форма? Оформить с помощью магазина
            </button>
          </div>
        )}
        {online === null && !paper && <p role="status">Загружаем форму…</p>}
        {(paper || online === false || assisted) && (
          <>
            <p>
              {paper
                ? "Мы напечатаем сертификат и сообщим в чате, когда его можно забрать. Рязань, ул. Новосёлов, 40А."
                : "После оплаты сотрудник пришлёт электронный сертификат в чат на сайте."}
            </p>
            {!paper && online && (
              <button type="button" className="certificate-help" onClick={() => assist(false)}>
                Вернуться к онлайн-оплате
              </button>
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
                  Перейти в чат{amount ? " · " + formatMoney(amount) : ""}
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
          </>
        )}
        <section>
          <h2>Как воспользоваться</h2>
          <p>
            Покажите сертификат на телефоне или на бумаге в{" "}
            <a href="/contacts">магазине на Новосёлов, 40А в Рязани</a>. Если покупка дороже,
            разницу можно доплатить.
          </p>
          {online && (
            <p>
              Чтобы узнать остаток электронного сертификата, откройте ссылку из сообщения и
              подтвердите номер телефона.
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
