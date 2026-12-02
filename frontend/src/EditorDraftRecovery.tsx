import { useState } from "react";
import { readDraftMedia, type ProductCreationDraft } from "./productCreationDraft";

export function EditorDraftRecovery({
  storageKey,

  restore,
}: {
  storageKey: string;

  restore: (patch: Partial<ProductCreationDraft>) => void;
}) {
  const [error, setError] = useState("");
  const [opened, setOpened] = useState(false);
  const [archives] = useState(() => {
    const result: ProductCreationDraft[] = [];
    try {
      for (let i = 0; i < localStorage.length; i++) {
        const key = localStorage.key(i);
        if (key?.startsWith(storageKey + ":conflict:"))
          result.push(JSON.parse(localStorage.getItem(key)!));
      }
    } catch {
      return null;
    }
    return result;
  });
  if (!archives) return <p role="alert">Не удалось прочитать сохранённые черновики.</p>;
  if (!archives.length) return null;
  return (
    <details onToggle={(event) => setOpened(event.currentTarget.open)}>
      <summary>Мои предыдущие черновики ({archives.length})</summary>
      {opened &&
        archives.map((draft, index) => {
          const photos = new Map(
            [
              ...draft.media,
              ...(draft.cover ? [draft.cover] : []),
              ...(draft.variants || []).flatMap((row) => row.media || []),
            ]
              .filter((photo) => !photo.source)
              .map((photo) => [photo.id, photo]),
          );
          return (
            <section key={index}>
              <h3>{new Date(draft.updatedAt).toLocaleString("ru-RU")}</h3>
              {(
                [
                  ["name", "Название"],
                  ["description", "Описание"],
                  ["care", "Уход"],
                ] as const
              ).map(([field, label]) => (
                <div key={field}>
                  <p>
                    {label} · {draft[field]}
                  </p>
                  <button type="button" onClick={() => restore({ [field]: draft[field] })}>
                    Перенести {label.toLowerCase()} в форму
                  </button>
                </div>
              ))}
              {[...photos.values()].map((photo) => (
                <button
                  type="button"
                  key={photo.id}
                  onClick={async () => {
                    try {
                      const blob = await readDraftMedia(photo.id);
                      if (!blob) throw new Error();
                      const link = document.createElement("a");
                      link.href = URL.createObjectURL(blob);
                      link.download = photo.name;
                      link.click();
                      setTimeout(() => URL.revokeObjectURL(link.href), 30000);
                    } catch {
                      setError("Не удалось прочитать файл из черновика.");
                    }
                  }}
                >
                  Скачать {photo.name}
                </button>
              ))}
              <details>
                <summary>Все данные черновика</summary>
                <pre>{JSON.stringify(draft, null, 2)}</pre>
              </details>
            </section>
          );
        })}
      {error && <p role="alert">{error}</p>}
    </details>
  );
}
