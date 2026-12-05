import { useEffect, useEffectEvent, useState } from "react";
import { lookupMarketplaceArticle } from "./lookupMarketplaceArticle";
import { PhotoPreview } from "./ProductPhotoGallery";
import { saveDraftMedia, type DraftMedia } from "./productCreationDraft";
import {
  galleryLimits,
  galleryPhoto,
  galleryPhotoRef,
  gallerySnapshot,
  type GalleryBase,
  type ChannelGallery,
} from "./marketplaceGallery";

export type MarketplacePhotoProps = {
  sitePhotos: DraftMedia[];
  defaultPhotos?: DraftMedia[];
  productId?: number;
  variantId?: number;
  onPhotoBusy: (busy: boolean) => void;
};

export function MarketplacePhotoGallery({
  channel,
  value,
  existing,
  article,
  expectedID,
  productId,
  variantId,
  sitePhotos,
  defaultPhotos,
  onPhotoBusy,
  onChange,
}: MarketplacePhotoProps & {
  channel: keyof typeof galleryLimits;
  value: ChannelGallery;
  existing: boolean;
  article: string;
  expectedID?: string;
  onChange: (change: ChannelGallery) => void;
}) {
  const title = { wb: "Wildberries", ozon: "Ozon", flowwow: "Flowwow" }[channel];
  const [error, setError] = useState("");
  const limit = galleryLimits[channel];
  const site = sitePhotos.filter((p) => p.type.startsWith("image/"));
  const [open, setOpen] = useState(false);
  const [source, setSource] = useState<GalleryBase>();
  const [readError, setReadError] = useState("");
  const [read, setRead] = useState({ revision: 0, restore: false });
  const restore = useEffectEvent((snapshot: GalleryBase) =>
    onChange({ gallery: [...snapshot.photos], galleryBase: snapshot, galleryEdited: true }),
  );
  function reload(restoreChoice: boolean) {
    setSource(undefined);
    setReadError("");
    setRead((previous) => ({ revision: previous.revision + 1, restore: restoreChoice }));
  }
  useEffect(() => {
    if (!open || !existing || !article) return;
    const controller = new AbortController();
    void lookupMarketplaceArticle(channel, article, productId, variantId, controller.signal)
      .then((card) => {
        if (controller.signal.aborted) return;
        const snapshot = card && gallerySnapshot(card);
        if (!snapshot || (expectedID && expectedID !== snapshot.productId))
          throw new Error("Площадка не подтвердила полную галерею этой карточки.");
        if (read.restore) restore(snapshot);
        setSource(snapshot);
        setReadError("");
      })
      .catch((e: Error) => {
        if (!controller.signal.aborted) {
          setSource(undefined);
          setReadError(e.message);
        }
      });
    return () => controller.abort();
  }, [open, existing, article, expectedID, productId, variantId, channel, read]);
  const siteSelection = [
    ...new Set(
      (defaultPhotos || site).filter((p) => p.type.startsWith("image/")).map(galleryPhotoRef),
    ),
  ];
  const photos =
    existing && !value.galleryEdited
      ? (source?.photos ?? [])
      : (value.gallery ?? (channel === "flowwow" ? siteSelection.slice(0, limit) : siteSelection));
  const locked = existing && (!source || !!readError);
  const stale =
    existing &&
    value.galleryEdited &&
    source &&
    (value.galleryBase?.productId !== source.productId ||
      value.galleryBase?.offerId !== source.offerId ||
      JSON.stringify(value.galleryBase?.photos) !== JSON.stringify(source.photos));

  function change(next: string[]) {
    setError("");
    onChange({
      gallery: next,
      galleryEdited: true,
      galleryBase: existing
        ? value.galleryEdited
          ? (value.galleryBase ?? source)
          : source
        : undefined,
    });
  }
  function move(index: number, to: number) {
    const next = [...photos];
    const [photo] = next.splice(index, 1);
    next.splice(to, 0, photo);
    change(next);
  }
  async function addFiles(files: File[]) {
    if (!files.length) return;
    if (files.length + photos.length > limit) {
      setError(`Для ${title} можно выбрать до ${limit} фотографий.`);
      return;
    }
    if (files.some((file) => !file.type.startsWith("image/"))) {
      setError("Выберите файлы изображений.");
      return;
    }
    onPhotoBusy(true);
    try {
      const additions: string[] = [];
      for (const file of files) {
        const id = crypto.randomUUID();
        await saveDraftMedia(id, file);
        additions.push(galleryPhotoRef({ id, name: file.name, type: file.type }));
      }
      change([...photos, ...additions]);
    } catch {
      setError("Не удалось сохранить фотографии в черновике. Повторите загрузку.");
    } finally {
      onPhotoBusy(false);
    }
  }
  return (
    <details
      className="marketplace-gallery"
      onToggle={(e) => {
        const expanded = e.currentTarget.open;
        setOpen(expanded);
        if (!expanded) {
          setSource(undefined);
          setReadError("");
          setRead((previous) => ({ ...previous, restore: false }));
        }
      }}
    >
      <summary>
        Фотографии {title}
        {!locked && (
          <span>
            {" "}
            · {photos.length} из {limit}
          </span>
        )}
      </summary>
      {!open ? null : locked ? (
        <p className="editor-secondary" role="status">
          {readError ? (
            <>
              {readError}{" "}
              <button
                type="button"
                className="admin-action"
                onClick={() => {
                  reload(read.restore);
                }}
              >
                Повторить загрузку
              </button>
            </>
          ) : (
            "Загружаем фотографии с площадки…"
          )}
        </p>
      ) : (
        <>
          {existing && value.galleryEdited && (
            <div>
              {stale && (
                <p role="alert">
                  Фотографии карточки на {title} изменились. Перечитайте их перед выбором.
                </p>
              )}
              <button type="button" className="admin-action" onClick={() => reload(true)}>
                Сбросить выбор и перечитать фото
              </button>
            </div>
          )}
          <fieldset className="marketplace-gallery-controls" disabled={!!stale}>
            {!photos.length && (
              <p className="editor-secondary">Добавьте хотя бы одну фотографию.</p>
            )}
            {photos.length > limit && (
              <p role="alert">
                Выберите до {limit} фотографий.{" "}
                <button
                  className="admin-action"
                  type="button"
                  onClick={() => change(photos.slice(0, limit))}
                >
                  Оставить первые {limit}
                </button>
              </p>
            )}
            <ol className="marketplace-gallery-list">
              {photos.map((ref, index) => (
                <li key={ref + "-" + index}>
                  <div className="marketplace-gallery-thumbnail">
                    <PhotoPreview item={galleryPhoto(ref, index)} />
                  </div>
                  <div>
                    <strong>{index === 0 ? "Обложка" : `Фото ${index + 1}`}</strong>
                    <div className="marketplace-gallery-actions">
                      {index > 0 && (
                        <button
                          type="button"
                          className="admin-action"
                          onClick={() => move(index, 0)}
                          aria-label={`Сделать фото ${index + 1} обложкой ${title}`}
                        >
                          На обложку
                        </button>
                      )}
                      <button
                        type="button"
                        className="admin-action"
                        disabled={index === 0}
                        onClick={() => move(index, index - 1)}
                        aria-label={`Переместить фото ${index + 1} раньше`}
                      >
                        Раньше
                      </button>
                      <button
                        type="button"
                        className="admin-action"
                        disabled={index === photos.length - 1}
                        onClick={() => move(index, index + 1)}
                        aria-label={`Переместить фото ${index + 1} позже`}
                      >
                        Позже
                      </button>
                      <button
                        type="button"
                        className="admin-action"
                        aria-label={`Убрать фото ${index + 1} из ${title}`}
                        onClick={() => change(photos.filter((_, i) => i !== index))}
                      >
                        Убрать
                      </button>
                    </div>
                  </div>
                </li>
              ))}
            </ol>
            <details className="marketplace-gallery-site">
              <summary>Добавить с сайта</summary>
              {site.length ? (
                <div className="marketplace-gallery-choices">
                  {site.map((item, index) => {
                    const ref = galleryPhotoRef(item),
                      selected = photos.includes(ref);
                    return (
                      <button
                        type="button"
                        key={item.id}
                        disabled={selected || photos.length >= limit}
                        aria-label={`Добавить фото сайта ${index + 1} в ${title}`}
                        onClick={() => change([...photos, ref])}
                      >
                        <div className="marketplace-gallery-thumbnail">
                          <PhotoPreview item={item} />
                        </div>
                        <span>{selected ? "Добавлено" : `Фото ${index + 1}`}</span>
                      </button>
                    );
                  })}
                </div>
              ) : (
                <p className="editor-secondary">У этого размера на сайте пока нет фотографий.</p>
              )}
            </details>
            <label className="admin-upload-button">
              <span>Загрузить для {title}</span>
              <input
                aria-label={`Загрузить фото для ${title}`}
                type="file"
                multiple
                accept="image/*"
                disabled={photos.length >= limit}
                onChange={(e) => {
                  void addFiles(Array.from(e.target.files || []));
                  e.target.value = "";
                }}
              />
            </label>
          </fieldset>
          {error && <p role="alert">{error}</p>}
        </>
      )}
    </details>
  );
}
