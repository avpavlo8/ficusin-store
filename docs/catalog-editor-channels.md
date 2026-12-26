# Product editor: marketplace publication

The editor stores common name, brand, annotation and TN VED once per variant, with a separate seller article per marketplace. Model name and units per item are Ozon-specific. Each marketplace has its own category/type, enabled flag, create/link mode and typed category attributes. Category schemas come from the vendor APIs; dictionary values retain vendor IDs, numeric values remain numbers, and multi-value attributes retain their values. WB uses its own brand and TN VED selections, including an explicit unbranded option. Before a create job is queued, the server verifies both selected values against recently fetched WB dictionaries for the exact subject. The editor refreshes the exact TN VED lookup on save. Required attributes are validated against the category schema. Linked WB updates retain the live brand and TN VED when those fields were omitted.

Creation and editing of site variants use the same category-scoped attribute validation, including summer and winter packaging. `GET/PUT /api/v1/admin/products/{id}/editor-plan` persists channel settings. Incomplete drafts use `submit:false`. `submit:true` freezes category schemas, current prices, the active packaging season/dimensions/weight, resolved image URLs and stable generated EAN-13 into a durable fingerprinted publication request. Uploaded/mirrored photos resolve through `media_mirror`; videos are not sent as images. Live publication rejects local/private/non-HTTPS photo URLs.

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
- For each size, entering a seller article starts an exact lookup in the selected seller catalogue. A match fills in the existing card. A confirmed absence enables creation. An unavailable or incomplete response leaves the article unverified. WB and Ozon adapters verify the selected remote identity again before publishing.

The site and Saby controls apply to a new site product. Managers choose marketplace destinations by entering the seller article for that size. The WB pot diameter comes from the variant’s canonical `pot_diameter_cm`.

Publication leases, attempts and progress are persisted. The latest edit is queued in a separate pending snapshot while an earlier operation is in flight, and promoted once the receipt is resolved. Lost create responses and expired create leases are reconciled by exact article plus barcode, never blindly resent. An unresolved creation becomes `needs_attention`. Confirmed validation failures can be corrected and saved; `POST /admin/products/{id}/editor-publications/{channel}/retry` resumes failed work without losing receipts. External links are unique per marketplace and mode. Publication success means a card exists; it does not assert moderation approval, required documents, sale eligibility or stock availability.

The product tab groups the gallery, Saby and prices for the selected size. Marketplace configuration has three separate panels in Ozon, Wildberries and Flowwow order. The first Flowwow publication for a potted plant in shop 255831 (including subcategory 431, Ficus) freezes the same locally calculated tariff quote shown in the editor and used for subsequent price confirmations. Opening the form or changing its input does not contact the seller or create a price confirmation. An unknown subcategory or missing tariff leaves the quote empty.

When a new destination is linked, browsing or rebuilding the shared photo order does not submit it to a destination whose gallery was not edited. A save can preserve the live gallery of a linked WB or Ozon card while other destinations use the shared order. New listings and explicit photo edits still enforce the destination's photo limits. New WB creation receipts record their submission time to exclude earlier errors for the same seller article. An error for a different WB subject also does not stop reconciliation.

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


`GET /admin/products/{id}/marketplace-cards?variantId=...` reads existing cards for established links, including WB links stored only as seller `vendor_code`. It resolves the selected categories and loads article, brand, TN VED, model, units and typed category attributes. Per-channel load errors are returned independently with a retry action. The editor fills missing values while preserving populated local draft fields, selected categories and edited site names/descriptions. Calculated prices continue to come from the site. The editor can save a separate ordered gallery for each marketplace and size. Established channels show an editable «Артикул» with a green check instead of create/link controls; a free replacement article shows NEW; their creation checkboxes are hidden. The local emulator seeds existing-card reads from the copied catalogue and remains explicitly labelled as a test source.


