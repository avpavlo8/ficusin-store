export type ExchangeRow = {
  variantId: number;
  channel: string;
  status: string;
  message: string;
  stage?: string;
  canCheckCurrent?: boolean;
  canRetryRead?: boolean;
  canRestorePhotoOrder?: boolean;
  externalIds?: { productId: string; offerId?: string };
};
export type ExchangeAction =
  | "restore-photo-order"
  | "confirm-current-flowwow-gallery"
  | "select-ozon-photos"
  | "verify-current-gallery";
export default function ExchangeActions({
  status,
  sabyId,
  linkedMarketplaces,
  retryingPublication,
  saving,
  retryPublication,
  observedFlowwowOrder,
  setObservedFlowwowOrder,
}: {
  status: ExchangeRow;
  sabyId?: string;
  linkedMarketplaces: Partial<Record<"wb" | "ozon", string>>;
  retryingPublication: boolean;
  saving: boolean;
  retryPublication: (
    variant: number,
    channel: string,
    action?: ExchangeAction,
    photos?: string[],
  ) => Promise<void>;
  observedFlowwowOrder: Record<number, string>;
  setObservedFlowwowOrder: (v: Record<number, string>) => void;
}) {
  return (
    <>
      {" "}
      {((status.canRetryRead &&
        (status.channel === "flowwow" ||
          status.channel === "saby" ||
          status.channel === "wb" ||
          status.channel === "ozon")) ||
        (status.channel === "saby" &&
          (status.status === "needs_attention" ||
            (status.status === "failed" && status.stage === "hydrate")) &&
          status.externalIds?.productId &&
          status.externalIds.productId === sabyId) ||
        (status.channel === "wb" &&
          status.status === "failed" &&
          linkedMarketplaces.wb &&
          status.externalIds?.productId === linkedMarketplaces.wb) ||
        (status.channel === "ozon" &&
          (status.status === "failed" || status.status === "needs_attention") &&
          linkedMarketplaces.ozon &&
          (status.externalIds?.offerId === linkedMarketplaces.ozon ||
            (!status.externalIds?.offerId &&
              status.message === "для ozon допустимо максимум 15 фото")))) && (
        <>
          {" "}
          <button
            type="button"
            className="admin-action"
            disabled={retryingPublication || saving}
            onClick={() => void retryPublication(status.variantId, status.channel)}
          >
            {status.channel === "wb" && status.canRetryRead && status.stage === "media"
              ? "Проверить фото без отправки"
              : status.channel === "saby"
                ? "Повторить обмен с СБИС"
                : status.channel === "flowwow" &&
                    (status.stage === "gallery-conflict" ||
                      status.stage === "flowwow-retry-saved-gallery" ||
                      status.stage === "flowwow-retry-observed-gallery")
                  ? "Повторить обновление Flowwow"
                  : "Повторить проверку"}
          </button>
        </>
      )}
      {status.channel === "flowwow" && status.canRestorePhotoOrder && (
        <>
          {" "}
          <button
            type="button"
            className="admin-action"
            disabled={saving || retryingPublication}
            onClick={() =>
              void retryPublication(status.variantId, "flowwow", "restore-photo-order")
            }
          >
            Восстановить порядок фото Flowwow
          </button>
        </>
      )}
      {status.channel === "flowwow" &&
        status.stage === "gallery-conflict" &&
        (status.message.startsWith("Не удалось подтвердить текущую обложку Flowwow.") ||
          status.message.startsWith("Галерея Flowwow изменилась. Скопируйте")) && (
          <span>
            <label>
              Фото в кабинете Flowwow (с обложки, по одной ссылке на строку)
              <textarea
                rows={2}
                value={observedFlowwowOrder[status.variantId] || ""}
                onChange={(event) =>
                  setObservedFlowwowOrder({
                    ...observedFlowwowOrder,
                    [status.variantId]: event.currentTarget.value,
                  })
                }
              />
            </label>
            <button
              type="button"
              className="admin-action"
              disabled={
                saving || retryingPublication || !observedFlowwowOrder[status.variantId]?.trim()
              }
              onClick={() =>
                void retryPublication(
                  status.variantId,
                  "flowwow",
                  "confirm-current-flowwow-gallery",
                  observedFlowwowOrder[status.variantId].trim().split(/\s+/),
                )
              }
            >
              Сохранить текущие фото и повторить обмен Flowwow
            </button>
          </span>
        )}
      {status.channel === "ozon" &&
        status.status === "needs_attention" &&
        status.stage === "update" &&
        status.message.startsWith("Ozon: после объединения получится ") && (
          <button
            type="button"
            className="admin-action"
            disabled={saving || retryingPublication}
            onClick={() => void retryPublication(status.variantId, "ozon", "select-ozon-photos")}
          >
            Сохранить галерею Ozon и заполнить свободные места
          </button>
        )}
      {status.canCheckCurrent && (
        <button
          type="button"
          className="admin-action"
          disabled={retryingPublication || saving}
          onClick={() =>
            void retryPublication(status.variantId, status.channel, "verify-current-gallery")
          }
        >
          Сверить без замены фото
        </button>
      )}
    </>
  );
}
