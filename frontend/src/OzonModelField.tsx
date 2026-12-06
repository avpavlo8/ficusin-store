import { useEffect, useId, useRef, useState } from "react";
import { api } from "./adminShared";

type ModelPage = { data: { models: string[]; cursor: string } };

export function OzonModelField({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  const listId = useId();
  const inputId = useId();
  const list = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState("");
  const [load, setLoad] = useState(0);
  const [options, setOptions] = useState<string[]>([]);
  const [message, setMessage] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!load) return;
    const controller = new AbortController();
    async function readModels() {
      const models = new Set<string>();
      const cursors = new Set<string>();
      let cursor = "";
      do {
        if (cursors.has(cursor)) throw new Error("Ozon вернул повторную страницу моделей.");
        cursors.add(cursor);
        const params = new URLSearchParams({ channel: "ozon", kind: "models", cursor });
        const { data } = await api<ModelPage>("/api/v1/admin/catalog-editor/references?" + params, {
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        for (const model of data.models) models.add(model);
        setOptions([...models].sort((a, b) => a.localeCompare(b, "ru")));
        cursor = data.cursor;
      } while (cursor);
      setMessage(models.size ? "" : "В карточках Ozon пока нет названий моделей.");
    }
    void readModels().catch((error: Error) => {
      if (controller.signal.aborted) return;
      setMessage(error.message);
      setFailed(true);
    });
    return () => controller.abort();
  }, [load]);
  function start() {
    setFailed(false);
    setMessage("Загружаем модели Ozon…");
    setLoad((n) => n + 1);
  }
  function show() {
    if (!load) start();
    if (!open) {
      setQuery("");
      setActive("");
      setOpen(true);
    }
  }
  function select(model: string) {
    onChange(model);
    setOpen(false);
  }
  const normalize = (text: string) => text.trim().toLocaleLowerCase("ru").replaceAll("ё", "е");
  const terms = normalize(query).split(/\s+/);
  const matches = open
    ? options.filter((name) => terms.every((term) => normalize(name).includes(term)))
    : [];
  const index = matches.indexOf(active);
  return (
    <div className="editor-reference-label">
      <label htmlFor={inputId}>Название модели *</label>
      <div className="editor-reference-picker editor-model-picker" onBlur={() => setOpen(false)}>
        <input
          id={inputId}
          role="combobox"
          aria-required="true"
          aria-expanded={open}
          aria-controls={open ? listId : undefined}
          aria-autocomplete="list"
          aria-activedescendant={index >= 0 ? listId + "-" + index : undefined}
          autoComplete="off"
          placeholder="Найти или ввести модель"
          value={value}
          onClick={show}
          onFocus={show}
          onChange={(event) => {
            const text = event.target.value;
            onChange(text);
            setQuery(text);
            setActive("");
            setOpen(true);
          }}
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing) return;
            if (event.key === "Escape" && open) {
              event.preventDefault();
              event.stopPropagation();
              setOpen(false);
            } else if (event.key === "Enter" && open) {
              event.preventDefault();
              if (index >= 0) select(active);
              else setOpen(false);
            } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
              event.preventDefault();
              if (!open) return show();
              const next =
                event.key === "ArrowDown"
                  ? Math.min(index + 1, matches.length - 1)
                  : index < 0
                    ? matches.length - 1
                    : Math.max(0, index - 1);
              setActive(matches[next] || "");
              list.current?.children[next]?.scrollIntoView({ block: "nearest" });
            }
          }}
        />
        {open && (
          <div
            className="editor-reference-options"
            id={listId}
            ref={list}
            role="listbox"
            aria-label="Модели Ozon"
          >
            {matches.map((model, i) => (
              <button
                key={model}
                type="button"
                role="option"
                id={listId + "-" + i}
                tabIndex={-1}
                aria-selected={value === model}
                data-active={active === model || undefined}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => select(model)}
              >
                {model}
              </button>
            ))}
            {!matches.length && (
              <p>{message || "Совпадений нет. Можно оставить введённое название."}</p>
            )}
          </div>
        )}
      </div>
      {message && (!open || matches.length > 0) && (
        <span className="editor-secondary" role="status">
          {message}
        </span>
      )}
      {failed && (
        <button type="button" className="admin-action" onClick={start}>
          Повторить загрузку моделей
        </button>
      )}
    </div>
  );
}