Each channel now stores `article` separately. Omitting it keeps legacy shared-article compatibility; an explicitly empty article never falls back. Existing-card imports initialize channel articles from their actual remote identities, not the old shared draft article. Explicit changes set `replaceLink`; the worker resolves the exact new seller article before any write. An existing target is hydrated and updated; a free target gets a new card and a fresh barcode, leaving the previous card intact. A target owned by another local variant fails before updates and retains the previous link. Same-article saves keep the receipt. Link replacements retain history in `catalog_editor_link_history`; live canonical links retire previous identities to legacy and update the procurement mirror. Read-only exact-article preview uses optional `channel` and `article` query parameters on the marketplace-cards endpoint. New links apply on Save, never on typing.


Exact article selection now replaces the editor's common name/description, brand and dictionary IDs, TN VED and dictionary ID, plus the selected channel's category and entire attribute set. Ozon selection also replaces model and units. Missing remote values clear old values; imported empty descriptions do not restore old site text. Selecting an article preserves the site gallery, packaging and calculated prices. A changed article response is applied to the latest draft only if its offer still matches. Returning to the original article reloads its content as well. The green check and NEW status sit outside the input on its right.

## Фотографии маркетплейсов

На вкладке «Товар» выберите размер. В блоке фотографий собраны кадры сайта и связанных карточек Ozon, Wildberries и Flowwow. Редактор распознаёт совпадающие снимки и добавляет уникальные фотографии площадок с флагом «Только для МП». Нажмите логотип «Фикусина» на фотографии, чтобы переключить видимость. Обычный логотип означает, что кадр виден на сайте и площадках, перечёркнутый — только на Ozon и Wildberries. Перетащите миниатюру мышью на нужное место. Чтобы опубликовать инфографику только на Ozon и WB, загрузите её в этот же список и поставьте флаг.

Крестик закрывает редактор и сохраняет локальный черновик. «Отменить изменения» после подтверждения возвращает сохранённые поля и фотографии товара. Для нового товара снова открывается пустая форма.

В разделе «Обложки площадок» нажмите логотип Ozon или Wildberries, затем выберите фото. Рядом с логотипом появится номер кадра. Выбранная обложка Ozon или WB видна только на этих двух площадках. Сайт и СБИС используют остальные разрешённые фотографии этого размера в порядке редактора. Для каждой площадки выбранное фото отправляется первым, остальные идут в порядке редактора. После сброса Ozon и Wildberries используют первый доступный им кадр общей галереи. Чтобы вернуть прежнюю обложку на сайт и в СБИС, включите её видимость нажатием на перечёркнутый логотип «Фикусина».

Обложку товара получают сайт и СБИС. Для Flowwow выберите реальный снимок без надписей и обработки из видимых фотографий размера. Без отдельного выбора первым идёт первый видимый кадр размера. Flowwow получает до шести фото с учётом обложки. Кадры с перечёркнутым логотипом доступны только Ozon и Wildberries.

Бренд и ТН ВЭД для Wildberries выбираются из справочников предмета WB. Эти значения сохраняются отдельно от справочников Ozon.

При конфликте галереи нажмите «Проверить фото Wildberries». Редактор покажет кадры на площадке и сохранённый список для отправки. Если подходит сохранённый список, подтвердите замену и сохраните товар. При сохранении редактор ещё раз сверит текущие фото площадки. Если Flowwow ответил HTTP 423 при создании, система выдержит указанную площадкой паузу и проверит карточку по отправленному артикулу. Повторный запрос создания не отправляется.

В СБИС отправляются фотографии сайта для выбранного размера в порядке редактора. Первый снимок становится обложкой. Фото с отметкой «Только для МП» исключаются.

Измените порядок, обложку или состав и сохраните товар. Если текущий объединённый список уже подходит, нажмите «Применить общий список» и сохраните товар. Ozon и Wildberries получают список в выбранном порядке без обложки сайта. На витрине обложкой будет первый кадр без флага. У Ozon лимит 15 фотографий, у Wildberries 30. Если автоматическое объединение превысит лимит Ozon, сохраняются обложка и все разные фото продавца в прежнем порядке. Свободные места заполняются новыми снимками в порядке редактора. После проверки показывается число не поместившихся кадров. Для заданий, остановленных старой версией до импорта, кнопка «Сохранить галерею Ozon и заполнить свободные места» запускает тот же алгоритм. Она нужна до завершения этих заданий. Без подтверждённой обложки и полного списка операция останавливается. Если список слишком длинный для подключённой площадки, редактор предложит сократить его. Перед заменой галереи проверяется, что связанная карточка и ранее прочитанный набор фото по-прежнему актуальны.

