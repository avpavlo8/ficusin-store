# Product editor: marketplace publication

The editor stores a separate seller article and editable fields per marketplace. Existing plans with shared name, brand, annotation and TN VED use those values as defaults. Model name and units per item are Ozon-specific. Each marketplace has its own category/type, enabled flag, create/link mode and typed category attributes. Category schemas come from the vendor APIs; dictionary values retain vendor IDs, numeric values remain numbers, and multi-value attributes retain their values. Brand/TN VED work for WB without an Ozon category. Required attributes are validated on the server against a fresh category schema and cached dictionary selections.

Creation and editing of site variants use the same category-scoped attribute validation, including summer and winter packaging. `GET/PUT /api/v1/admin/products/{id}/editor-plan` persists channel settings. Incomplete drafts use `submit:false`. `submit:true` freezes category schemas, current prices, the active packaging season/dimensions/weight, resolved image URLs and stable generated EAN-13 into a durable fingerprinted publication request. Uploaded/mirrored photos resolve through `media_mirror`; videos are not sent as images. Live publication rejects local/private/non-HTTPS photo URLs.

## Сохранение существующего товара

Редактор фиксирует версию сайта и регистрирует фоновый обмен одним запросом
`editor-sync` с `finishSiteSave: true`. Запись версии и регистрация задания
проходят в одной транзакции. Предшествующие операции с вариантами, подборками
и медиа выполняются отдельно. Действие `editor-save/finish` доступно ранее
открытым клиентам до завершения их сессий.

Новые браузерные черновики привязаны к аккаунту. При конфликте редактор сначала
сохраняет копию локальных полей и ссылки на файлы IndexedDB, затем загружает
актуальную версию. Предыдущий текст доступен для переноса в форму, файлы можно
скачать. Черновики без автора из старой версии переносятся по выбору менеджера.
Артикул связанной карточки берётся из подтверждённых данных соответствующей площадки.

## Modes and local testing

`CATALOG_PUBLICATION_MODE` defaults to `disabled`. Saving creates preparation records but does not call seller write APIs.

Publication requests retain the mode of the explicit Save/Create action. Workers consume only their exact mode. Enabling `live` never promotes an old `disabled` or `mock` preparation; the operator must explicitly save that card again. Unresolved write receipts cannot be reset by switching modes.

`mock` runs the real HTTP adapters through an in-memory vendor emulator. Its transport rejects all external hosts and never makes a network connection. The UI clearly labels local API checks and fixture categories. Emulator cards survive backend restarts in `catalog_editor_mock_state`. Mock dictionaries are namespaced separately (`mock/*`), and verified mock IDs are stored separately from canonical production integration IDs. The local preview launcher explicitly selects this mode and sets `CATALOG_PUBLICATION_LIVE_ENABLED=false`.

`live` requires **both** `APP_ENV=production` and `CATALOG_PUBLICATION_LIVE_ENABLED=true`, as well as the mode value itself. Development and staging refuse live publication. Production inspection on 2026-11-13 found live receipts for Ozon (`linked`), Saby (`needs_attention`) and WB (`failed`). This proves the live worker ran, not that all channels passed acceptance. Review failed/ambiguous receipts through the existing recovery process; never discard them during cleanup.

Metadata uses `CATALOG_OZON_CLIENT_ID`, `CATALOG_OZON_API_KEY`, `CATALOG_WB_API_TOKEN` (standard integration variables remain fallbacks). Production write execution uses the same configured seller account. No keys are stored in drafts or sent to the frontend.

## Vendor protocols

The article picker keeps `linkedArticle` as its local baseline. `marketplaceOf`
removes that UI field from both channels before strict editor-plan decoding;
the selected `article` and explicit `replaceLink` intent remain in the request.
Editor-plan validation failures return their actionable domain message (HTTP 400).
Unexpected database/service errors retain the generic response.

- Ozon: build `/v3/product/import` with offer ID, category/type, attribute/dictionary IDs, VAT, price, ordered photos, millimetres and grams; persist `task_id`; poll `/v1/product/import/info`; surface item errors even on HTTP 200; read back `/v3/product/info/list`, external IDs, photo availability and remote status.
- WB: build `/content/v2/cards/upload` with subject, article, characteristics, barcode, centimetres and kilograms; reconcile asynchronous creation through the exact article, checking paginated `/content/v2/cards/error/list` batches; attach the complete photo set through `/content/v3/media/save`; submit the price and read it back before reporting completion. Check that the photo set appeared on the card.
- A later content save for a card already created by this editor updates its verified ID. WB updates preserve existing sizes, barcodes, documents and unmanaged characteristics. Repeated unchanged saves retain the receipt and do not recreate cards.
- Link mode only reads the seller catalogue, accepts exact WB nmID/vendorCode or Ozon seller offer ID (`sku:...` and `id:...` are explicit alternatives), and verifies ownership of the local link. A lookup loads the current category, editable content and attributes of the exact card. The first save verifies ownership, attaches that card and applies the edited fields without a creation checkbox. It preserves the existing marketplace price and gallery. On subsequent saves, established editor or canonical catalogue links always receive updates, regardless of creation checkboxes or link/create mode. The UI offers a read-only “Проверить товар” action before saving.

