import { CatalogChannel } from "./CatalogChannel";
import { useEffect, useRef } from "react";

export type EditorPricePreview = {
  fingerprint: string;
  warnings?: string[];
  prices: {
    variantId: number;
    channel: "wb" | "wildberries" | "ozon" | "flowwow";
    previousMinor: number;
    nextMinor: number;
  }[];
};

const money = new Intl.NumberFormat("ru-RU", { style: "currency", currency: "RUB" });

export function EditorPriceConfirmation({
  preview,
  labels,
  onCancel,
  onConfirm,
}: {
  preview: EditorPricePreview;
  labels: Map<number, string>;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);
  return (
    <dialog
      ref={ref}
      className="editor-price-confirmation"
      aria-labelledby="editor-price-title"
      onCancel={(event) => {
        event.preventDefault();
        onCancel();
      }}
    >
      <h2 id="editor-price-title">Изменение цен продавца</h2>
      <table>
        <thead>
          <tr>
            <th>Вариант</th>
            <th>Площадка</th>
            <th scope="col">Было</th>
            <th scope="col">Станет</th>
          </tr>
        </thead>
        <tbody>
          {preview.prices.map((row) => (
            <tr key={row.variantId + ":" + row.channel}>
              <td>{labels.get(row.variantId)}</td>
              <td>
                <CatalogChannel channel={row.channel} withName />
              </td>
              <td className="editor-price-before">
                {row.previousMinor === 0 && (row.channel === "wb" || row.channel === "wildberries")
                  ? "Цена не установлена"
                  : money.format(row.previousMinor / 100)}
              </td>
              <td className="editor-price-after">{money.format(row.nextMinor / 100)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {preview.warnings?.map((warning) => (
        <p key={warning} role="status">
          {warning}
        </p>
      ))}
      <div className="dialog-actions">
        <button type="button" className="admin-action" onClick={onCancel}>
          Отмена
        </button>
        <button type="button" className="admin-primary" onClick={onConfirm}>
          Сохранить и отправить
        </button>
      </div>
    </dialog>
  );
}