## Flowwow

Flowwow uses a separate site-authoritative channel in the same editor plan and
durable publication worker. Its fields/categories are independent of shared
WB/Ozon content. Price and stock changes are additionally handled by the
Flowwow service. See [flowwow.md](flowwow.md) for setup, supported product types,
full-update rules, duplicate protection, database and browser validation, and
remaining order/reservation scope.

Владелец, администратор и менеджер могут удалить отдельную карточку из строки каталога (право `products.manage`). Свободный черновик удаляется; опубликованная карточка или черновик с остатками, заказами, внешними связями либо историей сохраняются в архиве. Архив исключён из активного списка, фотографии и ссылки заказов остаются. Внешние карточки СБИС и маркетплейсов не удаляются. Во время сохранения редактор блокирует поля, переключатели и изменение фотографий; при ошибке снова разрешает редактирование. Связи Авито, снимки синхронизации Flowwow и история перепривязок сохраняются при одиночном и массовом удалении. Явное успешное сохранение полностью завершает все шаги редактора, закрывает его и показывает результат и предупреждения обмена в каталоге; ошибка оставляет редактор и черновик открытыми.

Черновик редактора товара хранится в браузере для текущего менеджера. При открытии редактор сверяет версию карточки. Если другой менеджер сохранил изменения, открывается актуальная карточка. Сервер также проверяет версию при сохранении из открытой вкладки.

### Привязка размера, объединение и цена

Поиск по X-коду читает импортированный справочник СБИС. Категорию и раздел для единственного точного совпадения редактор дополняет метаданными, проверяя ID, код и известные UUID. Каждый размер хранит собственные коды и артикулы. Поля `articles[variantId]` и `sabyLinks[variantId]` возвращаются при повторном открытии карточки.

Менеджер предварительно проверяет пару карточек через `merge-published/preview`. Сохранение проверяет ревизии обеих карточек и подтверждение различий видов. При переносе последнего размера исходная карточка архивируется, её адрес ведёт на основную. История и архивные размеры сохраняют исходные идентификаторы. Значения `contentOverrides` задают собственные тексты варианта. В `attributes` и `passport` они применяются по ключу.

При изменении розницы `editor-price-preview` читает текущие цены продавца и рассчитывает будущие цены. Для привязанного размера при обычном сохранении также сверяется цена WB. Сохранение карточки ставит разницу в очередь отправки. Отдельное подтверждение сохраняется при восстановлении связи WB. Расчёт WB учитывает целочисленную скидку площадки. Ozon и WB используют действующий калькулятор магазина и сезонные размеры упаковки. Для Flowwow нужен подтверждённый тариф `flowwow_item_tariffs` по магазину и категории площадки с указанием WowPass, источника и даты проверки. Ставки хранятся в базисных пунктах. Плановая цена товара без скидок и доставки округляется вверх до целого рубля. Комиссии с доставки, бонусы и скидки конкретного заказа учитываются в финансовой сверке. До подтверждения тарифа редактор показывает предупреждение и сохраняет действующую цену Flowwow.

Квитанция расчёта действует 30 минут для данного пользователя, карточки и её ревизии. Одно сохранение записывает розничную цену и подтверждённые задания. При повторном сохранении после отказа возобновляется последнее задание этого канала. Если площадка могла принять команду, сначала проверяется её результат. Выбранные цены для Flowwow обрабатываются отдельно от обмена остатками.

Для магазина «Фикусин», Рязань (Flowwow shop 255831), в подкатегории 14 «Цветы в горшках» и привязанных видовых подкатегориях, включая 431 «Фикус», цена равна розничной цене сайта с наценкой 20% и округлением вверх до целого рубля. Например, 1 000,01 ₽ дают 1 201 ₽. Та же формула используется перед отправкой подтверждённой цены.

### Смена сезона упаковки

