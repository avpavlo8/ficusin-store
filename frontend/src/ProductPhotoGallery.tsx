import {
  useEffect,
  useRef,
  useState,
  type ReactNode,
  type DragEvent,
  type PointerEvent,
} from "react";
import { CatalogChannel } from "./CatalogChannel";
import type { DraftMedia } from "./productCreationDraft";
import { readDraftMedia } from "./productCreationDraft";
import { galleryPhotoRef } from "./marketplaceGallery";
import { type CoverChannel, type PhotoCovers, photoChannelNames } from "./unifiedGallery";
import { moveGalleryPhoto } from "./galleryOrder";

export function PhotoPreview({ item }: { item: DraftMedia }) {
  const [small, setSmall] = useState("");
  const [url, setURL] = useState("");
  const [failed, setFailed] = useState(false);
  const [failedSource, setFailedSource] = useState("");
  useEffect(() => {
    if (item.source) return;
    let active = true;
    let objectURL = "";
    readDraftMedia(item.id)
      .then((blob) => {
        if (!active) return;
        if (!blob) {
          setFailed(true);
          return;
        }
        objectURL = URL.createObjectURL(blob);
        setURL(objectURL);
      })
      .catch(() => {
        if (active) setFailed(true);
      });
    return () => {
      active = false;
      if (objectURL) URL.revokeObjectURL(objectURL);
    };
  }, [item.id, item.source]);
  const src = item.source || url;
  const unavailable = (!src && failed) || Boolean(src && failedSource === src);
  return src && !unavailable ? (
    item.type.startsWith("video/") ? (
      <video
        src={src}
        muted
        preload="metadata"
        draggable={false}
        onError={() => setFailedSource(src)}
      />
    ) : (
      <>
        <img
          src={src}
          alt={item.name}
          draggable={false}
          onLoad={(event) => {
            const { naturalWidth: w, naturalHeight: h } = event.currentTarget;
            setSmall(Math.min(w, h) < 600 ? `${w} × ${h}` : "");
          }}
          onError={() => setFailedSource(src)}
        />
        {small && (
          <span
            className="editor-small-photo"
            title="Низкое разрешение. Для обложки выберите более крупный файл."
          >
            Мало пикселей · {small}
          </span>
        )}
      </>
    )
  ) : (
    <div className="editor-media-placeholder" role="img" aria-label={item.name}>
      {unavailable ? "Не удалось открыть файл" : "Загружаем…"}
    </div>
  );
}
function RemovePhotoIcon() {
  return (
    <svg
      width="20"
      height="20"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      aria-hidden="true"
    >
      <path d="m6 6 12 12M18 6 6 18" stroke="#fff" strokeWidth="4.5" />
      <path d="m6 6 12 12M18 6 6 18" strokeWidth="2.8" />
    </svg>
  );
}

