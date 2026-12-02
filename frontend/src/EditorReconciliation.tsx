import { useState } from "react";
import { api } from "./adminShared";

type Difference = {
  field: string;
  label: string;
  expected: string;
  actual: string;
  status: string;
  note?: string;
  action?: "adopt" | "send";
};
type View = { version: string; remoteId: string; fields: Difference[] };
const names: Record<string, string> = {
  saby: "СБИС",
  wb: "Wildberries",
  ozon: "Ozon",
  flowwow: "Flowwow",
};

function Value({ value, photo }: { value: string; photo: boolean }) {
  if (!value) return <>—</>;
  if (photo && value.startsWith("https://"))
    return (
      <a href={value} target="_blank" rel="noreferrer">
        Открыть фото
      </a>
    );
  return <span style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>{value}</span>;
}
export function EditorReconciliation({
  productId,
  variantId,
  channels,
  manage,
}: {
  productId: number;
  variantId: number;
  channels: string[];
  manage: boolean;
}) {
  const [channel, setChannel] = useState(channels[0] || "");
  const [view, setView] = useState<View | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const path = `/api/v1/admin/products/${productId}/reconcile/${channel}?variantId=${variantId}`;
  async function compare() {
    setBusy(true);
    setMessage("");
    setView(null);
    try {
      setView(await api<View>(path));
    } catch (e) {
      setMessage((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  async function repair(field: Difference) {
    if (!view || busy) return;
    setBusy(true);
    setMessage("");
    try {
      await api(path, {
        method: "POST",
        body: JSON.stringify({ version: view.version, field: field.field }),
      });
      setMessage(
        field.action === "adopt"
          ? "Поле сохранено в настройках площадки. Откройте редактор заново перед дальнейшими правками."
          : "Поле отправлено. Повторите сверку после обработки на площадке.",
      );
    } catch (e) {
      setMessage((e as Error).message);
    } finally {
      setBusy(false);
      setView(null);
    }
  }
  if (!channels.length) return null;
  return (
    <section aria-label="Сверка с площадкой">
      <label>
        Площадка для сверки
        <select
          disabled={busy}
          value={channel}
          onChange={(e) => {
            setChannel(e.target.value);
            setView(null);
            setMessage("");
          }}
        >
          {channels.map((c) => (
            <option key={c} value={c}>
              {names[c]}
            </option>
          ))}
        </select>
      </label>
      <button type="button" className="admin-action" disabled={busy} onClick={() => void compare()}>
        {busy ? "Идёт проверка…" : "Сверить с площадкой"}
      </button>
      {message && <p role="status">{message}</p>}
      {view && (
        <>
          <h3>
            {names[channel]} · карточка {view.remoteId}
          </h3>
          {view.fields.every((f) => f.status === "equal") && <p>Проверенные поля совпадают.</p>}
          {view.fields.map((f) => (
            <details key={f.field} open={f.status === "different" || f.status === "unknown"}>
              <summary>
                {f.label} ·{" "}
                {
                  {
                    equal: "совпадает",
                    different: "расхождение",
                    unknown: "не удалось проверить",
                    remote: "только на площадке",
                  }[f.status]
                }
              </summary>
              <p>
                В каталоге ·{" "}
                <Value
                  value={f.expected}
                  photo={f.field.includes("photo") || f.field.startsWith("remote-")}
                />
              </p>
              <p>
                На площадке ·{" "}
                <Value
                  value={f.actual}
                  photo={f.field.includes("photo") || f.field.startsWith("remote-")}
                />
              </p>
              {f.note && <p>{f.note}</p>}
              {manage && f.action && (
                <button
                  type="button"
                  className="admin-action"
                  disabled={busy}
                  onClick={() => void repair(f)}
                >
                  {f.action === "adopt" ? "Принять значение площадки" : "Отправить только это поле"}
                </button>
              )}
            </details>
          ))}
        </>
      )}
    </section>
  );
}