При изменении настройки `cdek.packaging_season` PostgreSQL в той же транзакции ставит задания для карточек со связями. Фоновый обработчик выбирает из `catalog_editor_sync_jobs` только задания `packaging_only`, рассчитывает длину, ширину, высоту и вес каждого размера и передаёт их через очередь публикаций. Повторный выбор того же сезона заданий не создаёт. Перед отправкой обработчик проверяет текущий сезон, габариты и связь. Для Flowwow обновляются почтовые габариты карточек с включённой почтовой доставкой. Результат подготовки или причина отказа сохраняются в строке задания.

В режиме live раз в минуту проверяется один активный связанный вариант на WB и Ozon. Сверка берёт текущие размеры выбранного сезона и общий вес. На время чтения площадки блокировки базы отпускаются. Для несовпадения повторно проверяются связь и данные сайта. Последний час после публикации, незавершённые задания, ошибки, приостановки и неполные размеры пропускаются. При совпадении повторная отправка не нужна. Перед импортом Ozon заново читается содержимое карточки.

Если обе очереди заполнены, три шага публикации из четырёх отводятся сохранениям карточек, один — сезонным габаритам. Свободный шаг получает другая очередь. В режиме live обработчик выполняет один шаг за двухсекундный такт, продолжение той же карточки ожидает не менее 20 секунд. В mock за такт выполняется до 16 готовых шагов. Для сезонного обмена в mock учитываются только привязки эмулятора.

### Переключение между версиями редактора

Миграция `20261204_z_editor_legacy_write_fence.sql` ждёт завершения пишущих транзакций и проверяет очередь и активные сохранения старого редактора. Если остались обычные задания или активное сохранение, миграция завершится с ошибкой. Оставьте прежний экземпляр обрабатывать очередь и повторите выпуск после её опустошения. При успешной миграции попытка старого экземпляра поставить новое сохранение в очередь отклоняется целиком. Менеджер сможет открыть обновлённый редактор и повторить сохранение. Смена сезона продолжает работать.

При возврате на версию до этого переключения сначала остановите приём сохранений и дождитесь завершения запросов нового редактора. До направления трафика на прежний экземпляр выполните из каталога выпуска `psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f timeweb/rollback/20261204_z_editor_legacy_write_fence.sql`. Скрипт открывает старую очередь, обновляет метки версий изменённых товаров для старых черновиков и снимает отметку только этой миграции. При следующем выпуске миграция заново проверит очередь и закроет запись. Возврат на версию с тем же механизмом сохранения этого шага не требует.

В каталоге значок «!» рядом с названием открывает ошибки обмена по размерам и площадкам. Кнопка «Открыть обмен» ведёт на вкладку маркетплейсов этого товара. Значок Flowwow в списке каналов учитывает подтверждённые привязки действующих размеров в текущем режиме публикации.

При нескольких действующих артикулах Ozon одного размера менеджер видит их на вкладке маркетплейсов. Нажатие на артикул и ручной ввод запускают одинаковую проверку. После сохранения обработчик сверяет артикул и числовой ID с ответом площадки. Размеры со своей подтверждённой связью продолжают обмен.

До выбора можно сохранять карточку и розничную цену сайта. Для неоднозначного канала новые обновления контента и цены не ставятся в очередь. Перед записью по ранее поставленному заданию проверяется актуальность связи. Подтверждённая привязка текущего режима имеет приоритет над прежними вариантами артикула.

Если введён новый артикул и площадка подтвердила его отсутствие, менеджер может нажать «Создать по этому артикулу» и заполнить обычные поля создания. Для такой карточки выделяется отдельный штрихкод. Перед отправкой обработчик ещё раз проверяет артикул. Если он занят, создание останавливается.

Перед сохранением редактор проверяет обязательные характеристики выбранных площадок для каждого активного размера. В сообщении указываются площадка, вариант и недостающие поля.

Если прежний номер WB устарел, ручной поиск по сохранённому артикулу повторяет проверку привязки. При подтверждённом отсутствии карточка помечается «Новая», при найденной замене показывается карточка с актуальным номером WB.

Для каждого размера описание общее для Ozon, Wildberries и Flowwow, а название общее для Ozon и Wildberries. Название Flowwow вводится отдельно. Если ранее на площадках были разные тексты, изменение общего поля применяет введённое значение к выбранным площадкам. Открытие формы сохраняет прежние значения.