The bottom checkboxes only select new destinations and are hidden for established links. Site/Saby creation badges only appear for a new site product. The explanatory photo/packaging hint has been removed. WB pot diameter is mapped from the selected variant’s canonical `pot_diameter_cm`, not entered a second time.

Publication leases, attempts and progress are persisted. The latest edit is queued in a separate pending snapshot while an earlier operation is in flight, and promoted once the receipt is resolved. Lost create responses and expired create leases are reconciled by exact article plus barcode, never blindly resent. An unresolved creation becomes `needs_attention`. Confirmed validation failures can be corrected and saved; `POST /admin/products/{id}/editor-publications/{channel}/retry` resumes failed work without losing receipts. External links are unique per marketplace and mode. Publication success means a card exists; it does not assert moderation approval, required documents, sale eligibility or stock availability.

## Existing-card prices

Existing-card content saves preserve seller prices: WB skips the price stages,
Ozon re-reads and retains its current price/old_price tuple in the content import,
and Saby omits PriceData from content Update. Initial card creation still sets
its initial price. Subsequent price changes are separate immutable draft commands
in the same editor publication process, explicitly approved by an owner or manager with `products.manage`.
WB keeps base price/integer discount, Ozon keeps exact kopecks and old_price, and
Avito uses its direct price API with fresh-stock/minimum-price checks. Card receipts
and price receipts remain separate; price-only actions never create or rebind cards.
See [editor-price-publications.md](editor-price-publications.md) for the UI, mode
gates, target serialization, recovery and migration from retired manual proposals.

## Native Saby publication

An explicit Save/Create in enabled production queues Saby through the same durable publication worker. Disabled preparations remain disabled, while local/staging Saby simulation remains isolated. The retired CommerceML exporter and its HTTP endpoint have been removed; all editor catalogue writes use the native publisher.

The frozen Saby request includes the selected native category/folder, site name with a pot-size suffix only when applicable, description, current site price, public photos, canonical attributes and a stable generated 200-prefixed EAN-13. Saby's numeric integration ID, native business number, UUID and EAN remain separate identifiers. Existing numeric links always mean Update, including when a recovered browser draft still says `mode:create`. Unchanged saves retain their finished receipt.

Saby's main `Цена` is a separate native price row (`PriceList:null`, currently
`Id:None_base`), not the configured retail list. New card saves read both the
unscoped main-price projection and `SABY_PRICE_LIST_ID`, validate the same card
identity and compatible native schemas, and save both prices in one prepared
Update. Completion requires both values to match the site price. Other lists,
units, row IDs and money schemas remain unchanged; missing, ambiguous or
uneditable main-price rows stop publication. Correcting a failed, known Create
retains its initial-price obligation while discarding stale prepared content;
verified finished cards continue through content-only updates.

Already prepared card receipts retain their original payload; their consumer
is the in-flight card publisher. A legacy Create which sent only the retail
list must still prove the main price before reporting `created`. After all
frozen content and the configured price have been verified, a missing main
price enters read-only `verify-main-price` / `needs_attention`. Only this stage
allows a separate approved price command without a content/price deadlock.
After price confirmation, Retry checks the same card by reads and finishes it;
content drift revokes this exception. No frozen Update is replayed or rewritten.
Remove the legacy receipt compatibility only after those receipts are reconciled. Older cards with a missing main price use the
separately approved price publication lane rather than replaying Create/Update
or changing the site price temporarily.

Native Create creates a server draft. The worker records the irreversible boundary before POST, then durably saves the returned draft ID before later updates or media work. An unknown Create response without a recoverable ID requires manual review; neither automatic retry nor a changed editor mode/name may create it again. Verified completion alone updates canonical Saby IDs and activates the Saby stock source. Binding is not a stock confirmation: a real inventory exchange must still provide fresh quantities.

Native Save prepares its exact managed payload, expected image IDs and verification evidence in a separate durable step before sending Update. If a process dies during Update, its expired lease resumes verification, not another POST. An interrupted Move likewise reads its result back first. An interrupted temporary image upload pauses for manual review because its unknown attachment ID cannot be safely recreated. Incomplete older Save evidence also pauses rather than reporting an unverified success.

