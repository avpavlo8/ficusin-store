import { useEffect, useState } from "react";
import { api } from "./adminShared";
import type { ProcurementOrderLine } from "./adminTypes";
import { formatOrderUnitPrice, useProcurementDialog } from "./procurementUX";
import type { ChannelCategory } from "./catalogEditorChannels";

type Location = { category: string; folder: string };
type References = { categories: ChannelCategory[]; folders: ChannelCategory[] };

export default function ProcurementQuickCard({
  line,
  currency,
  exchangeRate,
  defaults,
  onClose,
  onSaved,
}: {
  line: ProcurementOrderLine;
  currency: string;
  exchangeRate: number;
  defaults: Location;
  onClose: () => void;
  onSaved: (location?: Location) => void;
}) {
  const [creationId] = useState(() => crypto.randomUUID());
  const invoiceName = line.invoiceRawName || line.matchAlias?.rawName || line.rawName;
  const [name, setName] = useState(invoiceName);
  const [pot, setPot] = useState(
    String(line.invoicePotDiameterCm ?? line.matchAlias?.potDiameterCm ?? ""),
  );
  const [height, setHeight] = useState(
    String(line.invoiceHeightCm ?? line.matchAlias?.heightCm ?? ""),
  );
  const rate = currency === "RUB" ? 1 : exchangeRate;
  const initialPrice =
    line.proposedRetailRub || (rate > 0 ? Math.round(line.unitPrice * rate * 100) / 100 : 0);
  const [price, setPrice] = useState(initialPrice > 0 ? String(initialPrice) : "");
  const [refs, setRefs] = useState<References>();
  const [location, setLocation] = useState(defaults);
  const [attempt, setAttempt] = useState(0);
  const [refError, setRefError] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const close = () => {
    if (!saving) onClose();
  };
  const panel = useProcurementDialog(close);
  useEffect(() => {
    if (line.sabyId) return;
    const controller = new AbortController();
    api<References>("/api/v1/admin/catalog-editor/references?channel=saby", {
      signal: controller.signal,
    })
      .then((result) => {
        if (controller.signal.aborted) return;
        setRefs(result);
        const pick = (items: ChannelCategory[], id: string) =>
          items.find((item) => item.id === id)?.id || (items.length === 1 ? items[0].id : "");
        setLocation({
          category: pick(result.categories, defaults.category),
          folder: pick(result.folders, defaults.folder),
        });
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setRefError(cause.message);
      });
    return () => controller.abort();
  }, [line.sabyId, defaults, attempt]);
  const category = refs?.categories.find((item) => item.id === location.category);
  const folder = refs?.folders.find((item) => item.id === location.folder);
  const save = async () => {
    if (saving || !name.trim() || (!line.sabyId && (!category || !folder))) return;
    setSaving(true);
    setError("");
    try {
      await api("/api/v1/admin/products", {
        method: "POST",
        body: JSON.stringify({
          creationId,
          name: name.trim(),
          priceMinor: Math.round(Number(price) * 100),
          variantAttributes: {
            ...(pot && { pot_diameter_cm: Number(pot) }),
            ...(height && { height_cm: Number(height) }),
          },
          invoice: { lineId: line.id, category, folder },
        }),
      });
      onSaved(line.sabyId ? undefined : location);
    } catch (cause) {
      setError((cause as Error).message);
      setSaving(false);
    }
  };
  return (
    <>
      <button
        tabIndex={-1}
        aria-label="Закрыть создание карточки"
        className="admin-dialog-backdrop procurement-match-backdrop"
        onClick={close}
        disabled={saving}
      />
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="invoice-card-title"
        ref={panel}
        className="admin-dialog procurement-match-dialog"
      >
        <header>
          <h2 id="invoice-card-title">Создать карточку</h2>
          <button type="button" aria-label="Закрыть" onClick={close} disabled={saving}>
            ×
          </button>
        </header>
        <p>
          В инвойсе · <strong>{invoiceName}</strong> · {formatOrderUnitPrice(line.unitPrice)}{" "}
          {currency} за шт.
        </p>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          <fieldset disabled={saving} className="procurement-quick-card-fields admin-form-grid">
            <label className="wide">
              Название на сайте
              <input required value={name} onChange={(event) => setName(event.target.value)} />
            </label>
            <label>
              Диаметр горшка, см
              <input
                type="number"
                step="any"
                min="0.01"
                max="500"
                value={pot}
                onChange={(event) => setPot(event.target.value)}
              />
            </label>
            <label>
              Высота растения, см
              <input
                type="number"
                step="any"
                min="0.01"
                max="3000"
                value={height}
                onChange={(event) => setHeight(event.target.value)}
              />
            </label>
            <label className="wide">
              Цена карточки, ₽
              <input
                required
                type="number"
                step="0.01"
                min="0.01"
                value={price}
                onChange={(event) => setPrice(event.target.value)}
              />
              <small>
                {line.proposedRetailRub
                  ? "Из расчёта розничной цены закупки."
                  : rate > 0 && currency !== "RUB"
                    ? `Цена инвойса по курсу закупки · ${rate} ₽ за 1 ${currency}.`
                    : "Начальная цена сайта и СБИС."}
              </small>
            </label>
            {line.sabyId ? (
              <p className="wide">Свяжем с товаром СБИС {line.sabyCode || line.sabyId}.</p>
            ) : refs ? (
              <>
                <label>
                  Категория СБИС
                  <select
                    required
                    value={location.category}
                    onChange={(e) => setLocation({ ...location, category: e.target.value })}
                  >
                    <option value="">Выберите категорию</option>
                    {refs.categories.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  Раздел СБИС
                  <select
                    required
                    value={location.folder}
                    onChange={(e) => setLocation({ ...location, folder: e.target.value })}
                  >
                    <option value="">Выберите раздел</option>
                    {refs.folders.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.name}
                      </option>
                    ))}
                  </select>
                </label>
              </>
            ) : (
              !refError && <p role="status">Загружаем справочники СБИС…</p>
            )}
          </fieldset>
          {(refError || (refs && (!refs.categories.length || !refs.folders.length))) && (
            <p role="alert">
              {refError || "В справочнике СБИС нет категорий или разделов."}{" "}
              <button
                type="button"
                onClick={() => {
                  setRefs(undefined);
                  setRefError("");
                  setAttempt((n) => n + 1);
                }}
              >
                Обновить справочники
              </button>
            </p>
          )}
          {error && (
            <p role="alert" className="procurement-warning">
              {error}
            </p>
          )}
          <p>
            На сайте сохранится черновик.{" "}
            {line.sabyId
              ? "Связь со СБИС будет проверена."
              : "Создание в СБИС будет отправлено в очередь."}
          </p>
          <div className="dialog-actions">
            <button type="button" onClick={close} disabled={saving}>
              Отмена
            </button>
            <button
              type="submit"
              className="admin-primary"
              disabled={saving || !name.trim() || (!line.sabyId && (!category || !folder))}
            >
              {saving ? "Сохраняем…" : "Сохранить"}
            </button>
          </div>
        </form>
      </div>
    </>
  );
}