Подкатегорию Flowwow можно найти по словам из названия группы или самой подкатегории.

В поле «Название модели» редактор предлагает названия из действующих карточек продавца на Ozon. Список составляется по артикулам магазина, исключает архивные и уценённые карточки и скрывает технические идентификаторы моделей. При вводе список фильтруется по загруженным названиям. Выбрать модель можно мышью, касанием или стрелками и Enter. Можно также ввести своё название.

Когда редактор загружает галерею Wildberries, он сохраняет каждое фото в хранилище «Фикусина». В общем списке можно выбрать эту копию, перетащить её и использовать для других площадок. Если загрузить кадр не удалось, редактор покажет причину. Повторите загрузку галереи.

Если для сверки старой отправки Wildberries отсутствует исходник, обмен сразу завершает ожидание и указывает номер фотографии для ручной проверки.

Если Ozon перестаёт возвращать статус задания на обновление связанной карточки, обмен сверяет её фактические данные с отправленными. Если СБИС уже получил обновление, изменения в данных других площадок не мешают проверить результат, когда содержимое задания СБИС совпадает с сохранённой копией. Обе проверки выполняются чтением карточки.

Если Ozon возвращает `skipped` для обновления связанной карточки, обмен сразу сверяет её с отправкой. Если в очереди есть более свежая явно выбранная галерея для той же карточки, её можно отправить после проверки сохранённого снимка площадки. Старое обновление СБИС без записи цены и фото можно подтвердить по фактически отправленным полям. Эта совместимость нужна до завершения таких старых заданий.

Если серверу недоступна обложка Flowwow, можно сверить порядок в кабинете продавца и вставить ссылки на текущие фотографии, начиная с обложки. Перед повтором сервер проверяет, что связь и полный набор фотографий совпадают. В Flowwow отправляются только проверенные фото в указанном порядке вместе с ранее сохранёнными полями карточки.

При обновлении связанной карточки СБИС пустые поля категории и раздела сохраняют значения на площадке. Для создания карточки оба поля обязательны. После ошибки первоначальной сверки связанной карточки можно повторить обмен со страницы редактора.

Для ошибки неизвестной обложки Flowwow редактор может предложить повторить обновление выбранной карточки. Обмен проверяет связь и актуальность сохранённого выбора. Повторное обновление использует выбранный порядок, если текущая галерея совпадает со снимком из редактора или каждый кадр совпадает по содержимому. Если в задании нет изменения фотографий и остальные поля уже совпадают с карточкой продавца, обмен можно подтвердить по чтению без записи фотографий.

Для отправок СБИС, сохранённых без копии задания, проверка также принимает точный хеш прежней схемы запроса без отдельных полей бренда и ТН ВЭД. Эту совместимость можно удалить после завершения или разбора таких отправок.

Когда Wildberries долго не подтверждает фото уже обновлённого товара, в редакторе доступно действие «Повторить проверку». Оно сверяет текущий nmID, артикул и галерею с сохранённой отправкой. Если площадка подтвердила состав галереи, проверка завершается. При расхождении сотрудник видит причину и может сверить карточку в кабинете Wildberries. Новые правки, сохранённые во время проверки, сохраняют свою очередь.

В разделе Wildberries для новой карточки без реквизитов разрешительных документов автоматически включается «Документы, подтверждающие безопасность, не требуются». Снятая менеджером отметка передаётся как `documents.excludeDocuments: false`. При обновлении существующей карточки обработчик сохраняет документы WB и применяет явно выбранное значение.

## Комплекты

Для новых строк комплекта редактор копирует из MeasureUnit растения полный список BaseMeasureUnit и первую единицу в ЕИУ. Количество растений хранится в BaseQty. После записи проверяется наличие единицы измерения. Новая версия описания в очереди применяется после подтверждения комплекта.

Для трёх одинаковых растений укажите одну позицию с количеством 3. Для трёх разных добавьте три позиции по одной штуке. При создании группы сайт оставляет ссылку на товар пустой, а у составляющих передаёт их идентификаторы и количество BaseQty. СБИС возвращает признаки состава при чтении.

