import { useEffect, useState, useRef } from "react";
import { choice, choiceKey, syncAnalytics } from "./lib/analytics";
import "./styles/cookies.css";

export function CookieChoice() {
  const [open, setOpen] = useState(() => !choice());
  const [error, setError] = useState(false);
  const panel = useRef<HTMLElement>(null);
  useEffect(() => {
    function show() {
      setOpen(true);
      requestAnimationFrame(() => panel.current?.focus());
    }
    function refresh() {
      syncAnalytics();
      setOpen(!choice());
    }
    function changed(event: StorageEvent) {
      if (!event.key || event.key === choiceKey) refresh();
    }
    window.addEventListener("cookie-settings", show);
    window.addEventListener("storage", changed);
    window.addEventListener("pageshow", refresh);
    return () => {
      window.removeEventListener("cookie-settings", show);
      window.removeEventListener("storage", changed);
      window.removeEventListener("pageshow", refresh);
    };
  }, []);
  function save(value: "yes" | "no") {
    try {
      localStorage.setItem(choiceKey, value);
    } catch {
      setError(true);
      return;
    }
    syncAnalytics();
    setOpen(false);
  }
  if (!open) return null;
  return (
    <aside ref={panel} tabIndex={-1} aria-label="Настройки cookies" className="cookie-choice">
      <p>
        Разрешить аналитику магазина и cookies Яндекс Метрики с Вебвизором? Это поможет улучшить
        сайт.{" "}
        <a href="/privacy" target="_blank" rel="noreferrer">
          Подробнее
        </a>
      </p>
      {error && (
        <p role="alert">
          Браузер не сохранил выбор. <button onClick={() => setOpen(false)}>Закрыть</button>
        </p>
      )}
      <div>
        <button onClick={() => save("yes")}>Принять</button>
        <button onClick={() => save("no")}>Отказаться</button>
      </div>
    </aside>
  );
}
