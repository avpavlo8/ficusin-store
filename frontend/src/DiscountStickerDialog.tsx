import { useState } from "react";
import { Dialog } from "./adminShared";
import { downloadDiscountSticker } from "./discountSticker";

export function DiscountStickerDialog({ onClose }: { onClose: () => void }) {
  const [discount, setDiscount] = useState("20");
  const [error, setError] = useState("");
  const value = Number(discount);
  const valid = discount.trim() !== "" && Number.isInteger(value) && value >= 1 && value <= 100;
  return (
    <Dialog title="Создать стикер" className="return-confirm-dialog" onClose={onClose}>
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (!valid) return;
          try {
            downloadDiscountSticker(value);
            setError("");
          } catch {
            setError("Не удалось скачать стикер. Попробуйте ещё раз.");
          }
        }}
      >
        <label>
          Размер скидки, %
          <input
            type="number"
            inputMode="numeric"
            min="1"
            max="100"
            step="1"
            required
            value={discount}
            aria-describedby="discount-sticker-help"
            aria-invalid={!valid}
            onChange={(event) => {
              setDiscount(event.target.value);
              setError("");
            }}
          />
        </label>
        <p id="discount-sticker-help">
          Целое число от 1 до 100. PDF 58 × 40 мм с крупной надписью{" "}
          {valid ? `«−${value}%»` : "скидки"}. Печатайте в масштабе 100%.
        </p>
        {error && (
          <p role="alert" className="return-inline-error">
            {error}
          </p>
        )}
        <footer>
          <button type="button" onClick={onClose}>
            Отмена
          </button>
          <button type="submit" className="returns-action" disabled={!valid}>
            Скачать
          </button>
        </footer>
      </form>
    </Dialog>
  );
}
