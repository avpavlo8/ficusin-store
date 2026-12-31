import { useState } from "react";
import GiftArtwork from "./GiftArtwork";
import { formatMoney } from "./lib/money";
import "./styles/certificates.css";
import "./styles/certificate-purchase.css";

export type CertificateOrder = {
  format: "paper" | "email";
  amount: number;
  recipient: string;
  sender: string;
  greeting: string;
  email: string;
};

export default function CertificatePurchase({
  checkout,
}: {
  checkout?: (order: CertificateOrder) => Promise<void>;
}) {
  const [paper, choose] = useState(
    () => new URLSearchParams(location.search).get("format") === "paper",
  );
  const [amount, change] = useState("3000");
  const [recipient, to] = useState(""),
    [sender, from] = useState(""),
    [greeting, write] = useState("");
  const [pending, busy] = useState(false),
    [error, report] = useState("");
  const rubles = /^(1000000|[1-9][0-9]{0,5})$/.test(amount) ? Number(amount) : 0;
  return (
    <main className="certificate-page">
      <div className="certificate-layout">
        <div className="certificate-info">
          <h1>Подарочный сертификат</h1>
          <GiftArtwork
            recipient={recipient.trim()}
            sender={sender.trim()}
            greeting={greeting.trim()}
            face={rubles * 100}
            saby=""
          />
          <p>Бессрочный. Можно тратить частями в магазине.</p>
        </div>
        <form
          className="certificate-purchase"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!checkout || pending || !rubles) return;
            const email = String(new FormData(e.currentTarget).get("email")).trim();
            busy(true);
            report("");
            try {
              await checkout({
                amount: rubles,
                format: paper ? "paper" : "email",
                email,
                recipient: recipient.trim(),
                sender: sender.trim(),
                greeting: greeting.trim(),
              });
            } catch {
              report(
                "Не удалось открыть оплату. Проверьте статус покупки перед повторной попыткой.",
              );
            } finally {
              busy(false);
            }
          }}
        >
          <fieldset disabled={pending}>
            <legend>Как получить подарок?</legend>
            <div className="certificate-formats">
              <button type="button" aria-pressed={!paper} onClick={() => choose(false)}>
                Электронный<small>На вашу почту</small>
              </button>
              <button type="button" aria-pressed={paper} onClick={() => choose(true)}>
                Бумажный<small>Забрать в магазине</small>
              </button>
            </div>
            <p aria-live="polite">
              {paper
                ? "Покажите письмо с номером на кассе. Распечатаем при вас в Рязани, ул. Новосёлов, 40А. Повторно платить не нужно."
                : "Пришлём вам PDF. Его можно переслать получателю или распечатать."}
            </p>
            <label>
              Сумма в рублях
              <input
                inputMode="numeric"
                pattern="(1000000|[1-9][0-9]{0,5})"
                required
                value={amount}
                onChange={(e) => change(e.target.value)}
                placeholder="От 1 до 1 000 000 ₽"
                title="От 1 до 1 000 000 ₽ без копеек"
              />
            </label>
            <div className="gift-values">
              {[1000, 3000, 5000].map((v) => (
                <button
                  type="button"
                  key={v}
                  aria-pressed={v === rubles}
                  onClick={() => change(String(v))}
                >
                  {formatMoney(v)}
                </button>
              ))}
            </div>
            <div className="gift-names">
              <label>
                Кому
                <input
                  maxLength={36}
                  placeholder="Анне"
                  value={recipient}
                  onChange={(e) => to(e.target.value)}
                />
              </label>
              <label>
                От кого
                <input
                  maxLength={36}
                  placeholder="Ивана"
                  value={sender}
                  onChange={(e) => from(e.target.value)}
                />
              </label>
            </div>
            <label>
              Поздравление
              <textarea
                rows={2}
                placeholder="Пусть дома станет ещё зеленее!"
                maxLength={100}
                value={greeting}
                onChange={(e) => write(e.target.value)}
              />
            </label>
            <label>
              Ваша почта для {paper ? "получения и чека" : "сертификата и чека"}
              <input
                name="email"
                type="email"
                autoComplete="email"
                required
                placeholder="mail@example.ru"
              />
            </label>
            <button className="gift-pay" disabled={!checkout || !rubles}>
              {pending
                ? "Открываем оплату…"
                : rubles
                  ? "Оплатить " + formatMoney(rubles)
                  : "Введите сумму"}
            </button>
            {!checkout && (
              <small>Предпросмотр формы. Оплата отключена, данные не отправляются.</small>
            )}
            {error && <p role="alert">{error}</p>}
          </fieldset>
        </form>
      </div>
    </main>
  );
}