Если прежняя версия записывала сам комплект в качестве товара группы, кнопка «Повторить обмен» проверяет исходную карточку, сохранённый запрос и актуальный состав. Только при неизменном исходном состоянии редактор готовит исправленную запись для того же идентификатора. Повторное создание исключено.

При сохранении комплекта с выбранным каналом СБИС редактор передаёт тип «Комплект», связанные карточки составляющих, количество каждой и рассчитанную цену. У каждой составляющей должна быть однозначная связь с номенклатурой СБИС. После записи сервис сверяет состав, основную цену и цену выбранного прайс-листа повторным чтением.

Если обычный товар уже создан в СБИС, редактор запрашивает изменение типа и состава в той же карточке. Для этого СБИС должен вернуть тип обычного товара и пустую таблицу модификаторов. Если тип или состав не подтверждены повторным чтением, проверьте сообщение обмена. Создавать вторую карточку не нужно.

Редактор показывает число полных комплектов по свободным остаткам составляющих на складе. При отсутствии свежих данных хотя бы по одной позиции доступно ноль комплектов. Отключённое автообновление цены площадки не мешает сохранению состава и обмену с СБИС. Редактор пропускает отправку такой цены и показывает предупреждение.

## Обновление связанных товаров

Редактор сравнивает подтверждённое обновление с новым заданием отдельно для каждой площадки. Изменение цены или полей соседней площадки само по себе не запускает повторную отправку совпадающего контента. Для создания, смены связи и незавершённых запросов сохраняется полное сравнение.

При отсутствии количества для обновления Flowwow задание ждёт остаток и перепроверяет его через пять минут. Цена обрабатывается отдельно при проверенной связи. Для старых остановленных заданий миграция сохраняет исходные данные. Проверка обложки без выбора новых фотографий выполняется чтением. Повторять запись после неопределённого ответа нельзя.

При наличии только ссылки на проигрыватель WB замена медиа останавливается. Для полного сохранённого выбора доступна сверка без отправки. Проверка требует совпадения связи, наличия видео и совпадения фотографий по порядку. Число фото в редакторе отражает последнее чтение площадки и само по себе не означает подтверждения. Прочерк означает отсутствие данных.

При обновлении карточки Flowwow редактор повторяет чтение свойств категории после HTTP 423 с учётом Retry-After. После трёх блокировок обмен останавливается. Для сохранённого порядка из кабинета повтор доступен при совпадении привязки и отсутствии более новых правок. Перед записью редактор заново сверяет фотографии.

Если до отправки переполненной галереи Ozon сохранена новая версия карточки, редактор берёт её только при совпадении варианта, артикула, штрихкода и ID Ozon. Отдельные задания по цене, упаковке, замерам и явному выбору фото сохраняются без замены.

При сохранении карточки редактор оставляет на проверке прежние отказы по галереям и отклонённым импортам, если изменились только цена или настройки другого канала. При повторе неудачного первого поиска он сверяет текущую привязку и наличие новых правок. Flowwow после HTTP 423 при обновлении переходит к чтению результата. Для следующей текстовой правки допустим ранее подтверждённый порядок снимков того же товара, если на сайте фото не менялись и площадка вернула точно тот же набор файлов. Если в кабинете переставили те же фотографии, а порядок витрины недоступен, редактор использует последний подтверждённый порядок.

При проверке пропущенного импорта Ozon редактор сопоставляет миллиметры и граммы с отправленными значениями, а справочные характеристики сверяет по ID. При утрате номера задания проверяется существующая связанная карточка без повторного импорта. Для добавления фото в свободные места Ozon код сайта сверяется отдельно от штрихкода продавца, который должен совпасть при повторном чтении площадки.

### Сверка после изменения карточки

* У Ozon при расхождении названия и артикула в заполненной галерее или описания после пропуска импорта редактор проверяет действующий план, привязку и фактическую галерею. Если есть новая ожидающая отправка, эта проверка недоступна. Сохранённая копия атрибута 4191 больше не перекрывает текст редактора.
* У WB редактор сверяет действующие фотографии при подтверждённой связи с карточкой. Для автоматической цены отдельно проверяет расчёт и условия продавца. Проверка не отправляет цену и не меняет видео.
* Для портретных фотографий WB и Ozon допускается обрезка до 10% по каждой оси после подгонки пропорций при совпадении изображения. Такое сравнение используется только при чтении.
* При HTTP 423 на чтении карточки Flowwow редактор учитывает Retry-After и делает до трёх попыток.
* Для СБИС сверка сохранённой карточки учитывает обложку в конце ответа и изменившиеся идентификаторы изображений. В спорных случаях каждый кадр должен однозначно совпасть с соответствующей фотографией сайта. Проверка описания учитывает исправленный текст сайта при подтверждённой связи и совместимом ожидающем задании.