The retirement migration refuses unfinished legacy exports under an exclusive lock and archives terminal history. Historical export identities remain protected; there is no second catalogue writer. Existing unlinked nomenclature is selected by an exact unique cached business code; names never establish a link.

## Verification

Run frontend channel tests and lint/type-check/build; Go tests cover payloads, units, dictionaries, HTTP 200 item failures, current WB error batches, lost responses, duplicate protection and live-mode gates. `TestEditorPublicationLocalDatabase` optionally creates a fully migrated `ficusin_local_publisher_test` database fixture and verifies save → publish → readback → unchanged save → update → conflicting-link rejection, with no mock IDs leaking into canonical integrations. Browser checks use a disposable local site card and the mock transport, never a real seller card.

Vendor references: [Ozon import flow](https://dev.ozon.ru/start/294-Avtomaticheskii-import-i-obnovlenie-tovarov-v-Seller-API), [WB product management](https://dev.wildberries.kg/docs/openapi/item-management).


`GET /admin/products/{id}/marketplace-cards?variantId=...` reads existing cards for established links, including WB links stored only as seller `vendor_code`. It resolves the selected categories and loads article, brand, TN VED, model, units and typed category attributes. Per-channel load errors are returned independently with a retry action. The editor fills missing values while preserving populated local draft fields, selected categories and edited site names/descriptions. General site photos and calculated prices remain authoritative. Established channels show an editable «Артикул» with a green check instead of create/link controls; a free replacement article shows NEW; their creation checkboxes are hidden. The local emulator seeds existing-card reads from the copied catalogue and remains explicitly labelled as a test source.


Each channel now stores `article` separately. Omitting it keeps legacy shared-article compatibility; an explicitly empty article never falls back. Existing-card imports initialize channel articles from their actual remote identities, not the old shared draft article. Explicit changes set `replaceLink`; the worker resolves the exact new seller article before any write. An existing target is hydrated and updated; a free target gets a new card and a fresh barcode, leaving the previous card intact. A target owned by another local variant fails before updates and retains the previous link. Same-article saves keep the receipt. Link replacements retain history in `catalog_editor_link_history`; live canonical links retire previous identities to legacy and update the procurement mirror. Read-only exact-article preview uses optional `channel` and `article` query parameters on the marketplace-cards endpoint. New links apply on Save, never on typing.


Exact article selection replaces the selected channel's name, description, brand, dictionary IDs, TN VED, category and attributes. Ozon selection also replaces model and units. Missing remote values clear old values; imported empty descriptions do not restore old site text. Site photos, packaging and calculated prices keep their existing source. A changed article response is applied to the latest draft only if its offer still matches. Returning to the original article reloads its content as well. The green check and NEW status sit outside the input on its right.

При обновлении связанной карточки Wildberries контент отправляется отдельно от
цен. Если Wildberries возвращает карточку без цены, редактор предлагает первую
доступную сумму при сохранении. Отправка начинается после подтверждения.

Редактор предупреждает о возможном превышении 15 фото Ozon по известному
количеству на площадке. Перед отправкой Ozon сравнивает новые фото с галереей
площадки по содержимому. При превышении лимита в статусе видны исходное
количество, добавления, удаления и итог. Карточка сайта сохраняется.

## Flowwow

Flowwow получает первые шесть фото в порядке сайта с обложкой первой.
При сверке принимаются квадратные копии в порядке, который вернул API.
Каждому отправленному фото должна соответствовать отдельная запись галереи.

Flowwow uses a separate site-authoritative channel in the same editor plan and
durable publication worker. Its fields/categories are independent of shared
WB/Ozon content. Price and stock changes are additionally handled by the
Flowwow service. See [flowwow.md](flowwow.md) for setup, supported product types,
full-update rules, duplicate protection, database and browser validation, and
remaining order/reservation scope.

Владелец, администратор и менеджер могут удалить отдельную карточку из строки каталога (право `products.manage`). Свободный черновик удаляется; опубликованная карточка или черновик с остатками, заказами, внешними связями либо историей сохраняются в архиве. Архив исключён из активного списка, фотографии и ссылки заказов остаются. Внешние карточки СБИС и маркетплейсов не удаляются. Во время сохранения редактор блокирует поля, переключатели и изменение фотографий; при ошибке снова разрешает редактирование. Связи Авито, снимки синхронизации Flowwow и история перепривязок сохраняются при одиночном и массовом удалении. При редактировании существующего товара подтверждение записи на сайте закрывает редактор. Каталог показывает «Обновляем» на время фонового обмена. Рядом с логотипом каждого канала виден индикатор, пока канал обрабатывает текущие изменения. Ошибка обмена остаётся в строке карточки с площадкой, вариантом и причиной. Ошибка записи на сайте оставляет редактор открытым.


Очередь фонового обмена в PostgreSQL сохраняет новое задание после записи
карточки на сайте. Уже отправленную операцию проверяют по её исходному
подтверждению. Следом передают последнюю версию. При редактировании фотографий
сервер снимает исходный состав галереи до локальных изменений. Если
подтверждённого состава от прошлой публикации ещё нет, удаление сверяется с
этим снимком. Категории каждой площадки берутся из её настроек и карточки.
Wildberries и Flowwow показывают причину при попытке сменить категорию через
маршрут, который не поддерживает это изменение. В СБИС диаметр входит в
название товара, а высота добавляется в описание.


## Создание, цены и сезон упаковки

Новая карточка проходит шаги «Товар» и «Маркетплейсы». На первом шаге требуются название и категория сайта, цена, вес, летние и зимние габариты каждого варианта. Для СБИС требуются категория и раздел при создании либо существующий код при привязке. На втором шаге кнопка учитывает обязательные поля выбранных площадок и правила их категорий. Для точной привязки Ozon, Wildberries и Flowwow сначала проверяется существующая карточка. Отдельные значения, загруженные при проверке, сохраняются за выбранной площадкой.

В режиме «Авто» цена Flowwow равна цене сайта. При сохранении связанного товара редактор показывает суммы, которые изменились, и отправляет только подтверждённые цены. Каталог выделяет ошибки обмена отдельно от подсказок о заполнении карточки. Владелец, администратор и менеджер пользуются тем же путём сохранения. При обрыве запроса редактор сохраняет черновик и показывает, на каком шаге пропал ответ.

Смена сезона в настройках ставит фоновое обновление габаритов связанных вариантов Ozon, Wildberries и Flowwow с доступными полями почтовой доставки. Обмен сверяет действующий сезон, существующую карточку и подтверждение размеров. Отсутствующие размеры и ограничения категории Flowwow видны в каталоге. СБИС не участвует в смене транспортной упаковки.


В редакторе сведения сайта и блок СБИС расположены рядом с фотографиями.
Код СБИС выбирает связь с найденной записью. Пустое поле у нового варианта
вместе с категорией и разделом даёт команду создать запись. Смена кода
проходит с проверкой владельца цели и активных резервов. Подтверждённая
смена сохраняет старые идентификаторы в истории и сбрасывает доступный
остаток до следующей выгрузки.

На вкладке «Маркетплейсы» отдельная форма каждой площадки начинается
с артикула и категории. При пустом артикуле команда создания использует
артикул варианта на сайте. Данные площадок и признак выбора создания
сохраняются через общую кнопку редактора. В каталоге «?» открывает список
рекомендаций, а «!» показывает последнюю ошибку обмена. Полные названия
подключённых каналов доступны у однобуквенных обозначений.

При пустом ответе текстового поиска по числовому идентификатору WB редактор читает каталог страницами до точного совпадения nmID. Обычный поиск по артикулу остаётся адресным. При проверке перед ценой должны совпасть и nmID, и артикул продавца.

Редактор существующего товара предварительно загружает файлы через `editor-uploads`. До подтверждения загрузка принадлежит аккаунту и товару и отсутствует в галерее витрины. Команда `editor-commit` проверяет базовую версию, записывает сайт, снимок галереи для сравнения и задание обмена в одной транзакции. Совпадающий номер операции и содержимое возвращают сохранённый результат. Конфликт возвращает HTTP 409. В редакторе можно открыть предыдущий черновик, сравнить текст и фотографии и перенести выбранные значения. Подтверждение коммерческих цен остаётся отдельной операцией.

Подготовленный файл хранится 30 дней. Очистка проверяет признак успешной публикации. Для неиспользованного файла удаляются обе копии, для опубликованного сохраняются URL, которые ещё может читать площадка.

При переносе последнего активного размера исходная карточка исчезает из каталога, старый адрес ведёт на основную карточку, архивные варианты сохраняют статус. Менеджер подтверждает показанное различие видов перед переносом.

Во вкладке площадок «Сверить с площадкой» сравнивает сохранённый размер с привязанной карточкой. Для различий доступны принятие артикула или описания площадки, отправка описания СБИС и отдельные исправления фотографий WB/Ozon при полной галерее. Flowwow сравнивается по первым шести фотографиям. Операция повторно проверяет версию перед изменением одного поля.

При выборе существующего размера проверка загружает текущие версии обеих карточек. Менеджер подтверждает перенос одной кнопкой. Для создания карточки WB в автоматическом режиме сервер рассчитывает цену по действующей формуле от розницы и габаритов упаковки.

Если у связанной карточки WB отсутствует цена, кнопка «Отправить первую цену WB» в блоке цен отправляет рассчитанную сумму отдельно. Перед записью проверяются розничная цена, формула, связь и отсутствие цены на WB.
