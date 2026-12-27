import { useEffect, useId, useRef, useState } from "react";

type SuggestionResult = { key: string; suggestions: string[] };

export function CourierAddressField({
  name = "cdekCourierAddress",
  city,
  value,
  error,
  onChange,
}: {
  name?: string;
  city: string;
  value: string;
  error: string;
  onChange: (address: string) => void;
}) {
  const [result, setResult] = useState<SuggestionResult | null>(null);
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState("");
  const inputId = useId();
  const input = useRef<HTMLInputElement>(null);
  const suggestionsId = useId();
  const errorId = useId();
  const query = value.trim();
  const key = new URLSearchParams({ city, q: query }).toString();

  useEffect(() => {
    if (!open || query.length < 3 || query === selected) return;
    const controller = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        const response = await fetch(`/api/v1/address/suggest?${key}`, {
          signal: controller.signal,
        });
        if (!response.ok) return;
        const data = (await response.json()) as { suggestions?: string[] };
        if (!controller.signal.aborted) {
          setResult({ key, suggestions: data.suggestions ?? [] });
        }
      } catch {
        // The customer can enter an address manually.
      }
    }, 350);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [key, open, query, selected]);

  const suggestions = open && query !== selected && result?.key === key ? result.suggestions : [];

  return (
    <div
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
      }}
      onKeyDown={(event) => {
        if (event.key === "Escape" && suggestions.length) {
          event.preventDefault();
          input.current?.focus();
          setOpen(false);
        }
      }}
    >
      <label htmlFor={inputId}>
        {name === "expressAddress" ? "Рязань · улица и дом" : "Адрес доставки"}
        <input
          ref={input}
          id={inputId}
          name={name}
          autoComplete="address-line1"
          placeholder="Улица и дом"
          required
          maxLength={200}
          value={value}
          aria-invalid={!!error}
          aria-describedby={error ? errorId : undefined}
          aria-controls={suggestions.length ? suggestionsId : undefined}
          onFocus={() => setOpen(true)}
          onChange={(event) => {
            setOpen(true);
            setSelected("");
            onChange(event.currentTarget.value);
          }}
        />
      </label>
      {suggestions.length > 0 && (
        <div
          className="cdek-suggestions"
          role="group"
          id={suggestionsId}
          aria-label="Подсказки адреса"
        >
          {suggestions.map((address) => (
            <button
              type="button"
              key={address}
              onPointerDown={(event) => event.preventDefault()}
              onClick={() => {
                setSelected(address);
                onChange(address);
                input.current?.focus();
                setOpen(false);
              }}
            >
              {address}
            </button>
          ))}
        </div>
      )}
      {error && (
        <small className="field-error" id={errorId} role="status">
          {error}
        </small>
      )}
    </div>
  );
}
