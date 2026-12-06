import { useEffect, useId, useRef, useState } from "react";
import { api } from "./adminShared";
import { flattenCategories, type ChannelCategory } from "./catalogEditorChannels";
export function ChannelReferencePicker({
  label,
  ariaLabel,
  value,
  onChange,
  channel,
  items,
  disabled,
  required,
}: {
  label: string;
  ariaLabel?: string;
  value: ChannelCategory;
  onChange: (v: ChannelCategory) => void;
  disabled?: boolean;
  required?: boolean;
} & (
  | { channel: "ozon" | "wb" | "saby"; items?: ChannelCategory[] }
  | { channel: "flowwow"; items: ChannelCategory[] }
)) {
  const [open, setOpen] = useState(false),
    [query, setQuery] = useState(""),
    [options, setOptions] = useState<ChannelCategory[]>(items || []),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const listId = useId();
  const inputId = useId();
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const close = (e: PointerEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", close);
    return () => document.removeEventListener("pointerdown", close);
  }, []);
  const load = () => {
    setOpen(true);
    setQuery("");
    if (items || options.length || busy) return;
    setBusy(true);
    setError("");
    api<{ data: unknown }>(
      `/api/v1/admin/catalog-editor/references?channel=${channel}&kind=categories`,
    )
      .then((r) => setOptions(flattenCategories(channel === "wb" ? "wb" : "ozon", r.data)))
      .catch((e) => setError(e.message))
      .finally(() => setBusy(false));
  };
  useEffect(() => {
    if (channel !== "wb" || !open || query.trim().length < 2) return;
    let active = true;
    const timer = setTimeout(() => {
      api<{ data: unknown }>(
        `/api/v1/admin/catalog-editor/references?channel=wb&kind=categories&q=${encodeURIComponent(query.trim())}`,
      )
        .then((r) => {
          if (active) {
            setOptions(flattenCategories("wb", r.data));
            setError("");
          }
        })
        .catch((e) => {
          if (active) setError(e.message);
        });
    }, 350);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [channel, open, query]);
  const normalize = (text: string) => text.toLocaleLowerCase("ru").replaceAll("ё", "е").trim();
  const words = normalize(query).split(/\s+/);
  const available = (items || options).filter((option) =>
    words.every((word) => normalize(option.name).includes(word)),
  );
  const inputRef = useRef<HTMLInputElement>(null);
  const choose = (option: ChannelCategory) => {
    onChange(option);
    inputRef.current?.focus();
    setOpen(false);
  };
  return (
    <div className="editor-reference-label">
      <label htmlFor={inputId}>{label}</label>
      <div
        className="editor-reference-picker"
        ref={root}
        onBlur={(event) => {
          if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget))
            setOpen(false);
        }}
      >
        <input
          aria-label={ariaLabel || label}
          id={inputId}
          ref={inputRef}
          disabled={disabled}
          aria-required={required}
          aria-controls={open ? listId : undefined}
          aria-autocomplete="list"
          autoComplete="off"
          role="combobox"
          aria-expanded={open}
          value={open ? query : value.name}
          placeholder={channel === "flowwow" ? "Найти подкатегорию" : "Выбрать из справочника"}
          onFocus={load}
          onClick={() => {
            if (!open) load();
          }}
          onChange={(e) => {
            setQuery(e.target.value);
            setOpen(true);
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape" && open) {
              e.preventDefault();
              e.stopPropagation();
              setOpen(false);
            }
            if (e.key === "ArrowDown") {
              e.preventDefault();
              if (open)
                root.current?.querySelector<HTMLButtonElement>("[data-reference-option]")?.focus();
              else load();
            }
            if (e.key === "Enter" && open) {
              e.preventDefault();
              if (available.length === 1) choose(available[0]);
            }
          }}
        />
        {open && (
          <div
            className="editor-reference-options"
            id={listId}
            role={channel === "flowwow" ? "listbox" : undefined}
            aria-label={channel === "flowwow" ? "Найденные подкатегории Flowwow" : undefined}
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                event.preventDefault();
                event.stopPropagation();
                inputRef.current?.focus();
                setOpen(false);
              }
              if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                event.preventDefault();
                const options = Array.from(
                  event.currentTarget.querySelectorAll<HTMLButtonElement>(
                    "[data-reference-option]",
                  ),
                );
                const index = options.indexOf(document.activeElement as HTMLButtonElement);
                options[
                  Math.max(
                    0,
                    Math.min(options.length - 1, index + (event.key === "ArrowDown" ? 1 : -1)),
                  )
                ]?.focus();
              }
            }}
          >
            {busy ? (
              <p>Загружаем…</p>
            ) : error ? (
              <p role="status">
                {error}
                <button type="button" className="admin-action" onClick={load}>
                  Повторить
                </button>
              </p>
            ) : available.length ? (
              available.slice(0, 100).map((o) => (
                <button
                  type="button"
                  key={`${o.id}:${o.typeId || ""}`}
                  role={channel === "flowwow" ? "option" : undefined}
                  data-reference-option=""
                  onMouseDown={(event) => event.preventDefault()}
                  aria-selected={channel === "flowwow" ? o.id === value.id : undefined}
                  onClick={() => choose(o)}
                >
                  {o.name}
                  {o.id === value.id && o.typeId === value.typeId ? " ✓" : ""}
                </button>
              ))
            ) : (
              <p>Нет доступных значений</p>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
