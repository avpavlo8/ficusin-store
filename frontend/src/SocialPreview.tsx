import { useEffect, useState } from "react";

type Props = {
  platform: string;
  text: string;
  time: string;
  issue: string;
  edit: () => void;
  close: () => void;
};

export default function SocialPreview({ platform, text, time, issue, edit, close }: Props) {
  const [approved, setApproved] = useState(false);
  const [now, setNow] = useState(Date.now);
  const [video, setVideo] = useState(false);
  const [url, setUrl] = useState("");
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  useEffect(() => {
    if (url) return () => URL.revokeObjectURL(url);
  }, [url]);
  const due = Date.parse(time);
  const error =
    issue ||
    (!text.trim()
      ? "Добавьте текст публикации."
      : (!Number.isFinite(due) || due <= now) && !approved
        ? "Выберите будущее время."
        : "");
  const ready = now >= due;
  return (
    <section className="social-preview" aria-label="Пробное согласование">
      <header>
        <strong>Проверка без отправки</strong>
        <button onClick={close}>Закрыть проверку</button>
      </header>
      <small>
        Только в этой вкладке. Файл остаётся на устройстве. После закрытия останется исходный
        черновик.
      </small>
      <div className="social-copy">
        <strong>Фикусин · {platform}</strong>
        {url &&
          (video ? <video controls src={url} /> : <img src={url} alt="Предпросмотр вложения" />)}
        <p>{text}</p>
        <small>
          {text.length} зн. ·{" "}
          {new Date(time).toLocaleString("ru-RU", {
            timeZone: "Europe/Moscow",
            dateStyle: "medium",
            timeStyle: "short",
          })}{" "}
          МСК
        </small>
      </div>
      {!approved && (
        <label>
          Фото или видео для проверки
          <input
            type="file"
            accept="image/*,video/*"
            onChange={(e) => {
              const file = e.target.files?.[0];
              setVideo(!!file?.type.startsWith("video/"));
              setUrl(file ? URL.createObjectURL(file) : "");
            }}
          />
        </label>
      )}
      {url && platform === "Telegram" && text.length > 1024 && (
        <small>В Telegram текст пойдёт отдельным сообщением после вложения.</small>
      )}
      {error && <p role="alert">{error}</p>}
      {approved && (
        <p role="status">
          {ready
            ? "Время наступило. Ничего не отправлено."
            : "Пробное расписание активно. Отправки не будет."}
        </p>
      )}
      <header>
        {!approved && (
          <button
            className="primary"
            disabled={!!error}
            onClick={() => {
              const current = Date.now();
              setNow(current);
              if (current < due) setApproved(true);
            }}
          >
            Одобрить для проверки
          </button>
        )}
        {approved && !ready && (
          <button onClick={() => setApproved(false)}>Снять с расписания</button>
        )}
        <button onClick={edit}>Вернуть на доработку</button>
      </header>
    </section>
  );
}
