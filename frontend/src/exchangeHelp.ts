type ExchangeRow = { channel: string; message: string; status: string };
export function waitingStock(row: ExchangeRow) {
  return (
    row.channel === "flowwow" &&
    ["prepared", "queued"].includes(row.status) &&
    /ожидаем поступления|ожидаем актуальный остаток|после поступления|жд[её]м остаток/i.test(
      row.message,
    )
  );
}

export function exchangeDelay(rows: ExchangeRow[]) {
  const active = rows.filter((r) => ["prepared", "queued", "processing"].includes(r.status));
  return active.length ? (active.every(waitingStock) ? 60000 : 3000) : 0;
}

export function exchangeHelp(message: string) {
  if (/HTTP (?:423|429)|лимит запросов/i.test(message))
    return "Площадка временно ограничила запросы. Подождите несколько минут и повторите проверку. Менять товар не нужно.";
  if (/HTTP 5\d\d|тайм-аут|превышено время|timeout/i.test(message))
    return "Ответ площадки не получен. Проверьте статус позже, прежде чем отправлять изменения ещё раз.";
  if (
    /не найдена на площадке|связь .*изменилась|не подтвердил .*идентификатор|привязк.*изменил/i.test(
      message,
    )
  )
    return "В разделе «Маркетплейсы» проверьте артикул и ID именно этого размера. Если карточка уже есть, выберите её по артикулу.";
  if (/штрихкод|EAN-13/i.test(message))
    return "Сравните штрихкод этого размера с кодом в кабинете. Если код занят другим товаром, передайте оба артикула администратору.";
  if (/4191|не подтвердил .*описание/i.test(message))
    return "Проверьте «О растении» на вкладке «Товар» и отдельное описание площадки, если оно задано. Сохраните исправленный текст.";
  if (/9024/i.test(message))
    return "Проверьте название и артикул продавца в настройках Ozon для этого размера.";
  if (/проигрывател.*видео|сохранить видео/i.test(message))
    return "Сохраните видео в кабинете WB, затем сверьте фотографии в редакторе. Повторно загружать видео не нужно.";
  if (/фото|снимк|галере|обложк|изображени/i.test(message))
    return "На вкладке «Товар» проверьте обложку и порядок фото этого размера. Если снимки уже на площадке, сначала сверьте их без замены.";
  if (/цен[ауы]|скидк/i.test(message))
    return "Сравните расчёт и цену продавца для этого размера. Скидка за счёт площадки в эту проверку не входит.";
  return "";
}

export function retryExplanation(error: unknown) {
  const e = error as { status?: number; userMessage?: string; message?: string } | undefined;
  if (e?.userMessage) return e.userMessage;
  if (e?.status === 400 || e?.status === 409)
    return "Повтор не принят. Проверьте выбранный размер и привязку в «Маркетплейсах». Перед новой попыткой обновите статус обмена.";
  if (e?.status === 403)
    return "Для повторного обмена нужны права управления товарами. Обратитесь к администратору.";
  if (e?.status === 401) return "Сеанс истёк. Войдите снова и проверьте статус обмена.";
  return (
    exchangeHelp(e?.message || "") ||
    "Не удалось подтвердить запуск. Обновите статус обмена, прежде чем повторять действие."
  );
}
