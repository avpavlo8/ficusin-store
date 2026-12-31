import { useEffect, useState } from "react";
import { StoreHeader } from "./StoreHeader";
import { usePageTitle } from "./lib/usePageTitle";
import { apiJSON } from "./lib/api";
import { giftWidget } from "./lib/giftShop";
import "./styles/certificates.css";

export default function CertificatesPage() {
  usePageTitle("Подарочные сертификаты");
  const [online, setOnline] = useState<boolean | null>(null);
  const [paper, choose] = useState(
    () => new URLSearchParams(location.search).get("format") === "paper",
  );
  const ios = navigator.userAgent.match(/CPU (?:iPhone )?OS (\d+)_/);
  const unsupported = ios && Number(ios[1]) <= 15;
  useEffect(() => {
    const ctrl = new AbortController();
    void apiJSON<{ enabled: boolean }>("/api/v1/gifts/widget", { signal: ctrl.signal })
      .then((r) => setOnline(r.enabled === true))
      .catch(() => {
        if (!ctrl.signal.aborted) setOnline(false);
      });
    return () => ctrl.abort();
  }, []);
  function select(value: boolean) {
    const url = new URL(location.href);
    if (value) url.searchParams.set("format", "paper");
    else url.searchParams.delete("format");
    history.replaceState(history.state, "", url);
    choose(value);
  }
  return (
    <>
      <StoreHeader />
      <main className="certificate-page">
        <nav aria-label="Хлебные крошки">
          <a href="/">Главная</a> / Сертификаты
        </nav>
        <div className="certificate-layout">
          <div className="certificate-info">
            <h1>Подарочный сертификат</h1>
            <p>
              Подарите возможность выбрать своё растение. Сертификат бессрочный, его можно тратить
              частями.
            </p>
            <div className="certificate-formats" role="group" aria-label="Как получить сертификат">
              <button type="button" aria-pressed={!paper} onClick={() => select(false)}>
                Электронный<small>Получить онлайн</small>
              </button>
              <button type="button" aria-pressed={paper} onClick={() => select(true)}>
                Бумажный<small>Забрать в магазине</small>
              </button>
            </div>
            <div className="certificate-guide" aria-live="polite">
              {paper ? (
                <>
                  <strong>Оплатите онлайн и заберите в магазине</strong>
                  <p>
                    Укажите свои контакты, чтобы ссылка на сертификат пришла вам. Откройте её на
                    кассе, и мы распечатаем сертификат при вас.
                  </p>
                  <a href="/contacts">Рязань, ул. Новосёлов, 40А · Как добраться</a>
                </>
              ) : (
                <>
                  <strong>Ссылка по СМС или электронной почте</strong>
                  <p>
                    Выберите сумму, добавьте поздравление и оплатите онлайн. Ссылку можно получить
                    самому или отправить прямо получателю.
                  </p>
                </>
              )}
            </div>
          </div>
          {unsupported ? (
            <p role="status">
              Для оплаты откройте эту страницу на компьютере или устройстве с более новой версией
              iOS.
            </p>
          ) : online === null ? (
            <p role="status">Загружаем форму оплаты…</p>
          ) : online ? (
            <iframe
              title="Покупка сертификата Фикусина"
              src={giftWidget}
              referrerPolicy="no-referrer"
            />
          ) : (
            <p role="status">
              Онлайн-оплата временно недоступна. Попробуйте позже или купите сертификат в{" "}
              <a href="/contacts">магазине</a>.
            </p>
          )}
        </div>
        <section>
          <h2>Как воспользоваться</h2>
          <p>
            Покажите на кассе сертификат с телефона или на бумаге. У них один номер и общий остаток.
            Если покупка дороже, разницу можно доплатить.
          </p>
          <p>Чтобы узнать остаток, откройте ссылку из сообщения и подтвердите номер телефона.</p>
          <p>
            Если на вашем бланке есть PIN, введите его и номер в корзине при самовывозе. Без PIN
            предъявите сертификат в магазине при оплате. При доставке сертификат пока не
            применяется.
          </p>
        </section>
      </main>
    </>
  );
}
