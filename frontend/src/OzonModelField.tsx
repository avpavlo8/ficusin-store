import { useEffect, useId, useState } from "react";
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
  return (
    <div>
      <label>
        Название модели *
        <input
          list={listId}
          value={value}
          onFocus={() => {
            if (!load) start();
          }}
          onChange={(event) => onChange(event.target.value)}
        />
      </label>
      <datalist id={listId}>
        {options.map((name) => (
          <option key={name} value={name} />
        ))}
      </datalist>
      {message && (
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