export function ProductPhotoGallery({
  items,
  cover,
  variantLabel,
  inherited,
  marketplaceOnly,
  onScope,
  covers,
  onChannelCover,
  status,
  recovery,
  onRefresh,
  onReset,
  onApply,
  onMerge,
  busy,
  disabled = false,
  canRemove = () => true,
  error,
  onChange,
  onCover,
  onRemoveCover,
  onRemove,
  onUpload,
}: {
  items: DraftMedia[];
  cover?: DraftMedia;
  variantLabel: string;
  inherited: boolean;
  marketplaceOnly?: Set<string>;
  covers?: PhotoCovers;
  onChannelCover?: (channel: CoverChannel, ref: string) => boolean | void;
  onScope?: (item: DraftMedia, flag: boolean) => void;
  status?: string;
  recovery?: ReactNode;
  onRefresh?: () => void;
  onReset?: () => void;
  onApply?: () => void;
  onMerge?: () => void;
  busy: boolean;
  disabled?: boolean;
  canRemove?: (item: DraftMedia) => boolean;
  error: string;
  onChange: (items: DraftMedia[]) => void;
  onRemoveCover: () => void;
  onCover: (item: DraftMedia) => void;
  onRemove: (id: string) => void;
  onUpload: (files: FileList | null) => void;
}) {
  const locked = busy || disabled;
  const [dragged, setDragged] = useState<string | null>(null);
  const [over, setOver] = useState<string | null>(null);
  const [notice, setNotice] = useState("");
  const touch = useRef<{ id: string; x: number; y: number; moved: boolean } | null>(null);
  const [choosing, choose] = useState<CoverChannel | null>(null);
  const photos = items;
  const firstMarketplacePhoto = photos.find(
    (photo) =>
      photo.type.startsWith("image/") &&
      (choosing !== "flowwow" || !marketplaceOnly?.has(photo.id)),
  );
  const fixedCovers = new Set([covers?.ozon, covers?.wb]);
  const chooseCover = (ref: string) => {
    if (!choosing || locked) return;
    if (onChannelCover?.(choosing, ref) === false) return;
    setNotice("Обложка " + photoChannelNames[choosing] + " обновлена");
    choose(null);
  };
  const finish = (id: string, target: string | null) => {
    if (locked) return;
    if (target === null) {
      const photo = items.find((row) => row.id === id);
      if (photo?.type.startsWith("image/")) {
        onCover(photo);
        setNotice("Обложка карточки обновлена");
      }
      setDragged(null);
      setOver(null);
      return;
    }
    const result = moveGalleryPhoto(items, id, target);
    if (result !== items) {
      onChange(result);
      setNotice("Порядок фото обновлён");
    }
    setDragged(null);
    setOver(null);
  };
  const start = (event: DragEvent, id: string) => {
    if (locked) {
      event.preventDefault();
      return;
    }
    event.dataTransfer.setData("application/x-ficusin-photo", id);
    event.dataTransfer.effectAllowed = "move";
    setDragged(id);
  };
  const dragOver = (event: DragEvent, target: string) => {
    if (locked || !event.dataTransfer.types.includes("application/x-ficusin-photo")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    setOver(target);
  };
  const drop = (event: DragEvent, target: string | null) => {
    event.preventDefault();
    event.stopPropagation();
    const id = event.dataTransfer.getData("application/x-ficusin-photo");
    if (id) finish(id, target);
    else {
      setDragged(null);
      setOver(null);
    }
  };
  const pointerDown = (event: PointerEvent<HTMLButtonElement>, id: string) => {
    if (event.pointerType !== "touch" || locked) return;
    touch.current = { id, x: event.clientX, y: event.clientY, moved: false };
    event.currentTarget.setPointerCapture(event.pointerId);
  };
  const pointerMove = (event: PointerEvent<HTMLButtonElement>) => {
    const current = touch.current;
    if (!current) return;
    if (Math.hypot(event.clientX - current.x, event.clientY - current.y) > 8) {
      current.moved = true;
      setDragged(current.id);
      const target = document
        .elementFromPoint(event.clientX, event.clientY)
        ?.closest<HTMLElement>("[data-photo-drop]");
      setOver(target?.dataset.photoDrop || null);
    }
  };
  const pointerUp = (event: PointerEvent<HTMLButtonElement>) => {
    const current = touch.current;
    touch.current = null;
    if (!current) return;
    if (event.currentTarget.hasPointerCapture(event.pointerId))
      event.currentTarget.releasePointerCapture(event.pointerId);
    if (current.moved) {
      event.preventDefault();
      const target = document
        .elementFromPoint(event.clientX, event.clientY)
        ?.closest<HTMLElement>("[data-photo-drop]")?.dataset.photoDrop;
      if (target) finish(current.id, target === "cover" ? null : target);
      else {
        setDragged(null);
        setOver(null);
      }
    }
  };
  const cleanup = () => {
    touch.current = null;
    setDragged(null);
    setOver(null);
  };
  return (
    <aside
      id="product-media"
      tabIndex={-1}
      className="editor-gallery"
      aria-label="Фото и видео товара"
    >
      <div className="editor-gallery-heading">
        <h2>{marketplaceOnly ? "Обложка сайта" : "Обложка"}</h2>
      </div>
      <div
        className={`editor-gallery-cover${over === "cover" ? " is-drag-over" : ""}`}
        data-photo-drop="cover"
        draggable={false}
        onDragOver={(event) => dragOver(event, "cover")}
        onDragLeave={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(null);
        }}
        onDrop={(event) => drop(event, null)}
        onDragEnd={cleanup}
      >
        {cover ? (
          <>
            <PhotoPreview key={cover.id} item={cover} />
            <button
              type="button"
              className="editor-photo-delete"
              aria-label="Удалить обложку"
              draggable={false}
              disabled={locked || !canRemove(cover)}
              onDragStart={(event) => {
                event.preventDefault();
                event.stopPropagation();
              }}
              onClick={onRemoveCover}
            >
              <RemovePhotoIcon />
            </button>
          </>
        ) : (
          <div className="editor-media-placeholder">
            <svg
              width="36"
              height="36"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.3"
              aria-hidden="true"
            >
              <rect x="3" y="3" width="18" height="18" rx="3" />
              <circle cx="8" cy="8" r="1.5" />
              <path d="m3 17 5-5 4 4 4-5 5 6" />
            </svg>
            <span>
              {photos.length && marketplaceOnly
                ? "Нет фото для сайта"
                : "Перетащите сюда фото для обложки"}
            </span>
          </div>
        )}
        {over === "cover" && <span className="editor-cover-drop-label">Сделать обложкой</span>}
      </div>
      <div className="editor-gallery-heading editor-variant-photo-heading">
        <h2>Фото варианта</h2>
        <span>
          {variantLabel}
          {inherited ? " · общие фото" : ""}
        </span>
      </div>
      {onChannelCover && photos.some((item) => item.type.startsWith("image/")) && (
        <div className="editor-channel-covers" role="group" aria-labelledby="gallery-cover-label">
          <span id="gallery-cover-label">Обложки площадок</span>
          {(["ozon", "wb", "flowwow"] as const).map((channel) => {
            const index = photos.findIndex((photo) => galleryPhotoRef(photo) === covers?.[channel]);
            const label = "Обложка " + photoChannelNames[channel];
            return (
              <button
                key={channel}
                type="button"
                className="editor-cover-control"
                title={label}
                aria-label={label}
                aria-describedby={"cover-status-" + channel}
                aria-pressed={choosing === channel}
                disabled={locked}
                onClick={() => choose(choosing === channel ? null : channel)}
              >
                <CatalogChannel channel={channel} />
                <span id={"cover-status-" + channel}>
                  {index < 0 ? "Общая" : "Фото " + (index + 1)}
                </span>
              </button>
            );
          })}
          {choosing && (
            <div className="editor-cover-choice">
              <span>
                {choosing === "flowwow"
                  ? "Выберите реальное фото растения без обработки и надписей. Скрытые фото недоступны."
                  : "Выберите фото для " + photoChannelNames[choosing]}
              </span>
              <button
                type="button"
                className="admin-action"
                disabled={locked}
                onClick={() => chooseCover("")}
              >
                Как в общей галерее
              </button>
            </div>
          )}
        </div>
      )}
      {marketplaceOnly && (
        <p className="editor-secondary">
          Перечёркнутый логотип оставляет фото только на Ozon и WB. На Flowwow идут до шести видимых
          фото варианта без обложки сайта.
        </p>
      )}
      {recovery}
      {status && (
        <p role="status" className="editor-secondary">
          {status}{" "}
          {onRefresh && (
            <button type="button" className="admin-action" onClick={onRefresh}>
              Перечитать фото площадок
            </button>
          )}
        </p>
      )}
      {onApply && (
        <button type="button" className="admin-action" disabled={locked} onClick={onApply}>
          Применить общий список
        </button>
      )}
      {onMerge && (
        <button type="button" className="admin-action" onClick={onMerge}>
          Объединить с актуальными фото
        </button>
      )}
      {onReset && (
        <button type="button" className="admin-action" onClick={onReset}>
          Сбросить выбор и перечитать фото
        </button>
      )}
      <div className="editor-gallery-thumbs">
        {photos.map((item, i) => (
          <div
            key={item.id}
            className={`editor-photo-item${dragged === item.id ? " is-dragging" : ""}${over === item.id ? " is-drag-over" : ""}`}
            data-photo-drop={item.id}
            onDragOver={(event) => dragOver(event, item.id)}
            onDrop={(event) => drop(event, item.id)}
          >
            <button
              type="button"
              className="editor-photo-thumb"
              draggable={!locked && !choosing}
              aria-label={
                choosing
                  ? `Обложка ${photoChannelNames[choosing]}: фото ${i + 1}`
                  : `Фото ${i + 1}: ${item.name}. Перетащите для изменения порядка или нажмите Enter для выбора обложки`
              }
              aria-pressed={
                choosing
                  ? (covers?.[choosing] ||
                      (firstMarketplacePhoto && galleryPhotoRef(firstMarketplacePhoto))) ===
                    galleryPhotoRef(item)
                  : undefined
              }
              onClick={() => choosing && chooseCover(galleryPhotoRef(item))}
              disabled={
                locked ||
                (!!choosing && !item.type.startsWith("image/")) ||
                (choosing === "flowwow" && marketplaceOnly?.has(item.id))
              }
              onDragStart={(event) => start(event, item.id)}
              onDragEnd={cleanup}
              onPointerDown={(event) => !choosing && pointerDown(event, item.id)}
              onPointerMove={pointerMove}
              onPointerUp={pointerUp}
              onPointerCancel={cleanup}
              onKeyDown={(event) => {
                if (locked || choosing) return;
                if (event.key === "Enter" || event.key === " ") {
                  event.preventDefault();
                  finish(item.id, null);
                  return;
                }
                if (event.altKey && (event.key === "ArrowLeft" || event.key === "ArrowRight")) {
                  event.preventDefault();
                  const index = items.findIndex((photo) => photo.id === item.id);
                  const destination = items[index + (event.key === "ArrowLeft" ? -1 : 1)];
                  if (destination) finish(item.id, destination.id);
                }
              }}
            >
              <PhotoPreview item={item} />
              {covers &&
                (covers.wb === galleryPhotoRef(item) ||
                  covers.ozon === galleryPhotoRef(item) ||
                  covers.flowwow === galleryPhotoRef(item)) && (
                  <span className="editor-cover-badge">
                    {[
                      covers.ozon === galleryPhotoRef(item) && "Ozon",
                      covers.wb === galleryPhotoRef(item) && "WB",
                      covers.flowwow === galleryPhotoRef(item) && "Flowwow",
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                )}
              {item.type.startsWith("video/") && <span className="editor-video-badge">Видео</span>}
            </button>
            <button
              type="button"
              className="editor-photo-delete"
              aria-label={`Удалить фото ${i + 1}: ${item.name}`}
              disabled={locked || !canRemove(item)}
              onClick={() => onRemove(item.id)}
            >
              <RemovePhotoIcon />
            </button>
            {marketplaceOnly && item.type.startsWith("image/") && (
              <button
                type="button"
                className="editor-photo-visibility"
                aria-label={`Только для МП: фото ${i + 1}`}
                aria-pressed={marketplaceOnly.has(item.id)}
                title={
                  fixedCovers.has(galleryPhotoRef(item))
                    ? "Обложка Ozon или WB. Чтобы показать фото на сайте, в СБИС и Flowwow, снимите назначение обложки."
                    : marketplaceOnly.has(item.id)
                      ? "Только Ozon и WB · показать также на сайте, в СБИС и Flowwow"
                      : "Скрыть с сайта, СБИС и Flowwow · оставить на Ozon и WB"
                }
                disabled={locked || !canRemove(item) || fixedCovers.has(galleryPhotoRef(item))}
                onClick={() => onScope?.(item, !marketplaceOnly.has(item.id))}
              >
                <span aria-hidden="true" />
              </button>
            )}
          </div>
        ))}
        <label
          className="editor-upload-thumb"
          aria-label="Добавить фото или видео"
          title="Добавить фото или видео"
        >
          <span aria-hidden="true">+</span>
          <input
            type="file"
            aria-label="Добавить фото или видео"
            accept="image/*,video/*"
            multiple
            disabled={locked}
            onChange={(event) => {
              onUpload(event.target.files);
              event.target.value = "";
            }}
          />
        </label>
      </div>
      <span className="editor-photo-live" role="status">
        {busy ? "Сохраняем файлы…" : notice}
      </span>
      {error && (
        <p role="alert" className="editor-alert">
          {error}
        </p>
      )}
    </aside>
  );
}
