import { useEffect, useState } from "react";
import { readDraftMedia, type DraftMedia, type ProductCreationDraft } from "./productCreationDraft";

function GalleryPreview({ photo }: { photo: DraftMedia }) {
  const [localUrl, setUrl] = useState("");
  const url = photo.source || localUrl;
  useEffect(() => {
    if (photo.source) return;
    let active = true;
    let objectURL = "";
    void readDraftMedia(photo.id)
      .then((blob) => {
        if (blob && active) {
          objectURL = URL.createObjectURL(blob);
          setUrl(objectURL);
        }
      })
      .catch(() => {});
    return () => {
      active = false;
      if (objectURL) URL.revokeObjectURL(objectURL);
    };
  }, [photo.id, photo.source]);
  return (
    <li>
      {url && <img src={url} alt={photo.name} width={64} height={64} loading="lazy" />} {photo.name}
    </li>
  );
}

export function EditorDraftRecovery({
  storageKey,
  current,

  restore,
}: {
  storageKey: string;
  current: ProductCreationDraft;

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
                    {label} в черновике · {draft[field]}
                  </p>
                  <p>В текущей форме · {current[field] || "Пусто"}</p>
                  <button type="button" onClick={() => restore({ [field]: draft[field] })}>
                    Перенести {label.toLowerCase()} в форму
                  </button>
                </div>
              ))}
              {(draft.variants || []).map((old) => {
                const now = current.variants?.find(
                  (row) => old.serverId && row.serverId === old.serverId,
                );
                if (!now) return null;
                return (["wb", "ozon"] as const).map((channel) => {
                  const prior = old.marketplace[channel].content;
                  const present = now.marketplace[channel].content;
                  return (["name", "description"] as const).map((field) => {
                    const value = prior?.[field];
                    if (value === undefined || value === present?.[field]) return null;
                    const label = `${field === "name" ? "Название" : "Описание"} · ${channel === "wb" ? "Wildberries" : "Ozon"} · ${now.label}`;
                    return (
                      <section key={label}>
                        <h4>{label}</h4>
                        <p>В текущей форме · {present?.[field] || "Пусто"}</p>
                        <p>В черновике · {value || "Пусто"}</p>
                        <button
                          type="button"
                          onClick={() =>
                            restore({
                              variants: current.variants?.map((row) =>
                                row === now
                                  ? {
                                      ...row,
                                      marketplaceInitialized: true,
                                      marketplace: {
                                        ...row.marketplace,
                                        [channel]: {
                                          ...row.marketplace[channel],
                                          content: {
                                            ...row.marketplace[channel].content,
                                            [field]: value,
                                          },
                                        },
                                      },
                                    }
                                  : row,
                              ),
                            })
                          }
                        >
                          Перенести в форму
                        </button>
                      </section>
                    );
                  });
                });
              })}
              {[
                {
                  name: "Фото товара",
                  old: draft.media,
                  now: current.media,
                  apply: () => restore({ media: draft.media, cover: draft.cover }),
                },
                ...(draft.variants || []).flatMap((old) => {
                  const now = current.variants?.find(
                    (row) => old.serverId && row.serverId === old.serverId,
                  );
                  if (!now) return [];
                  return [
                    {
                      name: `Фото варианта ${now.label}`,
                      old: old.media || [],
                      now: now.media || [],
                      apply: () =>
                        restore({
                          variants: current.variants?.map((row) =>
                            row === now
                              ? {
                                  ...row,
                                  media: old.media || [],
                                  mediaCustomized: true,
                                  mediaInitialized: true,
                                }
                              : row,
                          ),
                        }),
                    },
                  ];
                }),
              ]
                .filter(
                  (group) =>
                    JSON.stringify(group.old.map((p) => p.id)) !==
                    JSON.stringify(group.now.map((p) => p.id)),
                )
                .map((group) => (
                  <details key={group.name}>
                    <summary>{group.name}</summary>
                    <p>В текущей форме</p>
                    <ol>
                      {group.now.map((photo) => (
                        <GalleryPreview key={photo.id} photo={photo} />
                      ))}
                    </ol>
                    <p>В сохранённом черновике</p>
                    <ol>
                      {group.old.map((photo) => (
                        <GalleryPreview key={photo.id} photo={photo} />
                      ))}
                    </ol>
                    <button type="button" onClick={group.apply}>
                      Перенести порядок и состав из черновика
                    </button>
                  </details>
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