### Проверка после сохранения

1. Выберите размер, внесите изменения и нажмите «Сохранить». Если появляется расчёт цен, проверьте его перед подтверждением. Сообщение «Сохранено на сайте» означает, что сайт принял карточку. Результат каждой площадки отображается отдельно.
2. Если площадка обрабатывает запрос, дождитесь результата. Если Flowwow ждёт остаток, повторно сохранять товар для запуска проверки не нужно. После поступления проверьте статус. Если сверка покажет расхождение, исправьте указанное поле и сохраните карточку.
3. Для ошибки нажмите «!» в списке товаров и откройте обмен нужного размера. Проверьте указанное поле. При расхождении цен сравните расчёт с ценой продавца. При расхождении фото сначала проверьте текущий набор без замены, если такая кнопка доступна.
4. Если повтор отклонён, нажмите «Обновить статус». При повторном отказе передайте администратору артикул, размер, площадку и код запроса. Не создавайте вторую карточку для исправления связи.

При правке текста или цены без правки фотографий редактор сохраняет прежнюю галерею уже связанного WB или Ozon с общим порядком. Явная смена обложки, новая привязка и изменение списка фото по-прежнему требуют проверки. При подтверждении WB или Ozon по текущим данным редактор проверяет привязку и версию сохранённых правок перед чтением и после него. Изменение адресата прерывает сверку.

### Сопоставление в СБИС

После подтверждения новой или ранее созданной связи опубликованного варианта в live обработчик ждёт действующий ID номенклатуры и завершения публикации. Для комплекта обязательно успешное подтверждение СБИС. Поиск в единственном прайсе площадки требует точного артикула продавца и SKU Ozon или nmID WB. Дубликат, чужая привязка или необходимость выбора характеристики останавливают запись.

Для прежних связей legacy уже совпадающий товар получает matched без общей выгрузки, отсутствующая позиция получает attention без импорта. Для repair сайт запрашивает выгрузку и при совпадении. Состояние stockMatch в связях варианта показывает этап обработки, фактическое количество проверяют в кабинете. Ошибка проверки отдельной характеристики Ozon допускает сверку остатков только при совпадении идентификаторов. Ожидающая правка контента той же карточки не блокирует эту сверку и остаётся нетронутой. Смена связи, пауза публикации и запрос цены блокируют обработку.

Если новой позиции ещё нет, сервер запрашивает импорт изменений всей площадки. Повторный импорт ограничен первыми 18 проверками и интервалом пять минут. После LinkItem сервер повторно читает позицию и сверяет ID номенклатуры. При потере ответа связь повторно не записывается. После подтверждения запускается общая выгрузка остатков магазина через СБИС. Цены и настройки складов обработчик не меняет. При задержках проверки продолжаются с увеличением интервала до 20 минут, максимум 96 попыток.

### Проверка кода при сохранении

Если в локальном справочнике нет действующего кода выбранной номенклатуры, редактор в режиме live ищет его в каталоге точки. Поиск пропускает папки и частичные совпадения. Точное совпадение проверяется чтением карточки по внутреннему ID с проверкой номера и UUID. При подтверждении редактор обновляет запись справочника и сохраняет изменения одним запросом пользователя. При отсутствии товара, дубликате или конфликте связи сохранение останавливается.

### Отделить вариант

Перед отделением сохраните правки. Редактор сохраняет идентификатор варианта, артикул, штрихкод, цены, складской учёт и связи со СБИС, Ozon, WB и Flowwow. Отделение меняет владельца локальных настроек обмена и не запускает повторную публикацию. Незавершённый обмен, конфликт версии или неоднозначная внешняя привязка блокируют перенос.
