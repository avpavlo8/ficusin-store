import { useEffect, useState, useRef } from "react";

type Props = {
  platform: string;
  text: string;
  time: string;
  issue: string;
  edit: () => void;
  close: () => void;
};

const formats = [
  "image/jpeg",
  "image/png",
  "image/webp",
  "image/gif",
  "video/mp4",
  "video/webm",
  "video/quicktime",
];

function Attachment({ file }: { file: File }) {
  const movie = useRef<HTMLVideoElement>(null);
  const photo = useRef<HTMLImageElement>(null);
  useEffect(() => {
    const element = movie.current ?? photo.current;
    if (!element || !formats.includes(file.type)) return;
    const url = URL.createObjectURL(file);
    const parsed = new URL(url);
    if (parsed.protocol === "blob:" && parsed.origin === window.location.origin) {
      element.src = parsed.href;
    }
    return () => {
      element.removeAttribute("src");
      URL.revokeObjectURL(url);
    };
  }, [file]);
  return file.type.startsWith("video/") ? (
    <video controls ref={movie} />
  ) : (
    <img ref={photo} alt="Предпросмотр вложения" />
  );
}

export default function SocialPreview({ platform, text, time, issue, edit, close }: Props) {
  const [approved, setApproved] = useState(false);
  const [now, setNow] = useState(Date.now);
  const [file, setFile] = useState<File>();
  const unsupported = file && !formats.includes(file.type);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const due = Date.parse(time);
  const error =
    issue ||
    (unsupported && "Выберите JPEG, PNG, WebP, GIF, MP4, WebM или MOV.") ||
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
        {file && !unsupported && <Attachment file={file} />}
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
      <label>
        Фото или видео для проверки
        <input
          type="file"
          disabled={approved}
          accept={formats.join(",")}
          onChange={(e) => setFile(e.target.files?.[0])}
        />
      </label>
      {file && !unsupported && platform === "Telegram" && text.length > 1024 && (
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
