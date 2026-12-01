import { useEffect, useId, useRef, useState } from "react";
import { NumericInput } from "./NumericInput";
import {
  priceChannels,
  positivePriceMinor,
  type PriceChannel,
  type PriceConfirmationLine,
  type MarketplacePriceSelection,
} from "./marketplacePriceConfirmation";
import "./styles/marketplace-price-confirm.css";

const priceFormat = new Intl.NumberFormat("ru-RU", {
  style: "currency",
  currency: "RUB",
  maximumFractionDigits: 2,
});

export function MarketplacePriceConfirm({
  editor,
  lines,
  enabled,
  busy,
  error,
  onCancel,
  onConfirm,
}: {
  editor?: boolean;
  lines: PriceConfirmationLine[];
  enabled: PriceChannel[];
  busy: boolean;
  error?: string;
  onCancel: () => void;
  onConfirm: (channels: PriceChannel[], prices: MarketplacePriceSelection[]) => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const title = useId();
  const instructions = useId();
  const [selected, setSelected] = useState<PriceChannel[]>(enabled);
  const [flowwow, setFlowwow] = useState<Record<number, string>>({});
  const amount = (line: PriceConfirmationLine, channel: PriceChannel) =>
    channel === "flowwow"
      ? (flowwow[line.variantId] ?? line.amounts.flowwow)
      : line.amounts[channel];
  const missing =
    lines.some((line) =>
      selected.some((channel) => {
        const value = amount(line, channel);
        return channel in line.amounts && (editor || value) && !positivePriceMinor(value);
      }),
    ) ||
    (!editor &&
      selected.includes("flowwow") &&
      !lines.some((line) => positivePriceMinor(amount(line, "flowwow"))));
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className="marketplace-price-confirm"
      aria-modal="true"
      aria-labelledby={title}
      aria-describedby={instructions}
      aria-busy={busy}
      onCancel={(event) => {
        event.preventDefault();
        event.stopPropagation();
        if (!busy) onCancel();
      }}
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          event.stopPropagation();
          if (busy || missing || (!editor && !selected.length)) return;
          onConfirm(
            selected,
            lines.flatMap((line) => {
              const prices = selected
                .filter(
                  (channel) => channel in line.amounts && positivePriceMinor(amount(line, channel)),
                )
                .map((channel) => ({
                  channel,
                  priceMinor: positivePriceMinor(amount(line, channel)),
                  ...(channel !== "flowwow" && line.formula && { formula: true }),
                  ...(channel === "wb" &&
                    line.initialWbTargetId && {
                      initialWbTargetId: line.initialWbTargetId,
                    }),
                }));
              return prices.length
                ? [{ variantId: line.variantId, sitePriceMinor: line.sitePriceMinor, prices }]
                : [];
            }),
          );
        }}
      >
        <h2 id={title}>Подтвердить новые цены</h2>
        <p id={instructions}>
          {editor
            ? enabled.length
              ? "Цена на сайте сохранится. Выберите площадки, на которых её нужно обновить."
              : "Для изменённых вариантов доступно сохранение цены на сайте."
            : "Выберите площадки, на которые нужно отправить новые цены."}
        </p>
        <fieldset disabled={busy} aria-label="Площадки для обновления цен">
          {priceChannels
            .filter(([id]) => !editor || enabled.includes(id))
            .map(([id, name]) => (
              <label className="marketplace-price-confirm-channel" key={id}>
                <input
                  type="checkbox"
                  checked={selected.includes(id)}
                  disabled={!enabled.includes(id)}
                  onChange={({ target }) =>
                    setSelected((channels) =>
                      target.checked
                        ? [...channels, id]
                        : channels.filter((channel) => channel !== id),
                    )
                  }
                />
                {name}
                {!enabled.includes(id) && <small>Недоступно</small>}
              </label>
            ))}
        </fieldset>
        {lines.some((line) => selected.some((channel) => channel in line.amounts)) && (
          <ul className="marketplace-price-confirm-lines">
            {lines.map((line) => {
              const channels = priceChannels.filter(
                ([channel]) => selected.includes(channel) && channel in line.amounts,
              );
              if (!channels.length) return null;
              return (
                <li key={line.variantId}>
                  <strong>{line.name}</strong>
                  {channels.map(([channel, label]) =>
                    channel === "flowwow" && !editor ? (
                      <label key={channel}>
                        {label}, ₽
                        <NumericInput
                          disabled={busy}
                          min="0.01"
                          step="0.01"
                          value={amount(line, channel)}
                          placeholder="Укажите цену"
                          onChange={(event) =>
                            setFlowwow({ ...flowwow, [line.variantId]: event.target.value })
                          }
                        />
                      </label>
                    ) : (
                      <span key={channel}>
                        {label}
                        <span>
                          {positivePriceMinor(amount(line, channel))
                            ? priceFormat.format(positivePriceMinor(amount(line, channel)) / 100)
                            : "Цена не рассчитана"}
                        </span>
                      </span>
                    ),
                  )}
                </li>
              );
            })}
          </ul>
        )}
        {!editor && selected.includes("flowwow") && (
          <p>Позиции без указанной цены Flowwow пропускаются.</p>
        )}
        {missing && (
          <p role="status">
            {editor ? "Укажите цены для всех выбранных площадок." : "Проверьте цены Flowwow."}
          </p>
        )}
        {error && (
          <p className="marketplace-price-confirm-error" role="alert">
            {error}
          </p>
        )}
        <div className="marketplace-price-confirm-actions">
          <button type="button" disabled={busy} onClick={onCancel}>
            Отмена
          </button>
          <button
            className="admin-primary"
            type="submit"
            disabled={busy || missing || (!editor && !selected.length)}
          >
            {busy
              ? "Подтверждаем…"
              : editor
                ? selected.length
                  ? "Сохранить и отправить"
                  : "Сохранить на сайте"
                : "Отправить цены"}
          </button>
        </div>
      </form>
    </dialog>
  );
}
