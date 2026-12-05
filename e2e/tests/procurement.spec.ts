import { expect, test, type Page, type Locator } from "@playwright/test";
import { horizontalOverflow, owner } from "./helpers";

// Навигация новой админки: разделы — ссылки бокового меню (на телефоне —
// в листе «Ещё»), редкие вкладки и действия закупок — в меню «Ещё».
async function openProcurementSection(page: Page) {
  const phone = (page.viewportSize()?.width ?? 1280) <= 760;
  if (phone) await page.getByRole("button", { name: "Ещё", exact: true }).click();
  await page
    .getByRole("navigation", { name: phone ? "Все разделы управления" : "Разделы управления" })
    .getByRole("link", { name: "Закупки", exact: true })
    .click();
}
async function openPurchaseCosts(scope: Page | Locator) {
  const section = scope.getByRole("button", { name: "Расчёт и цены", exact: true });
  await expect(section).toBeVisible();
  if ((await section.getAttribute("aria-pressed")) !== "true") await section.click();
  const details = scope.locator(".procurement-cost-details");
  await expect(details).toBeVisible();
  if (await details.getAttribute("open") === null) await details.locator("summary").click();
}
async function openPurchaseReview(scope: Page | Locator) {
  await scope.getByRole("button", { name: "Сверка", exact: true }).click();
}
async function openPurchaseDocuments(scope: Page | Locator) {
  await scope.getByRole("button", { name: "Документы", exact: true }).click();
}
async function procurementAction(page: Page, name: string) {
  if (name === "Загрузить инвойс") { await page.getByRole("button", {name: "Загрузить инвойс / счёт", exact:true}).click(); return; }
  await page.locator(".procurement-tabs .ws-more-menu > summary").click();
  await page.getByRole("button", { name, exact: true }).click();
}
async function procurementTab(page: Page, name: string) {
  await page.locator(".procurement-tabs .ws-more-menu > summary").click();
  await page.getByRole("button", { name, exact: true }).click();
}


async function openCalculatorSettings(page: Page) {
  await page.goto("/admin?section=procurement&view=settings");
  const settings=page.getByRole("link",{name:"Открыть настройки калькулятора в разделе «Настройки → Маркетплейсы»",exact:true});
  await expect(settings).toHaveAttribute("href","/admin?section=settings&settingsTab=marketplaces");
  await settings.click();
  await expect(page).toHaveURL(/section=settings&settingsTab=marketplaces/);
  await expect(page.getByRole("navigation",{name:"Разделы настроек"}).getByRole("button",{name:"Маркетплейсы",exact:true})).toHaveAttribute("aria-pressed","true");
}


test("@desktop trolley can be saved without overwriting missing invoice dimensions",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,missingTrolley:true,currency:"EUR"});
 await page.goto("/admin?section=procurement&order=4");
 const order=page.getByRole("dialog",{name:"Закупка № 4",exact:true});
 await order.getByRole("button",{name:"Указать телегу",exact:true}).click();
 const form=page.getByRole("dialog",{name:"Указать телегу",exact:true});
 await form.getByLabel("Номер телеги").fill("2");
 await form.getByRole("button",{name:"Указать телегу",exact:true}).click();
 await expect(order.getByRole("button",{name:"Перейти к расчёту",exact:true})).toBeVisible();
});

test("@desktop @phone assortment waits for arrival and distributes into existing cards",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,catalogMatch:true,currency:"EUR"});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const order=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 await openPurchaseCosts(order);
 await order.getByRole('textbox',{name:'Курс оплаты',exact:true}).fill('123');
 await openPurchaseReview(order);
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 const row=order.getByRole('row').filter({hasText:'Бонсай Зантоксилум D15'});
 await row.getByRole('button',{name:'Способ приёмки',exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'Способ приёмки',exact:true});
 await dialog.getByRole('combobox',{name:'Способ приёмки растения'}).selectOption('assortment');
 await dialog.getByRole('button',{name:'Сохранить способ приёмки',exact:true}).click();
 await expect(dialog).toBeHidden();
 await openPurchaseCosts(order);
 await expect(order.getByRole('textbox',{name:'Курс оплаты',exact:true})).toHaveValue('123');
 await openPurchaseReview(order);
 await expect(row).toContainText('Разобрать после приезда');
 await expect(row).toContainText('Распределено 0 / 60 шт.');
 await order.getByRole('button',{name:'Приёмка',exact:true}).click();
 const mixes=order.getByRole('region',{name:'Разбор миксов'});
 await expect(mixes).toContainText('60 шт.');
 await mixes.getByRole('button',{name:'Разобрать микс',exact:true}).click();
 await dialog.getByRole('textbox',{name:'Поиск карточки для разбора'}).fill('Bonsai');
 await dialog.getByRole('button',{name:'Добавить',exact:true}).click();
 const qty=dialog.getByRole('textbox',{name:'Количество: Bonsai Zantaxilum D15',exact:true});
 await qty.fill('61');
 await expect(dialog.getByRole('button',{name:'Сохранить распределение',exact:true})).toBeDisabled();
 await qty.fill('59');
 await expect(dialog.getByRole('button',{name:'Сохранить распределение',exact:true})).toBeDisabled();
 await qty.fill('60');
 await dialog.getByRole('button',{name:'Сохранить распределение',exact:true}).click();
 await expect(dialog).toBeHidden();
 await expect(mixes).toContainText('распределено 60 из 60 шт.');
 await expect(mixes.getByRole('button',{name:'Подготовить поступление миксов в СБИС'})).toBeDisabled();
 await openPurchaseReview(order);
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 await expect(row).toContainText('Распределено 60 / 60 шт.');
 await page.reload();
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 await expect(page.getByRole('dialog',{name:'Закупка № 4',exact:true}).getByRole('row').filter({hasText:'Бонсай Зантоксилум D15'})).toContainText('Bonsai Zantaxilum D15: 60 шт.');
});

test("@desktop @phone main receipt and completed mixes use separate Saby documents", async ({page}) => {
  await mockProcurement(page, {invoicePicker:true, catalogMatch:true, splitReceipts:true});
  await page.goto("/admin?section=procurement&order=4");
  const order = page.getByRole("dialog",{name:"Закупка № 4",exact:true});
  const mainButton = order.getByRole("button",{name:"Подготовить поступление СБИС",exact:true});
  await expect(mainButton).toBeEnabled();
  await mainButton.click();
  const confirmMain = order.getByRole("button",{name:"Создать поступление в СБИС",exact:true});
  page.once("dialog", dialog => dialog.accept());
  await confirmMain.click();
  await expect(confirmMain).toHaveCount(0);
  await expect(mainButton).toHaveCount(0);
  await expect(order.getByRole("button",{name:"Завершить приёмку",exact:true})).toHaveCount(0);
  await order.getByRole("button",{name:"Приёмка",exact:true}).click();
  const mixes = order.getByRole("region",{name:"Разбор миксов"});
  const prepareMix = mixes.getByRole("button",{name:"Подготовить поступление миксов в СБИС",exact:true});
  await expect(mixes).toContainText("Микс фикусов · распределено 1 из 1 шт.");
  await expect(prepareMix).toHaveCount(0);
  await mixes.getByRole("button",{name:"Разобрать микс",exact:true}).click();
  const editor = page.getByRole("dialog",{name:"Способ приёмки",exact:true});
  await editor.getByRole("textbox",{name:"Поиск карточки для разбора"}).fill("Bonsai");
  await editor.getByRole("button",{name:"Добавить",exact:true}).click();
  await editor.getByRole("textbox",{name:"Количество: Bonsai Zantaxilum D15",exact:true}).fill("60");
  await editor.getByRole("button",{name:"Сохранить распределение",exact:true}).click();
  await expect(prepareMix).toBeEnabled();
  await prepareMix.click();
  await expect(mixes.getByRole("heading",{name:"Поступление миксов в СБИС"})).toBeVisible();
  await expect(mixes).toContainText("Bonsai Zantaxilum D15");
  await expect(prepareMix).toHaveCount(0);
  page.once("dialog", dialog => dialog.accept());
  await mixes.getByRole("button",{name:"Создать поступление в СБИС",exact:true}).click();
  await expect(mixes).toContainText("Проведение подтверждено");
  await expect(order.getByRole("button",{name:"Завершить приёмку",exact:true})).toBeEnabled();
});

test("@desktop @phone accidental card can be detached while waiting for a new Saby card",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,catalogMatch:true});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const order=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 const row=order.getByRole('row').filter({hasText:'Bonsai Zantaxilum'});
 await row.getByRole('button',{name:'Выбрать карточку сайта',exact:true}).click();
 await page.getByRole('dialog',{name:'Выбрать карточку сайта',exact:true}).getByRole('button',{name:'Выбрать',exact:true}).click();
 await expect(row).toContainText('Bonsai Zantaxilum D15');
 await row.getByRole('button',{name:'Способ приёмки',exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'Способ приёмки',exact:true});
 await dialog.getByRole('combobox',{name:'Способ приёмки растения'}).selectOption('awaiting_catalog');
 await dialog.getByRole('button',{name:'Сохранить способ приёмки',exact:true}).click();
 await expect(dialog).toBeHidden();
 await expect(row).toContainText('Ожидает карточку сайта');
 await expect(row).not.toContainText('Bonsai Zantaxilum D15');
 await expect(row).toContainText('60 шт.');
 await page.reload();
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 await expect(page.getByRole('dialog',{name:'Закупка № 4',exact:true}).getByRole('row').filter({hasText:'Bonsai Zantaxilum'})).toContainText('Ожидает карточку сайта');
});

test("@desktop @phone invoice match exposes missing site card and resolves it inside purchase",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,catalogMatch:true});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const order=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 const sabyTab = order.getByRole('tab',{name:'Без карточки сайта 1',exact:true});
 await sabyTab.click();
 await expect(sabyTab).toHaveAttribute('aria-selected','true');
 const row=order.getByRole('row').filter({hasText:'Бонсай Зантоксилум D15'});
 await expect(row).toContainText('Совпадает');
 await expect(row).toContainText('Выберите карточку сайта');
 await row.getByRole('button',{name:'Выбрать карточку сайта',exact:true}).click();
 const picker=page.getByRole('dialog',{name:'Выбрать карточку сайта',exact:true});
 await expect(picker).toBeVisible();
 const box=await picker.boundingBox();const viewport=page.viewportSize()!;
 expect(box!.y).toBeGreaterThanOrEqual(0);expect(box!.y+box!.height).toBeLessThanOrEqual(viewport.height);
 await picker.getByRole('button',{name:'Выбрать',exact:true}).click();
 await expect(picker).toBeHidden();
 await expect(order.getByText('Не выбраны товары СБИС: 1',{exact:true})).toHaveCount(0);
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 const matched=order.getByRole('row').filter({hasText:'Bonsai Zantaxilum'});
 await expect(matched).toContainText('Bonsai Zantaxilum D15');
 await expect(matched).toContainText('60 шт.');
 await page.reload();
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 await expect(page.getByRole('dialog',{name:'Закупка № 4',exact:true}).getByRole('row').filter({hasText:'Bonsai Zantaxilum'})).toContainText('Bonsai Zantaxilum D15');
 await matched.locator(".procurement-row-more > summary").click();
 await matched.getByRole("button",{name:"Сменить карточку сайта",exact:true}).click();
 const replacement=page.getByRole("dialog",{name:"Сменить карточку сайта",exact:true});
 await replacement.getByLabel("Название или артикул на сайте").fill("16");
 await expect(replacement.getByText("Артикул 16",{exact:true})).toBeVisible();
 await replacement.getByRole("button",{name:"Выбрать",exact:true}).click();
 await expect(replacement).toBeHidden();
 await expect(matched).toContainText("Алоказия микс");
 await expect(matched).toContainText("Bonsai Zantaxilum");
 await expect(matched).toContainText("60 шт.");
});

test("@desktop @phone lines only in the invoice are not counted again in the Saby queue", async ({ page }) => {
  await mockProcurement(page, { invoicePicker: true, catalogMatch: true, mixedReview: true });
  await page.goto("/admin?section=procurement&order=4");
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
  const order = page.getByRole("dialog", { name: "Закупка № 4", exact: true });
  const pending = order.getByRole("tab", { name: "Только в инвойсе 30", exact: true });
  await expect(order.getByRole("tab",{name:/^Требуют решения/})).toHaveAttribute("aria-selected", "true");
  await expect(order.getByText("Не выбраны товары СБИС: 31", { exact: true })).toHaveCount(0);
  await order.getByRole("tab", { name: "Без карточки сайта 1", exact: true }).click();
  const rows = order.getByRole("tabpanel").locator("tbody > tr");
  await expect(rows).toHaveCount(1);
  await expect(rows).toContainText("Бонсай Зантоксилум D15");
  await pending.click();
  await expect(rows).toHaveCount(5);
  await expect(rows.first()).toContainText("Added invoice 1");
});

test("@desktop @phone manager can inspect incoming plants without editing controls",async({page})=>{
 await mockProcurement(page,{manager:true,invoicePicker:true});
 await page.goto('/admin?section=procurement&order=4');
 await expect(page.getByRole('heading',{name:'TEST-100',exact:true})).toBeVisible();
 await page.getByRole('textbox',{name:'Поиск растения в закупке'}).fill('Нижняя строка');
 await expect(page.getByRole('row').filter({hasText:'Нижняя строка без инвойса'})).toContainText('60');
 await expect(page.getByRole('button',{name:'Рассчитать',exact:true})).toHaveCount(0);
 await expect(page.getByRole('button',{name:'Выгрузить на Flowwow',exact:true})).toHaveCount(0);
 await expect(page.getByRole('button',{name:'Отменить закупку',exact:true})).toHaveCount(0);
 await page.getByRole('button',{name:'Закрыть закупку',exact:true}).click();
 await expect(page.getByRole('button',{name:'Создать закупку',exact:true})).toHaveCount(0);
 await expect(page.getByRole('button',{name:'Загрузить инвойс',exact:true})).toHaveCount(0);
});

test("@desktop @phone several invoice rows fulfil one planned quantity",async({page})=>{
 await mockProcurement(page,{invoicePicker:true});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 await page.getByRole('dialog',{name:'Закупка № 4',exact:true}).getByRole('tab',{name:'Только в закупке 1',exact:true}).click();
 await page.getByRole('button',{name:'Выбрать из инвойса',exact:true}).click();
 const picker=page.getByRole('dialog',{name:'Выбрать строки инвойса',exact:true});
 for(const id of [2000,2001,2002])await picker.getByRole('checkbox',{name:new RegExp(`Добавить строку ${id}:`)}).check();
 await expect(picker.getByText('Выбрано: 3 · +60 шт. · итог 60 / 60 шт.',{exact:true})).toBeVisible();
 await picker.getByRole('button',{name:'Сопоставить выбранные',exact:true}).click();
 await expect(picker).toBeHidden();
 await page.getByRole('dialog',{name:'Закупка № 4',exact:true}).getByRole('tab',{name:/^Все /}).click();
 await page.getByLabel('Поиск строки закупки').fill('Нижняя строка');
 await expect(page.getByRole('row').filter({hasText:'Нижняя строка без инвойса'})).toContainText('60 шт.');
});

test("@desktop @phone manually select an invoice with an existing site card", async ({ page }) => {
  await mockProcurement(page, { invoicePicker: true, acceptedInvoice: true });
  await page.goto("/admin?section=procurement&order=4");
  await page.getByRole("button", { name: "Выбрать из инвойса", exact: true }).click();
  const picker = page.getByRole("dialog", { name: "Выбрать строки инвойса", exact: true });
  const conflicting = picker.getByRole("row").filter({hasText: "Added invoice 2"});
  await expect(conflicting).toContainText("Выбрана другая карточка товара");
  await expect(conflicting.getByRole("button")).toHaveCount(0);
  await picker.getByLabel("Поиск строки инвойса").fill("Бирючина");
  const candidate = picker.getByRole("row").filter({hasText: "Added invoice 1"});
  await expect(candidate).toContainText("Бирючина китайская");
  await candidate.getByRole("button", { name: "Сопоставить", exact: true }).click();
  await expect(picker).toBeHidden();
  await expect(page.getByRole("button", { name: "Выбрать из инвойса", exact: true })).toHaveCount(0);
});

async function mockProcurement(page: import("@playwright/test").Page, options: { flowwowPrices?: "ready_to_receive" | "received"; marketplaceFeedback?: boolean; splitReceipts?: boolean; missingTrolley?: boolean; sizeDefaults?: boolean; firstSabyPrices?: boolean; blockers?: string[] | null; currency?: "RUB" | "EUR"; anotherRecommendation?: boolean; mixedRecommendations?: boolean; requestError?: string; invoicePicker?: boolean; acceptedInvoice?: boolean; catalogMatch?: boolean; manager?: boolean; receivingTabs?: boolean; dimensionReview?: boolean; unified?:boolean; unifiedReceived?:boolean; salesReview?:boolean; mixedReview?: boolean } = {}) {
  const procurement = {
    summary: { openOrders: 1, unresolvedAliases: 12, availabilityChecks: 3, openRequests: 2 },
    integrations: { wb: true, ozon: false, saby: false },
    settings: { economics:{monthlyFixedCostsRub:300000,channels:{}},version: 1, defaultExchangeRate: 1, trolleyCostCurrency: 0, trolleyCostRub: 63700, trolleyVolumeCm3: 1, trolleyFillRatio: 1, returnLossRate: 0, marketplaceCostRate: 0, taxRate: 0, reserveRate: 0, packageRub: 0, priceChangeThreshold: .1, marketplaceStrikeMarkup: 0, recommendationDays: 30, targetCoverDays: 30, retailMarkupMultiplier: 2.1, roundPrices: true },
    suppliers: [{ id: 1, name: "Тестовый поставщик", kind: "domestic", countryCode: "RU", defaultCurrency: "RUB", active: true, createdAt: "2026-08-10T12:00:00Z" }, { id: 2, name: "Другой поставщик", kind: "domestic", countryCode: "RU", defaultCurrency: "RUB", active: true, createdAt: "2026-08-10T12:00:00Z" }],
    orders: [{ id: 4, supplierId: 1, supplierName: "Тестовый поставщик", orderNumber: "TEST-100", documentNumber: "", sourceKind: "payment_invoice", currency: options.currency || "RUB", status: "draft", lines: 5, units: 20, total: 10000, unmatched: 2, createdAt: "2026-08-10T12:00:00Z" }],
    documents: [{ id: 7, supplierId: 1, supplierName: "Тестовый поставщик", orderId: 4, fileName: "test.pdf", parserKind: "domestic_payment_invoice", parseStatus: "review", arithmeticStatus: "ok", documentNumber: "TEST-100", documentDate: "2026-08-07", currency: "RUB", lines: 5, units: 20, productSubtotal: 10000, packageTotal: 0, documentTotal: 10000, calculatedTotal: 10000, parseError: "", createdAt: "2026-08-10T12:00:00Z" }],
    review: [{ id: 9, supplierId: 1, supplierName: "Тестовый поставщик", rawName: "Тестовая строка D10", supplierArticle: "", potDiameterCm: 10, suggestedSabyId: "TEST-SABY-1", suggestedSabyName: "Тестовый товар D10", matchStatus: "suggested", confidence: 0.52, availabilityStatus: "unknown" }],
    requests: [] as Array<Record<string, unknown>>, availability: [] as Array<Record<string, unknown>>, recommendations: [
      { aliasId: 9, supplierId: 1, sabyId: "TEST-SABY-1", name: "Тестовый товар D10", supplierArticle: "SUP-1", dutchName: "Цитрус", potDiameterCm: 12, heightCm: 35, lastUnitPrice: 5.3, availability: "available", balance: 0, observedStockDays: 30, inStockDays: 11, incoming: 0, siteSales: 2, sabySales: 5, wbSales: 1, ozonSales: 0, totalSales: 8, customerRequests: 0, staffRequests: 0, openRequests: 0, minimumOrderQty: 6, orderMultiple: 6, suggestedQty: 12, dailySales: 0.27, daysOfCover: 7.5, status: "recommended", reason: "Расположен в разделе «Распродали»" },
      { aliasId: 10, supplierId: 1, sabyId: "TEST-SABY-2", name: "Товар уже едет", supplierArticle: "SUP-2", availability: "available", balance: 0, incoming: 6, siteSales: 0, sabySales: 4, wbSales: 0, ozonSales: 0, totalSales: 4, customerRequests: 0, staffRequests: 0, openRequests: 0, minimumOrderQty: 1, orderMultiple: 1, suggestedQty: 0, dailySales: 0.13, daysOfCover: 0, status: "already_ordered", reason: "Уже заказано 6 шт.; повторная закупка исключена" },
    ],
    salesSync: [
      { channel: "saby", status: "ok", lastSuccessAt: "2026-08-10T12:00:00Z", lastError: "", rowsSynced: 120, periodFrom: "2025-08-11", periodTo: "2026-08-10", latestSale: "2026-08-10" },
      { channel: "site", status: "ok", lastSuccessAt: "2026-08-10T12:00:00Z", lastError: "", rowsSynced: 12, periodFrom: "2025-08-11", periodTo: "2026-08-10", latestSale: "2026-08-09" },
      { channel: "wb", status: "disabled", lastError: "", rowsSynced: 0, periodFrom: "", periodTo: "", latestSale: "" },
      { channel: "ozon", status: "disabled", lastError: "", rowsSynced: 0, periodFrom: "", periodTo: "", latestSale: "" },
    ],
    integrationHealth: [
      { channel: "wb", configured: true, lastError: "" },
      { channel: "ozon", configured: true, lastError: "" },
      { channel: "saby", configured: false, lastError: "" },
    ],
  };
  procurement.documents.push({...procurement.documents[0], id:8, orderId:999, documentNumber:"OTHER-ORDER", fileName:"other-order.pdf"});
  if (options.anotherRecommendation || options.mixedRecommendations) procurement.recommendations.push({ aliasId: 11, supplierId: options.mixedRecommendations ? 2 : 1, sabyId: "TEST-SABY-3", name: "Олива D18", supplierArticle: "SUP-3", dutchName: "Олива", potDiameterCm: 18, heightCm: 55, lastUnitPrice: 10, availability: "available", balance: options.mixedRecommendations ? 0 : 4, incoming: 0, siteSales: 2, sabySales: 0, wbSales: 0, ozonSales: 0, totalSales: 2, customerRequests: 0, staffRequests: 0, openRequests: 0, minimumOrderQty: 1, orderMultiple: 1, suggestedQty: 2, dailySales: 0.1, daysOfCover: 4, status: "recommended", reason: "Есть спрос" });
  const orderDetail = {
    order: procurement.orders[0], costs: { exchangeRate: 1, trolleyCostCurrency: 0, trolleyCostRub: 0, deliveryToMoscowRub: 0, deliveryToRyazanRub: 0 },
    validation: { canCalculate: false, canPrepareActions: false, blockers: options.blockers === undefined ? ["Не загружен инвойс или счёт", "Не выбраны товары СБИС: 2"] : options.blockers, arithmeticMismatch: 0, comparisonMismatch: 0, missingDimensions: 0, missingLoadUnits: 0, invalidLines: 0, unmatched: 2, trolleyCount: 0, expectedTrolleyRub: 0, allocatedTrolleyRub: 0, expectedRyazanRub: 0, allocatedRyazanRub: 0 },
    lines: [] as Array<Record<string, unknown>>, batches: [],
  };
  if(options.unified)Object.assign(procurement.settings.economics,{unified:{enabled:true,markupRate:.6,materialsRub:100,smallBoxRub:30,mediumBoxRub:45,largeBoxRub:60,wbFirstLiterRub:78.2,wbAdditionalLiterRub:23.8,wbHandlingRub:10,verifiedAt:"2026-10-19",norms:[{maxLiters:9,ozonRub:256.35,samples:45}]}});
  if(options.unified)Object.assign(orderDetail,{unifiedPreview:{version:7,markupRate:.6,fixedRub:300000,units:3,pricedUnits:3,contributionRub:360,lines:[{variantId:777,name:"Unified plant D12",quantity:3,costRub:200,quotes:{wb:{priceRub:1705,contributionRub:120.375,missing:[],costs:{packagingRub:145,logisticsRub:278.6},package:{lengthCm:15,widthCm:15,heightCm:40,source:"WB"}},ozon:{priceRub:2191,contributionRub:120.275,missing:[],costs:{packagingRub:145,logisticsRub:256.35}}}}]}});
  if(options.marketplaceFeedback) {
    Object.assign(orderDetail, {unifiedPreview:{
      units:6, pricedUnits:0,version:7,markupRate:.6,fixedRub:300000,contributionRub:0,
      lines:[
        {variantId:777,name:"Unified plant D12",quantity:3,costRub:80,marketplaceLinks:{ozon:true,wb:false},quotes:{ozon:{priceRub:2191,contributionRub:80,missing:[]},wb:{missing:["нет тарифа"]}}},
        {variantId:781,name:"Араукария",quantity:2,costRub:80,marketplaceLinks:{ozon:false,wb:false},quotes:{ozon:{missing:["для такого объёма коробки ещё нет норматива Ozon"]}}},
        {variantId:782,name:"Ликуала",quantity:1,costRub:200,marketplaceLinks:{ozon:true,wb:false},quotes:{ozon:{missing:["для такого объёма коробки ещё нет норматива Ozon"],package:{lengthCm:40,widthCm:50,heightCm:20,source:"PIM"}}}},
      ],
    },batches:[{id:80,kind:"prices",status:"processing",createdAt:"2026-12-03T19:00:00Z",items:[
      {id:801,lineId:1001,channel:"wb",status:"skipped",productName:"Араукария",externalArticle:"",newValue:222,errorMessage:"Не заполнен WB nmID. Нажмите Сопоставить из зеркала."},
      {id:802,lineId:1002,channel:"wb",status:"queued",productName:"Азалия",externalArticle:"1202",newValue:320,errorMessage:""},
      {id:803,lineId:1003,channel:"wb",status:"processing",productName:"Фикус",externalArticle:"1203",newValue:480,errorMessage:""},
    ]}]});
  }
  if(options.unifiedReceived)procurement.orders[0].status="received";
  if (options.invoicePicker) {
    procurement.orders[0].status = "review";
    const baseLine = { supplierCategory: "Растения", orderedQuantity: 1, invoicedQuantity: 1, expectedUnitPrice: 4.85, unitPrice: 4.85, potDiameterCm: 14, heightCm: 40, packageCount: 1, unitsPerPackage: 1, loadUnit: "shelf", comparisonAccepted: false, currentRetailRub: 0, matchStatus: "confirmed" };
    orderDetail.lines = [
      ...Array.from({ length: 60 }, (_, index) => ({ ...baseLine, id: index + 1, canonicalVariantId: index + 101, dimensionsReviewed: true, rawName: `Товар ${index + 1}`, sabyName: `Товар ${index + 1}`, sabyId: `SABY-${index + 1}`, invoiceRawName: `Invoice ${index + 1}`, reconciliationStatus: "matched" })),
      { ...baseLine, id: 1001, rawName: "Нижняя строка без инвойса", sabyName: "Нижняя строка без инвойса", sabyId: "SABY-MISSING", orderedQuantity:60, invoicedQuantity: null, reconciliationStatus: "missing" },
      ...Array.from({ length: 30 }, (_, index) => ({ ...baseLine, id: index + 2000, matchAlias: {id:index+2000}, rawName: `Добавлено ${index + 1}`, invoiceRawName: `Added invoice ${index + 1}`, sabyId: "", orderedQuantity: 0, invoicedQuantity: index<3?[10,20,30][index]:1, reconciliationStatus: "added" })),
    ];
  }
  if (options.acceptedInvoice) {
    orderDetail.lines = orderDetail.lines.filter(line => line.id === 1001 || line.id === 2000 || line.id === 2001);
    Object.assign(orderDetail.lines.find(line => line.id === 2001)!, {comparisonAccepted: true, canonicalVariantId: 778, catalogueName: "Сагереция чайная"});
    Object.assign(orderDetail.lines.find(line => line.id === 2000)!, {comparisonAccepted: true, canonicalVariantId: 777, catalogueName: "Бирючина китайская"});
    Object.assign(orderDetail.lines.find(line => line.id === 1001)!, {canonicalVariantId: 777});
  }
  if (options.missingTrolley) {
    orderDetail.lines = [{...orderDetail.lines[0], id:1001, invoiceDocumentId:7, invoicePotDiameterCm:12, catalogueHeightCm:30, loadUnit:""}];
    Object.assign(orderDetail.validation,{missingLoadUnits:1,unmatched:0,blockers:["Не указана телега: 1"]});
  }
  if (options.receivingTabs) {
    Object.assign(orderDetail.lines[0], {receivingMode:"assortment",receivingAllocations:[]});
    Object.assign(orderDetail.lines[1], {receivingMode:"customer_handoff",customerHandedOver:false});
    Object.assign(orderDetail.lines[2], {receivingMode:"customer_handoff",customerHandedOver:true});
    Object.assign(orderDetail.lines[3], {receivingMode:"assortment",receivingAllocations:[{sabyId:"SABY-4",quantity:1,name:"Товар 4"}]});
    Object.assign(orderDetail.lines[4], {receivingMode:"assortment",invoiceExcluded:true});
  }
  if (options.catalogMatch) {
    const line=orderDetail.lines.find(line=>line.id===1001)!;
    Object.assign(line,{rawName:"Бонсай Зантоксилум D15",sabyName:"",sabyId:"",supplierArticle:"BONSAI",invoiceRawName:"Bonsai Zantaxilum",invoicedQuantity:60,matchStatus:"unmatched",reconciliationStatus:"matched",matchAlias:{...procurement.review[0],id:9,rawName:"Bonsai Zantaxilum",matchStatus:"unmatched"}});
    orderDetail.validation.unmatched=1;
    orderDetail.validation.blockers=["Не выбраны товары СБИС: 1"];
  }
  if (options.splitReceipts) {
    orderDetail.order.status="ready_to_receive";
    const mix=orderDetail.lines.find(line=>line.id===1001)!;
    Object.assign(mix,{receivingMode:"assortment",receivingAllocations:[],matchStatus:"deferred"});
    const sortedMix={...orderDetail.lines[1],invoiceRawName:"Микс фикусов",receivingMode:"assortment",matchStatus:"deferred",receivingAllocations:[{sabyId:"SABY-3",quantity:1,name:"Фикус"}]};
    orderDetail.lines=[orderDetail.lines[0],sortedMix,mix];
    Object.assign(orderDetail.validation,{canPrepareReceipt:true,canCalculate:true,canPrepareActions:true,pendingAssortments:1,canPrepareMixReceipt:false,canCompleteReceipt:false,blockers:[],unmatched:0});
  }
  if (options.mixedReview) {
    for (const line of orderDetail.lines.filter(line => line.reconciliationStatus === "added")) {
      line.matchStatus = "unmatched";
    }
    orderDetail.validation.unmatched = 31;
    orderDetail.validation.blockers = ["Не выбраны товары СБИС: 31"];
  }
  if(options.dimensionReview) {
    const first=orderDetail.lines[0];
    orderDetail.lines=[
      {...first,id:1001,dimensionsReviewed:false,rawName:"Бонсай D10",sabyName:"Бонсай D10",catalogueLabel:"D10",potDiameterCm:12,heightCm:20,matchAlias:{potDiameterCm:12,heightCm:20},dimensionWarning:"Карточка D10, инвойс D12: проверьте вариант товара."},
      {...first,id:1002,dimensionsReviewed:false,rawName:"Непентес микс",sabyName:"",receivingMode:"customer_handoff",matchStatus:"deferred",potDiameterCm:12,heightCm:40,matchAlias:{potDiameterCm:9,heightCm:20},dimensionWarning:"Размеры отличаются от инвойса: проверьте фактические размеры"},
      {...first,id:1003,rawName:"Исключённая строка",invoiceExcluded:true,dimensionWarning:"Карточка D10, инвойс D12"},
      {...first,id:1004,rawName:"Проверенная строка",dimensionsReviewed:true,dimensionWarning:""},
    ];
    Object.assign(orderDetail.lines[0],{canonicalVariantId:901,invoiceDocumentId:7,catalogueName:"Бонсай D10",cataloguePotDiameterCm:10,catalogueHeightCm:20,invoicePotDiameterCm:12,invoiceHeightCm:20,matchStatus:"confirmed",receivingMode:"catalog"});
    orderDetail.validation.unmatched=0;
    orderDetail.validation.blockers=options.blockers||[];
    orderDetail.validation.canCalculate=!orderDetail.validation.blockers.length;
    await page.exposeFunction("procurementDimensionFixture",(path:string,rawBody:string)=>{
      if(path.endsWith("/measurements")) {
        const {items}=JSON.parse(rawBody);
        if(items.length!==1 || items[0].lineId!==1001 || items[0].previousPotDiameterCm!==10)throw new Error("Unexpected receipt selection");
        Object.assign(orderDetail.lines[0],{receiptPotDiameterCm:items[0].potDiameterCm,receiptHeightCm:items[0].heightCm,cataloguePotDiameterCm:items[0].potDiameterCm,catalogueHeightCm:items[0].heightCm});
      }
      return orderDetail;
    });
  }
  if(options.sizeDefaults) Object.assign(procurement.recommendations[0],{potDiameterCm:null,heightCm:null});
  if (options.salesReview) Object.assign(procurement.salesSync.find(item=>item.channel==="ozon")!, {
    status:"ok",lastSuccessAt:"2026-08-10T12:00:00Z",rowsUnlinked:1,
  });
  const dashboard = {
      user: { fullName: "Тестовый владелец" }, role: "owner",
      permissions: ["dashboard.read", "procurement.read", "procurement.edit", "integrations.edit", "catalog.delete"],
      dashboard: { products: 331, variants: 331, orders: 0, customers: 0, wholesalePending: 0, lastSync: null, recentOrders: [] },
  };
  if(options.manager){dashboard.role="manager";dashboard.permissions=["dashboard.read","procurement.read"];procurement.orders[0].status="review";}
  // Install the API stub inside the page before React starts. WebKit handles
  // route interception differently after state transitions, while fetch is
  // identical across the browsers this layout suite covers.
  // Keep the mock backend outside the document so reloading the UI does not
  // reset saved data. PostgreSQL tests separately verify durable storage.
  if(options.catalogMatch) await page.exposeFunction("procurementFixture",(path:string,rawBody:string)=>{
    if(path==="/api/v1/admin/procurement")return procurement;
    if(path==="/api/v1/admin/procurement/orders/4")return orderDetail;
    const body=JSON.parse(rawBody || "{}");
    if(options.splitReceipts && path.endsWith("/batches")){
      const isMix=body.kind==="mix_receipt";
      const batches=orderDetail.batches as Array<Record<string,unknown>>;
      if(!["receipt","mix_receipt"].includes(body.kind) || batches.some(batch=>batch.kind===body.kind) || (isMix && orderDetail.validation.pendingAssortments))throw new Error("Unexpected receipt scope");
      const id=isMix?82:81;
      const batch={id,kind:body.kind,status:"draft",createdAt:"2026-12-04T00:00:00Z",items:[{id,lineId:isMix?1001:1,channel:"saby_receipt",receiptScope:isMix?"mixes":"regular",productName:isMix?"Bonsai Zantaxilum D15":"Товар 1",quantity:isMix?60:1,status:"draft",errorMessage:""}]};
      batches.push(batch);
      return {batch};
    }
    if(options.splitReceipts && path.endsWith("/approve")){
      const id=Number(path.split("/").at(-2));
      const batch=(orderDetail.batches as Array<{id:number;status:string;items:Array<{status:string}>}>).find(row=>row.id===id)!;
      batch.status="completed"; batch.items[0].status="completed";
      if(id===82)Object.assign(orderDetail.validation,{canCompleteReceipt:true,canPrepareMixReceipt:false});
      return {batch};
    }
    const line=orderDetail.lines.find(line=>line.id===1001)!;
    if(path.endsWith("/aliases/9")){
      if(body.matchStatus!=="confirmed" || ![16,777].includes(body.variantId) || body.orderLineId!==1001)throw new Error("Wrong site candidate");
      Object.assign(line,{sabyId:"TEST-SABY-BONSAI",sabyCode:"X616872557",sabyName:"Bonsai Zantaxilum D15",catalogueName:"Bonsai Zantaxilum D15",canonicalVariantId:777,matchStatus:"confirmed",receivingMode:"catalog"});
      if(body.variantId===16)Object.assign(line,{canonicalVariantId:16,catalogueName:"Алоказия микс",sabyName:"Алоказия микс",sabyId:"750"});
      Object.assign(orderDetail.validation,{pendingCatalog:0});
      procurement.review=[];procurement.summary.unresolvedAliases=0;
    }else if("channelCosts" in body || "retailOverrideRub" in body){
      Object.assign(line,body);
    }else{
      Object.assign(line,{receivingMode:body.receivingMode,matchStatus:body.receivingMode==="catalog"?"unmatched":"deferred",receivingAllocations:(body.receivingAllocations || []).map((part:{sabyId:string;quantity:number})=>({...part,name:"Bonsai Zantaxilum D15",code:"X616872557"}))});
    }
    if(body.receivingMode==="awaiting_catalog"){
      Object.assign(line,{sabyId:"",sabyName:"",sabyCode:"",catalogueName:"",canonicalVariantId:undefined});
      Object.assign(orderDetail.validation,{pendingCatalog:1});
    }
    orderDetail.validation.pendingAssortments=line.receivingMode==="assortment" && (line.receivingAllocations || []).reduce((sum,part)=>sum+part.quantity,0)!==line.invoicedQuantity?1:0;
    orderDetail.validation.unmatched=0;orderDetail.validation.blockers=[];
    if(options.splitReceipts)Object.assign(orderDetail.validation,{canPrepareMixReceipt:orderDetail.validation.pendingAssortments===0});
    return orderDetail;
  });
  if (options.firstSabyPrices) {
    orderDetail.order.status = "received";
    orderDetail.lines = Array.from({length: 8}, (_,index) => ({id:index+1,
      sabyId:`NEW-${index+1}`,sabyCode:`X${index+1}`,sabyName:`Новый товар ${index+1}`,
      rawName:`Новый товар ${index+1}`,quantity:2,orderedQuantity:0,invoicedQuantity:2,
      reconciliationStatus:"matched",matchStatus:"confirmed",receivingMode:"catalog",
      unitPrice:350,unitCostRub:350,currentRetailRub:0,proposedRetailRub:636+index}));
    orderDetail.lines.push({...orderDetail.lines[0],id:9,sabyId:"EXISTING",canonicalVariantId:99});
  }
  if (options.flowwowPrices) orderDetail.order.status = options.flowwowPrices;
  await page.addInitScript(({ user, dashboard, procurement, orderDetail, requestError, catalogMatch, dimensionReview, sizeDefaults, splitReceipts, marketplaceFeedback, flowwowPrices }) => {
    const originalFetch = window.fetch.bind(window);
    let salesResolved = false;
    let salesIgnored = false;
    const sabyExports: unknown[] = [];
    const otherPriceWrites: string[] = [];
    Object.assign(window, { sabyExports, otherPriceWrites });

    const drafts: Array<{ id: number; title: string; payload: unknown; createdAt: string; updatedAt: string }> = [];
    const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), {
      status: 200, headers: { "Content-Type": "application/json" },
    }));
    window.fetch = (input, init) => {
      const raw = typeof input === "string" ? input : input instanceof Request ? input.url : input.toString();
      const path = new URL(raw, window.location.origin).pathname;
      if (path.endsWith("/flowwow-prices")) {
        return flowwowPrices ? originalFetch(input, init) : json({ items: [], fingerprint: "" });
      }
      if (flowwowPrices && path.includes("/procurement/") && init?.method && init.method !== "GET") {
        otherPriceWrites.push(path);
        throw new Error("Неожиданная запись в закупку: " + path);
      }
      if(dimensionReview && (path === "/api/v1/admin/procurement/orders/4" || path === "/api/v1/admin/procurement/orders/4/measurements")) {
        return (window as unknown as {procurementDimensionFixture:(path:string,body:string)=>Promise<unknown>}).procurementDimensionFixture(path,String(init?.body || "{}")).then(json);
      }
      if((catalogMatch && ["/api/v1/admin/procurement","/api/v1/admin/procurement/orders/4","/api/v1/admin/procurement/aliases/9","/api/v1/admin/procurement/order-lines/1001"].includes(path)) || (splitReceipts && ["/api/v1/admin/procurement/orders/4/batches","/api/v1/admin/procurement/batches/81/approve","/api/v1/admin/procurement/batches/82/approve"].includes(path))){
        return (window as unknown as {procurementFixture:(path:string,body:string)=>Promise<unknown>}).procurementFixture(path,String(init?.body || "")).then(json);
      }
      if (path === "/api/v1/admin/procurement/nomenclature" && new URL(raw, window.location.origin).searchParams.get("source") === "site") {
        if(new URL(raw, window.location.origin).searchParams.get("q")==="16")return json({items:[{variantId:16,code:"16",name:"Алоказия микс · D6",sabyId:"750",price:690,balance:3}]});
        return json({ items: [{ variantId: 777, code: "SITE-777", name: "Bonsai Zantaxilum D15", sabyId: "", balance: 0, price: 1800 }] });
      }
      if (path === "/api/v1/auth/me") return json({ user });
      if (path === "/api/v1/admin/dashboard") return json(dashboard);
      if (path === "/api/v1/admin/settings") return json({ definitions: [], values: {} });
      if (path === "/api/v1/admin/procurement") return json(procurement);
      if(path === "/api/v1/admin/procurement/requests" && init?.method === "POST"){
        if(requestError) return Promise.resolve(new Response(JSON.stringify({error:requestError}),{status:503,headers:{"Content-Type":"application/json"}}));
        const body=JSON.parse(String(init.body));
        if(Object.keys(body).some(key=>!["kind","requestedName","sabyId","quantity","notes","dueDate","assignee","source","customerOrderId"].includes(key)))return Promise.resolve(new Response(JSON.stringify({error:"Unknown create request field"}),{status:400}));
        const item={...body,id:procurement.requests.length+1,status:"open",createdAt:new Date().toISOString(),allocatedQuantity:0,remainingQuantity:body.quantity,allocations:[],history:[]};procurement.requests.push(item);return json({request:item});
      }
      if(path.startsWith("/api/v1/admin/procurement/requests/") && init?.method === "PATCH"){
        const body=JSON.parse(String(init.body));
        if(Object.keys(body).some(key=>!["requestedName","sabyId","quantity","notes","dueDate","assignee","status"].includes(key)))return Promise.resolve(new Response(JSON.stringify({error:"Unknown update request field"}),{status:400}));
        const id=Number(path.split("/").at(-1));const item=procurement.requests.find(item=>item.id===id);if(item)Object.assign(item,body);return json({request:item});
      }
      if(path === "/api/v1/admin/procurement/pricing/preview")return json({retailRub:1490,quotes:{site:{priceRub:1490,breakEvenRub:800,contributionRub:600,coverUnits:500,missing:[]},wb:{missing:["комиссия","логистика"]},ozon:{missing:["комиссия","логистика"]}}});
      if(path === "/api/v1/admin/procurement/settings/example")return json({before:{cost:682,retail:1490},after:{cost:682,retail:1590},history:[]});
      if (path === "/api/v1/admin/procurement/exclusions" && init?.method === "PUT") {
        const body = JSON.parse(String(init.body)) as { sabyId?: string; sabyIds?: string[]; excluded: boolean; reason: string };
        if (body.excluded && !body.reason) return json({ error: "Укажите причину" });
        const ids = new Set(body.sabyIds || [body.sabyId]);
        for (const item of procurement.recommendations.filter((candidate) => ids.has(candidate.sabyId))) {
          item.status = body.excluded ? "excluded" : item.incoming > 0 ? "already_ordered" : "recommended";
        }
        return json({ ok: true });
      }
      if (path === "/api/v1/admin/procurement/orders/4/status" && init?.method === "PATCH") {
        const body = JSON.parse(String(init.body));
        if (typeof body.expectedArrivalDate === "string") {
          Object.assign(orderDetail.order, { expectedArrivalDate: body.expectedArrivalDate });
          return json(orderDetail);
        }
      }
      if (path === "/api/v1/admin/procurement/recommendations/supplier" && init?.method === "PUT") {
        const body = JSON.parse(String(init.body)) as { sabyId: string; supplierId: number };
        const item = procurement.recommendations.find((candidate) => candidate.sabyId === body.sabyId);
        if (item) { item.supplierId = body.supplierId; item.supplierArticle = ""; }
        return json({ ok: true });
      }
      if (path === "/api/v1/admin/procurement/plan-drafts") {
        if (init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as { title: string; payload: unknown };
          const draft = { id: drafts.length + 1, title: body.title, payload: body.payload, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() };
          drafts.push(draft);
          return json({ draft });
        }
        return json({ drafts: drafts.map(({ id, title, createdAt, updatedAt }) => ({ id, title, createdAt, updatedAt })) });
      }
      if (path.startsWith("/api/v1/admin/procurement/plan-drafts/")) {
        const id = Number(path.split("/").at(-1));
        const draft = drafts.find((item) => item.id === id);
        if (init?.method === "DELETE") { const index = drafts.findIndex((item) => item.id === id); if (index >= 0) drafts.splice(index, 1); return Promise.resolve(new Response(null, { status: 204 })); }
        if (init?.method === "PUT" && draft) { const body = JSON.parse(String(init.body)) as { title: string; payload: unknown }; draft.title = body.title; draft.payload = body.payload; draft.updatedAt = new Date().toISOString(); }
        return json({ draft });
      }
      if (path === "/api/v1/admin/procurement/suppliers/1" && init?.method === "PATCH") {
        const item=procurement.suppliers.find(item=>item.id===1)!;Object.assign(item,JSON.parse(String(init.body)));
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (path === "/api/v1/admin/procurement/integrations/wb/check" && init?.method === "POST") {
        return json({ integration: { channel: "wb", configured: true, lastCheckedAt: "2026-08-13T12:00:00Z", lastSuccessAt: "2026-08-13T12:00:00Z", lastError: "" } });
      }
      if (path === "/api/v1/admin/procurement/aliases/9" && init?.method === "PATCH") {
        const body=JSON.parse(String(init.body));
        if(body.matchStatus!=="confirmed" || body.sabyId!=="TEST-SABY-BONSAI")return Promise.resolve(new Response(JSON.stringify({error:"Wrong catalog candidate"}),{status:400}));
        const line=orderDetail.lines.find(line=>line.id===1001)!;
        Object.assign(line,{sabyId:body.sabyId,sabyCode:"X616872557",sabyName:"Bonsai Zantaxilum D15",matchStatus:"confirmed"});
        orderDetail.validation.unmatched=0;orderDetail.validation.blockers=[];
        procurement.review=[];procurement.summary.unresolvedAliases=0;
        return json({alias:{id:9,...body}});
      }
      if(path==="/api/v1/admin/procurement/orders/4/batches" && init?.method==="POST" && orderDetail.order.status==="received") {
        const body=JSON.parse(String(init.body));
        if(body.kind!=="prices"||body.channels?.length!==1||body.channels[0]!=="ozon")return Promise.resolve(new Response(JSON.stringify({error:"Wrong channel"}),{status:400}));
        const batch={id:99,kind:"prices",unified:true,status:"draft",createdAt:"2026-10-19T18:00:00Z",items:[{id:991,lineId:1,productName:"Unified plant D12",productCode:"X1",channel:"ozon",externalArticle:"plant-d12",oldValue:3000,newValue:2191,status:"draft",errorMessage:""}]};
        if(marketplaceFeedback)Object.assign(batch,{priceOmissions:[
          {channel:"ozon",lineId:781,variantId:781,name:"Араукария",reason:"Нет связи с карточкой площадки"},
          {channel:"ozon",lineId:782,variantId:782,name:"Ликуала",reason:"для такого объёма коробки ещё нет норматива Ozon"},
        ]});
        Object.assign(orderDetail,{batches:[batch,...orderDetail.batches]});return json({batch});
      }
      if (path === "/api/v1/admin/procurement/batches/99/approve" && init?.method === "POST") {
        const batch = (orderDetail.batches as {status:string;items:{status:string}[]}[])[0];
        batch.status = "completed";
        batch.items[0].status = "completed";
        return json({batch});
      }
      if (path === "/api/v1/admin/procurement/orders/4/saby-prices.xlsx") {
        sabyExports.push({method:init?.method || "GET",body:JSON.parse(String(init?.body || "{}"))});
        return Promise.resolve(new Response("mock-xlsx", {headers:{"Content-Type":"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet","Content-Disposition":'attachment; filename="first-prices.xlsx"'}}));
      }
      if (path === "/api/v1/admin/procurement/orders/4") return json(orderDetail);
      if (path === "/api/v1/admin/procurement/order-lines/1001" && init?.method === "PATCH") {
        const body = JSON.parse(String(init.body));
        const planned = orderDetail.lines.find(line => line.id === 1001)!;
        if(planned.loadUnit === "" && Object.keys(body).length===1 && body.loadUnit==="2"){
          planned.loadUnit=body.loadUnit;
          Object.assign(orderDetail.validation,{missingLoadUnits:0,canCalculate:true,blockers:[]});
          return json(orderDetail);
        }
        if(body.receivingMode){
          Object.assign(planned,{receivingMode:body.receivingMode,matchStatus:body.receivingMode==="catalog"?"unmatched":"deferred",receivingAllocations:(body.receivingAllocations || []).map((part:{sabyId:string;quantity:number})=>({...part,name:"Bonsai Zantaxilum D15",code:"X616872557"}))});
          orderDetail.validation.unmatched=0;orderDetail.validation.blockers=[];
          return json(orderDetail);
        }
        if("heightCm" in body || "acceptComparison" in body || "invoiceExcluded" in body || "channelCosts" in body || "retailOverrideRub" in body){Object.assign(planned,body);return json(orderDetail);}
        const invoices = orderDetail.lines.filter(line => (body.invoiceLineIds || [body.invoiceLineId]).includes(line.id));
        const parts=invoices.map(line=>({rawName:line.invoiceRawName,quantity:line.invoicedQuantity,unitPrice:line.unitPrice,lineTotal:Number(line.invoicedQuantity)*Number(line.unitPrice),sourcePage:1,sourceLine:line.id}));
        Object.assign(planned, { invoiceRawName: invoices[0].invoiceRawName, invoicedQuantity: invoices.reduce((sum,line)=>sum+Number(line.invoicedQuantity),0), invoiceComponents:parts, reconciliationStatus: "matched" });
        for(const invoice of invoices)invoice.reconciliationStatus = "superseded";
        orderDetail.lines=orderDetail.lines.filter(line=>line.reconciliationStatus!=="superseded");
        return json(orderDetail);
      }
      if (path === "/api/v1/admin/procurement/plans/preview" && init?.method === "POST") {
        return json({ lines: [{ purchase: 636, cost: 700, retail: 1490 }] });
      }
      if (path === "/api/v1/admin/procurement/nomenclature/balances") return json({ items: [{ sabyId: "TEST-SABY-1", balance: 2, defaults: sizeDefaults ? [{category:"Растения",article:"SIZE-SMALL",potDiameterCm:12,heightCm:35,unitPrice:5.3,unitsPerPackage:6},{category:"Растения",article:"SIZE-LARGE",potDiameterCm:17,heightCm:70,unitPrice:12.5,unitsPerPackage:8}] : [], seenAt: "2026-08-10T12:00:00Z" }, { sabyId: "TEST-SABY-3", balance: 4, seenAt: "2026-08-10T12:00:00Z" }] });
      if (path === "/api/v1/admin/procurement/nomenclature") {
        return json({ items: [{ sabyId: "TEST-SABY-BONSAI", code: "X616872557", article: "BONSAI", name: "Bonsai Zantaxilum D15", balance: 3, price: 2190, supplierLinked: true }] });
      }
      if (path === "/api/v1/admin/procurement/products") {
        return json({ items: [{ variantId: 22, sabyId: "", sabyCode: "PLANT-22", sabyArticle: "", name: "Новый товар без кода СБИС", balance: 0, currentPriceRub: 0, supplierId: 1, supplierName: "Тестовый поставщик", supplierArticle: "NL-22", availabilityStatus: "unknown", checkAfter: "", hollandArticle: "", wbVendorCode: "WB-22", ozonOfferId: "OZON-22", wbArticles: ["WB-22"], wbLegacyArticles: [], ozonArticles: ["OZON-22"], ozonLegacyArticles: [], sabySales: 0, siteSales: 0, wbSales: 1, ozonSales: 2, minimumOrderQty: 1, orderMultiple: 6, aliases: [], aliasIds: [] }] });
      }
      if (path === "/api/v1/admin/procurement/documents" && init?.method === "POST") {
        const date = init.body instanceof FormData ? init.body.get("expectedArrivalDate") : null;
        if (typeof date === "string") Object.assign(orderDetail.order, { expectedArrivalDate: date });
        orderDetail.validation.blockers = ["Не выбраны товары СБИС: 2"];
        return json({ duplicate: false, order: procurement.orders[0] });
      }
      if (path === "/api/v1/admin/procurement/sales/nomenclature") {
        // Живой справочник иногда отдаёт одну запись дважды. Разбору продаж
        // выбирать между копиями нечего — он обязан их схлопнуть.
        const candidate = { variantId:101, sabyId: "TEST-SABY-1", code: "TEST-001", article: "TEST-ARTICLE", name: "Фикус Бенджамина D12", balance: 4, price: 100 };
        return json({ items: [candidate, candidate] });
      }
      if (path === "/api/v1/admin/procurement/sales/unlinked") {
        return json({ items: salesResolved || (salesIgnored && new URL(raw, window.location.origin).searchParams.get("ignored")!=="1") ? [] : [{ ignored:salesIgnored, channel: "ozon", externalId: "fikus-benjamina-12", article: "fikus-benjamina-12", name: "Фикус Бенджамина 12 см", days: 3, units: 7, grossRub: 4900, lastSale: "2026-08-10" }] });
      }
      if (path === "/api/v1/admin/procurement/sales/ignore" && init?.method === "PUT") {
        salesIgnored=JSON.parse(String(init.body)).ignored;
        Object.assign(procurement.salesSync.find(item=>item.channel==="ozon")!,{rowsUnlinked:salesIgnored?0:1});
        return json({ok:true});
      }
      if (path === "/api/v1/admin/procurement/sales/link" && init?.method === "POST") {
        if (JSON.parse(String(init.body)).variantId!==101) return Promise.resolve(new Response(JSON.stringify({error:"Wrong canonical variant"}),{status:400}));
        salesResolved=true;
        Object.assign(procurement.salesSync.find(item=>item.channel==="ozon")!,{rowsUnlinked:0});
        return json({ link: { channel: "ozon", externalId: "fikus-benjamina-12", sabyId: "TEST-SABY-1", sabyName: "Фикус Бенджамина D12", linkedRows: 3, linkedUnits: 7, takenFrom: "", remaining: 0 } });
      }
      if (path.startsWith("/api/v1/")) return json({});
      return originalFetch(input, init);
    };
  }, { user: owner.user, dashboard, procurement, orderDetail, requestError: options.requestError || "", catalogMatch: !!options.catalogMatch, dimensionReview: !!options.dimensionReview, sizeDefaults: !!options.sizeDefaults, splitReceipts: !!options.splitReceipts, marketplaceFeedback: !!options.marketplaceFeedback, flowwowPrices: !!options.flowwowPrices });
}

test("@desktop @phone request validates integer quantity, traps focus, archives and restores", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin?section=procurement&view=requests");
  await page.getByRole("button", { name: "Добавить", exact: true }).press("Enter");
  const dialog = page.getByRole("dialog", { name: "Добавить к закупке" });
  await dialog.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("button", {name:"Добавить",exact:true})).toBeFocused();
  await page.getByRole("button", {name:"Добавить",exact:true}).click();
  await dialog.getByLabel("Название товара", { exact: true }).fill("Проверка запроса");
  await dialog.getByLabel("Количество, шт.", { exact: true }).fill("1.5");
  await dialog.getByRole("button", { name: "Добавить", exact: true }).click();
  await expect(dialog.getByText("Введите целое число от 1 до 1 000 000")).toBeVisible();
  await expect(dialog.getByLabel("Количество, шт.", { exact: true })).toBeFocused();
  await dialog.getByLabel("Количество, шт.", { exact: true }).fill("3");
  await dialog.getByLabel("Нужно к дате").fill("2030-02-15");
  await dialog.getByLabel("Ответственный").fill("Закупщик");
  await dialog.getByRole("button", { name: "Добавить", exact: true }).press("Tab");
  await expect(dialog.getByRole("button", { name: "Закрыть", exact: true })).toBeFocused();
  await dialog.getByRole("button", { name: "Добавить", exact: true }).click();
  await expect(dialog).toBeHidden();
  const row = page.getByRole("row").filter({ hasText: "Проверка запроса" });
  await expect(row).toContainText("Закупщик");
  await row.getByRole("button", {name:"Изменить",exact:true}).click();
  const editDialog=page.getByRole("dialog",{name:"Редактировать запрос"});
  await editDialog.getByLabel("Ответственный").fill("Другой закупщик");
  await editDialog.getByRole("button",{name:"Сохранить",exact:true}).click();
  await expect(editDialog).toBeHidden();
  await expect(row).toContainText("Другой закупщик");
  page.once("dialog", d => d.accept());
  await row.getByRole("button", { name: "Отменить", exact: true }).click();
  await expect(row).toHaveCount(0);
  await page.getByLabel("Показать запросы").selectOption("archive");
  await expect(row).toContainText("Отменён");
  await row.getByRole("button", { name: "Вернуть в работу", exact: true }).click();
  await page.getByLabel("Показать запросы").selectOption("active");
  await expect(row).toContainText("Открыт");
});

test("@desktop request save error is visible inside the dialog and preserves inputs", async ({ page }) => {
  await mockProcurement(page, {requestError:"Сервис временно недоступен"});
  await page.goto("/admin?section=procurement&view=requests");
  await page.getByRole("button",{name:"Добавить",exact:true}).click();
  const dialog=page.getByRole("dialog",{name:"Добавить к закупке"});
  await dialog.getByLabel("Название товара",{exact:true}).fill("Сохранить введённое растение");
  await dialog.getByRole("button",{name:"Добавить",exact:true}).click();
  await expect(dialog.getByRole("alert")).toContainText("Сервис временно недоступен");
  await expect(dialog.getByRole("alert")).toBeFocused();
  await expect(dialog.getByLabel("Название товара",{exact:true})).toHaveValue("Сохранить введённое растение");
});

test("@desktop calculator keeps its inputs across tabs and creates a request", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin?section=procurement&view=calculator");
  await expect(page.getByLabel("Название", { exact: true })).toHaveCount(0);
  await page.getByLabel("Цена поставщика, €").fill("4,85");
  await page.getByLabel("Диаметр горшка, см").fill("14");
  await page.getByLabel("Высота растения, см").fill("40");
  await page.getByRole("button", { name: "Закупки", exact: true }).click();
  await procurementTab(page, "Калькулятор цены");
  await expect(page.getByLabel("Цена поставщика, €")).toHaveValue("4,85");
  await page.getByRole("button", { name: "Создать запрос", exact: true }).click();
  await expect(page.getByRole("dialog").getByLabel("Название товара", { exact: true })).toHaveValue("");
  await expect(page.getByRole("dialog").getByLabel("Комментарий", { exact: true })).toHaveValue(/Предварительный расчёт/);
});

test("@desktop procurement direct order and filters survive reload", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin?section=procurement&view=orders&order=4&q=TEST&status=all");
  await expect(page.getByRole("dialog", { name: "Закупка № 4" })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("dialog", { name: "Закупка № 4" })).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "Закрыть", exact: true }).click();
  await expect(page.getByLabel("Поиск закупки")).toHaveValue("TEST");
  await expect(page.getByLabel("Статус закупки")).toHaveValue("all");
});

test("@desktop @phone PDF upload rejects non-PDF before sending", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin?section=procurement");
  await procurementAction(page, "Загрузить инвойс");
  await page.getByLabel("PDF-файл").setInputFiles({ name: "invoice.txt", mimeType: "text/plain", buffer: Buffer.from("not a PDF") });
  await expect(page.getByText("Выберите PDF-файл поставщика.", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Загрузить и разобрать", exact: true })).toBeDisabled();
});

test("@desktop procurement opens inside the existing admin panel", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);

  await expect(page.getByRole("heading", { name: "Закупки", exact: true })).toBeVisible();
  await expect(page.getByText("Заказ → инвойс → сверка → поступление")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Закупка № 4", exact: true })).toBeVisible();
  await expect(page.getByText("Инвойсы и счета", { exact: false })).toHaveCount(0);
  await page.getByRole("link", { name: "Закупка № 4", exact: true }).click();
  const documentOrder = page.getByRole("dialog", {name: "Закупка № 4", exact:true});
  await expect(documentOrder.getByRole("region", {name: "Документы закупки"})).toHaveCount(0);
  await openPurchaseDocuments(documentOrder);
  await expect(documentOrder.getByRole("region", {name: "Документы закупки"})).toContainText("Суммы сходятся");
  await expect(documentOrder.getByRole("link", {name: /Счёт № TEST-100/})).toHaveAttribute("href", "/api/v1/admin/procurement/documents/7/source.pdf");
  await expect(documentOrder.getByText(/OTHER-ORDER/)).toHaveCount(0);
  await documentOrder.getByRole("button", {name: "Закрыть", exact:true}).click();
  await expect(page.getByText("Связи с товарами СБИС", {exact:false})).toHaveCount(0);
  await procurementTab(page,"Интеграции");
  await page.getByText("Связи с товарами СБИС", { exact: false }).click();
  await expect(page.getByText("Тестовая строка D10")).toBeVisible();
  await page.getByRole("button", { name: "Выбрать товар СБИС", exact: true }).click();
  await expect(page.getByRole("dialog", { name: "Выбрать товар СБИС" })).toBeVisible();
  await expect(page.getByText("Тестовый товар D10")).toBeVisible();
  await expect(page.getByRole("button", { name: "Это новый товар" })).toBeVisible();
});

test("@phone procurement does not break the admin layout", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);

  await expect(page.getByRole("heading", { name: "Закупки", exact: true })).toBeVisible();
  await expect(page.getByText("Заказ → инвойс → сверка → поступление")).toHaveCount(0);
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
  await procurementAction(page, "Поставщики");
  await expect(page.getByRole("dialog", { name: "Поставщики" })).toBeVisible();
});

test("@desktop supplier archive preserves history and offers restore", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await procurementAction(page, "Поставщики");
  await page.getByRole("button", { name: "В архив", exact:true }).first().click();

  const confirmation = page.getByRole("alertdialog", { name: "Перенести поставщика в архив?" });
  await expect(confirmation).toBeVisible();
  await expect(confirmation.getByText("Тестовый поставщик")).toBeVisible();
  await confirmation.getByRole("button", { name: "В архив", exact:true }).click();
  await expect(confirmation).toBeHidden();
  await expect(page.getByRole("dialog", { name: "Поставщики" }).getByText("Тестовый поставщик",{exact:true})).toBeVisible();
  await expect(page.getByRole("button",{name:"Восстановить",exact:true})).toBeVisible();
});

test("@desktop marketplace check shows its result immediately", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await procurementTab(page, "Интеграции");
  const wb = page.locator(".integration-health-grid article").filter({ hasText: "Wildberries" });
  await wb.getByRole("button", { name: "Проверить зеркало" }).click();
  await expect(wb.getByRole("status")).toHaveText("Wildberries: подключение работает");
  await expect(wb).toContainText("Успешная проверка подключения:");
  await expect(wb).toContainText("Продажи:");
});

// Продажи, не связанные с товаром, в расчёт закупки не попадают. Разбор их
// руками — единственный путь после автосвязывания, и он должен доводиться до
// конца: выбор товара обязан чинить уже загруженные строки, а не только
// будущие выгрузки.
test("@desktop unlinked marketplace sales are matched by hand", async ({ page }) => {
  await mockProcurement(page, {salesReview:true});
  await page.goto("/admin");
  await openProcurementSection(page);
  await procurementTab(page, "Продажи без товара");

  await expect(page.getByText("fikus-benjamina-12").first()).toBeVisible();
  // Голый код ничего не говорит человеку, поэтому рядом стоит подпись
  // карточки, прочитанная с площадки.
  await expect(page.getByText("Фикус Бенджамина 12 см")).toBeVisible();
  await page.getByRole("button", { name: "Сопоставить", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Сопоставить продажи" });
  await expect(dialog).toBeVisible();
  await expect(dialog.locator(".procurement-candidates article")).toHaveCount(1);
  await expect(dialog.getByText("Фикус Бенджамина D12")).toBeVisible();
  await dialog.getByRole("button", { name: "Связать" }).click();
  await expect(page.getByRole("status")).toContainText("В расчёт вернулось строк продаж: 3");
  await expect(page.getByText("Разбирать нечего",{exact:true})).toBeVisible();
  await page.getByRole("button",{name:"Создать закупку",exact:true}).click();
  await page.getByRole("tab",{name:"Рекомендации",exact:true}).click();
  const health=page.getByRole("region",{name:"Качество данных продаж",exact:true});
  await expect(health).toContainText("Данные продаж");
  await expect(health).not.toContainText("Рекомендации по неполным данным");
  await expect(health).not.toContainText("Кодов без связи");
});

test("@desktop @phone ignored and restored sales refresh the recommendation warning", async ({ page }) => {
  await mockProcurement(page,{salesReview:true});
  await page.goto("/admin?section=procurement&view=unlinkedSales");
  await page.getByRole("button",{name:"Не учитывать",exact:true}).click();
  await expect(page.getByText("Разбирать нечего",{exact:true})).toBeVisible();
  const checkHealth=async (unlinked:boolean)=>{
    await page.getByRole("button",{name:"Создать закупку",exact:true}).click();
    await page.getByRole("tab",{name:"Рекомендации",exact:true}).click();
    const health=page.getByRole("region",{name:"Качество данных продаж",exact:true});
    await health.getByRole("button",{name:"По каналам",exact:true}).click();
    if(unlinked) await expect(health).toContainText("Кодов без связи с товаром: 1");
    else await expect(health).not.toContainText("Рекомендации по неполным данным");
    await page.getByRole("dialog",{name:"Новая закупка",exact:true}).getByRole("button",{name:"Закрыть",exact:true}).last().click();
  };
  await checkHealth(false);
  await page.getByRole("button",{name:"Показать пропущенные",exact:true}).click();
  await page.getByRole("button",{name:"Учитывать",exact:true}).click();
  await expect(page.getByRole("button",{name:"Сопоставить",exact:true})).toBeVisible();
  await checkHealth(true);
});

test("@desktop procurement blocks calculation until invoice checks pass", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.locator(".procurement-orders").getByRole("link", { name: "Закупка № 4", exact: true }).click();
  await expect(page.getByRole("heading", {name: "Загрузите инвойс"})).toBeVisible();

  await openPurchaseCosts(page);
  await expect(page.getByRole("button", { name: "Рассчитать" })).toBeDisabled();
});

test("@desktop procurement opens an order with no validation blockers", async ({ page }) => {
  await mockProcurement(page, { blockers: null, currency: "EUR" });
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.locator(".procurement-orders").getByRole("link", { name: "Закупка № 4", exact: true }).click();

  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(page.getByText("Проверки пройдены")).toHaveCount(0);

  await openPurchaseCosts(page);
  const delivery = page.getByLabel("Москва → Рязань, ₽");
  await delivery.fill("");
  await delivery.pressSequentially("14000");
  await expect(delivery).toHaveValue("14000");
});

test("@desktop procurement directory includes active products without a Saby code", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await procurementTab(page, "Товары поставщиков");
  await expect(page.getByText("Новый товар без кода СБИС")).toBeVisible();
  await expect(page.getByText("WB-22")).toBeVisible();
  await expect(page.getByText("OZON-22")).toBeVisible();
});

test("@desktop invoice can be attached from the saved order", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.locator(".procurement-orders").getByRole("link", { name: "Закупка № 4", exact: true }).click();
  await expect(page.getByRole("heading",{name:"Загрузите инвойс",exact:true})).toBeVisible();
  await page.getByRole("button",{name:"Открыть документы",exact:true}).click();
  await page.getByLabel("Ориентировочная дата поступления", { exact: true }).fill("2030-12-08");
  await page.getByRole("region", {name:"Документы закупки",exact:true}).getByLabel("Загрузить новую версию", {exact:true}).setInputFiles({ name: "invoice.pdf", mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4 test") });
  await expect(page.getByRole("heading", { name: "Сверка инвойса", exact: true })).toBeVisible();
  await openPurchaseDocuments(page);
  await expect(page.getByLabel("Ориентировочная дата поступления", { exact: true })).toHaveValue("2030-12-08");
  await expect(page.getByRole("button", { name: "Сохранить дату", exact: true })).toBeDisabled();
  await page.getByLabel("Ориентировочная дата поступления", { exact: true }).fill("2030-12-10");
  await page.getByRole("button", { name: "Сохранить дату", exact: true }).click();
  await expect(page.getByRole("button", { name: "Сохранить дату", exact: true })).toBeDisabled();
});

test("@desktop procurement shows one markup and clear rounding settings", async ({ page }) => {
  await mockProcurement(page);
  await openCalculatorSettings(page);

  await expect(page.getByLabel("Стартовая наценка на себестоимость, %")).toHaveValue("110");
  await expect(page.getByLabel("Менять цену при отклонении более, %")).toHaveValue("10");
  await expect(page.getByLabel("Округлять цены до ближайших 50 или 90")).toBeChecked();
  await expect(page.getByLabel("База Голландии")).toHaveCount(0);
  await expect(page.locator(".procurement-settings-grid").getByLabel("Объём телеги, см³")).toHaveCount(0);
});

test("@desktop @phone procurement shows coverage and hides or restores a sold-out plant", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin?section=procurement&view=recommendations");
  const tabs = page.getByRole("navigation", { name: "Вкладки рекомендаций" });
  const recommendations = page.getByRole("region", { name: "Рекомендации к закупке" });
  const plant = recommendations.getByRole("row").filter({ hasText: "Тестовый товар D10" });
  const incoming = recommendations.getByRole("row").filter({ hasText: "Товар уже едет" });
  await expect(tabs.getByRole("button", { name: "Распродали 2" })).toHaveAttribute("aria-pressed", "true");
  await expect(plant).toContainText("В наличии 11 из 30 дн.");
  await expect(plant.locator(".procurement-suggested-quantity")).toHaveText("12 шт.");
  await expect(incoming).toContainText("Едет 6 шт.");
  await incoming.getByRole("checkbox").check();
  await expect(page.getByRole("button", { name: "Добавить выбранное", exact: true })).toBeDisabled();
  await incoming.getByRole("checkbox").uncheck();
  await incoming.getByRole("button", { name: "Расчёт: Товар уже едет" }).click();
  await expect(page.getByText("повторная закупка исключена")).toBeVisible();

  const rowAction = plant.getByRole("cell").last().getByRole("button", { name: "Скрыть из рекомендаций: Тестовый товар D10" });
  await rowAction.click();
  await expect(plant).toHaveCount(0);
  await tabs.getByRole("button", { name: "Скрытые 1" }).click();
  const hidden = page.getByRole("list", { name: "Скрытые растения" });
  await expect(hidden).toContainText("Тестовый товар D10");
  await hidden.getByRole("button", { name: "Вернуть в рекомендации: Тестовый товар D10" }).click();
  await expect(page.getByText("Скрытых растений нет")).toBeVisible();
  await tabs.getByRole("button", { name: "Распродали 2" }).click();
  await expect(plant).toBeVisible();
  await plant.getByRole("checkbox").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();
  await expect(page.getByRole("dialog", { name: "Новая закупка" })).toContainText("Тестовый товар D10");
});

test("@desktop @phone procurement hides selected plants across suppliers", async ({ page }) => {
  await mockProcurement(page, { mixedRecommendations: true });
  await page.goto("/admin?section=procurement&view=recommendations");
  await page.getByRole("checkbox", { name: "Выбрать Тестовый товар D10" }).check();
  await page.getByRole("checkbox", { name: "Выбрать Олива D18" }).check();
  await expect(page.getByRole("button", { name: "Добавить выбранное", exact: true })).toBeDisabled();
  await page.getByRole("button", { name: "Скрыть выбранные · 2", exact: true }).click();
  await expect(page.getByRole("checkbox", { name: "Выбрать Тестовый товар D10" })).toHaveCount(0);
  await expect(page.getByRole("checkbox", { name: "Выбрать Олива D18" })).toHaveCount(0);
  await page.getByRole("button", { name: "Скрытые 2", exact: true }).click();
  const hidden = page.getByRole("list", { name: "Скрытые растения" });
  await expect(hidden.getByRole("button", { name: /^Вернуть в рекомендации:/ })).toHaveCount(2);
});

test("@desktop procurement filters, selects visible rows, and assigns a supplier", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();

  await expect(page.getByRole("button", { name: "Выделить все видимые" })).toBeEnabled();
  await page.getByRole("button", { name: "Выделить все видимые" }).click();
  await expect(page.getByLabel("Выбрать Тестовый товар D10")).toBeChecked();
  await page.getByRole("button", { name: "Снять выделение" }).click();
  await expect(page.getByLabel("Выбрать Тестовый товар D10")).not.toBeChecked();
  await page.getByText("Фильтры и сортировка", { exact: true }).click();
  await page.getByLabel("Фильтр по количеству").selectOption("10");
  await expect(page.locator(".procurement-selection-bar [role=status]")).toHaveText("1 позиция");
  await expect(page.getByText("2 уп. по 6 шт.", { exact: true })).toBeVisible();
  await page.getByLabel("Фильтр по поставщику").selectOption("1");
  await page.getByRole("button", { name: "Выделить все видимые" }).click();
  await expect(page.getByLabel("Выбрать Тестовый товар D10")).toBeChecked();
  await expect(page.getByRole("button", { name: "Добавить выбранное", exact: true })).toBeEnabled();

  await page.getByLabel("Поставщик для Тестовый товар D10").selectOption("2");
  await expect(page.getByRole("button", { name: "Добавить выбранное", exact: true })).toBeDisabled();
  await page.getByLabel("Фильтр по поставщику").selectOption("2");
  await expect(page.getByLabel("Поставщик для Тестовый товар D10")).toHaveValue("2");
  await page.getByRole("textbox", { name: "Поиск", exact: true }).fill("Несуществующий товар");
  await expect(page.getByText("Ничего не найдено", { exact: true })).toBeVisible();
  await expect(page.getByText("Дефицита нет", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "Сбросить фильтры", exact: true }).click();
  await expect(page.getByRole("textbox", { name: "Поиск", exact: true })).toHaveValue("");
  await expect(page.getByLabel("Фильтр по поставщику")).toHaveValue("0");
  await expect(page.getByLabel("Выбрать Тестовый товар D10")).toBeVisible();
});

test("@desktop @phone procurement fullscreen plan stays on screen and accepts rows", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Новая закупка", exact: true });
  await expect(dialog).toBeVisible();
  const viewport = page.viewportSize()!;
  const bounds = await dialog.boundingBox();
  expect(bounds).not.toBeNull();
  expect(bounds!.x).toBeGreaterThanOrEqual(0);
  expect(bounds!.y).toBeGreaterThanOrEqual(0);
  expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(viewport.width + 1);
  expect(bounds!.y + bounds!.height).toBeLessThanOrEqual(viewport.height + 1);
  await expect(dialog.getByRole("heading", { name: "Новая закупка" })).toBeInViewport();
  await expect(page.getByLabel("Рекомендации к закупке", { exact: true })).toBeHidden();
  if (viewport.width > 800) await expect(dialog.getByRole("columnheader", { name: "Название у поставщика", exact: true })).toBeVisible();
  await expect(dialog.getByText("Заказ пока пуст", { exact: true })).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "+ Из рекомендаций", exact: true })).toHaveCount(0);
  await expect(dialog.getByLabel("Название у поставщика",{exact:true})).toHaveCount(1);
  await expect(dialog.getByLabel("Количество упаковок", {exact:true})).toHaveValue("2");
  await expect(dialog.getByText("1 позиция", { exact: false })).toBeVisible();
  const addRow = dialog.getByRole("button", { name: "+ Новая строка", exact: true });
  await expect(addRow).toBeInViewport();
  await expect(dialog.getByLabel("Название у поставщика",{exact:true})).toBeVisible();
  await dialog.getByLabel("Количество упаковок", { exact: true }).fill("2");
  await dialog.getByLabel("Штук в упаковке", { exact: true }).fill("12");
  await expect(dialog.locator(".procurement-line-quantity")).toHaveText("Итого 24 шт.");
  await dialog.getByLabel("Количество упаковок", { exact: true }).fill("3");
  await expect(dialog.getByLabel("Штук в упаковке", { exact: true })).toHaveValue("12");
  await expect(dialog.locator(".procurement-line-quantity")).toHaveText("Итого 36 шт.");
  await expect(dialog.getByText("1 позиция", { exact: false })).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Зафиксировать заказ", exact: true })).toBeEnabled();
  await expect(dialog.getByRole("button", { name: "Зафиксировать заказ", exact: true })).toBeInViewport();
});

test("@desktop procurement recommendation keeps category and purchasing context in the order", async ({ page }) => {
  await mockProcurement(page, { anotherRecommendation: true });
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Новая закупка", exact: true });
  await dialog.getByRole("button",{name:"Добавить из каталога",exact:true}).click();
  const drawer = page.getByLabel("Рекомендации к закупке", { exact: true });
  const drawerBounds = await drawer.boundingBox();
  const viewport = page.viewportSize()!;
  expect(drawerBounds).not.toBeNull();
  expect(drawerBounds!.x + drawerBounds!.width).toBeGreaterThanOrEqual(viewport.width - 1);
  expect(drawerBounds!.y).toBe(0);
  expect(drawerBounds!.height).toBeGreaterThanOrEqual(viewport.height - 1);
  await expect(drawer.getByText("Олива D18", { exact: true })).toBeVisible();
  await expect(drawer.getByText("Все рекомендации добавлены", { exact: true })).toHaveCount(0);

  await expect(dialog.locator("tbody tr")).toHaveCount(1);
  await expect(dialog.locator('input[value="Цитрус"]')).toBeVisible();
  await expect(dialog.getByText("Тестовый товар D10", { exact: true })).toBeVisible();
  await expect(dialog.getByText("Рекомендовано: 12 шт.", { exact: true })).toBeVisible();
  await expect(dialog.locator('input[value="SUP-1"]')).toBeVisible();
  await expect(dialog.getByLabel("Горшок, см", { exact: true })).toHaveValue("12");
  await expect(dialog.getByLabel("Высота, см", { exact: true })).toHaveValue("35");
  await expect(dialog.getByLabel("Штук в упаковке", { exact: true })).toHaveValue("6");
  await expect(dialog.getByLabel("Цена в рублях", { exact: true })).toHaveValue("5,3");
  await expect(dialog.getByLabel("Количество упаковок",{exact:true})).toHaveValue("2");
  await expect(dialog.getByText("63,60 ₽", { exact: true })).toBeVisible();
  await expect(dialog.locator("tbody tr").first().getByText("Остаток: 2 шт.", { exact: true })).toBeVisible();
  expect((await dialog.locator(".procurement-plan-table-wrap").boundingBox())!.height).toBeGreaterThan(200);
});

test("@desktop saved procurement draft is shared and a new recommendation starts fresh", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Новая закупка", exact: true });
  await dialog.getByLabel("Название у поставщика",{exact:true}).fill("Цитрус");
  await dialog.getByPlaceholder("Артикул", { exact: true }).fill("NL-42");
  await dialog.getByRole("tab", {name: /^Состав закупки/}).click();

  await dialog.getByRole("button", { name: "Закрыть", exact: true }).first().click();
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();
  await expect(page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByPlaceholder("Артикул", { exact: true })).toHaveValue("SUP-1");
  await page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByRole("button", { name: "Закрыть", exact: true }).first().click();
  await page.getByRole("button", { name: /^Черновики/ }).last().click();
  await page.getByRole("button", { name: "Продолжить" }).first().click();
  await expect(page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByLabel("Название у поставщика",{exact:true})).toHaveValue("Цитрус");
  await expect(page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByPlaceholder("Артикул", { exact: true })).toHaveValue("NL-42");
  await page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByPlaceholder("Артикул", { exact: true }).fill("NL-43");
  await page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByRole("button", { name: "Закрыть", exact: true }).first().click();
  await page.getByRole("button", { name: "Продолжить" }).first().click();
  await expect(page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByPlaceholder("Артикул", { exact: true })).toHaveValue("NL-43");
});

test("@desktop @phone procurement follows a row when its category changes sort position", async ({page})=>{
  await mockProcurement(page);
  await page.goto("/admin?section=procurement");
  await page.getByRole("button",{name:"Создать закупку",exact:true}).click();
  const dialog=page.getByRole("dialog",{name:"Новая закупка",exact:true});
  const rows=dialog.locator(".procurement-plan-table tbody tr");
  for(let index=0;index<16;index++){
    const row=rows.last();
    await row.getByLabel("Название у поставщика",{exact:true}).fill(`Категория ${String(index).padStart(2,"0")}`);
    await row.getByLabel("Название новой позиции",{exact:true}).fill(index===0?"Следим за строкой":`Растение ${index}`);
    if(index<15){
      await dialog.getByRole("button",{name:"+ Новая строка",exact:true}).click();
      await expect(rows).toHaveCount(index+2);
    }
  }
  const moving=rows.filter({has:page.locator('input[value="Следим за строкой"]')});
  const category=moving.getByLabel("Название у поставщика",{exact:true});
  const commit=dialog.getByRole("tab",{name:/^Состав закупки/});
  await category.fill("Я — последняя категория");
  await commit.click();
  await expect(rows.last().getByLabel("Название у поставщика",{exact:true})).toHaveValue("Я — последняя категория");
  await expect(category).toBeInViewport({ratio:1});
  await category.fill("А — первая категория");
  await commit.click();
  await expect(rows.first().getByLabel("Название у поставщика",{exact:true})).toHaveValue("А — первая категория");
  await expect(category).toBeInViewport({ratio:1});
  await dialog.getByRole("button",{name:"+ Новая строка",exact:true}).click();
  await expect(rows).toHaveCount(17);
  const newCategory=rows.last().getByLabel("Название у поставщика",{exact:true});
  await expect(newCategory).toBeFocused();
  await expect(newCategory).toBeInViewport({ratio:1});
  await newCategory.pressSequentially("Новая категория");
  await expect(newCategory).toHaveValue("Новая категория");

});

test("@desktop procurement saves and sorts after leaving the edited row", async ({ page }) => {
  await mockProcurement(page, { anotherRecommendation: true });
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Новая закупка", exact: true });
  await expect(dialog.getByRole("columnheader", { name: "Остаток СБИС", exact: true })).toHaveCount(0);
  await expect(dialog.locator("tbody tr").first().getByText("Остаток: 2 шт.")).toBeVisible();
  await dialog.getByRole("button",{name:"Добавить из каталога",exact:true}).click();
  await dialog.getByLabel("Рекомендации к закупке").getByRole("button", { name: "+ Добавить" }).click();
  await dialog.getByRole("button",{name:"Закрыть рекомендации",exact:true}).click();
  await expect(dialog.locator("tbody tr")).toHaveCount(2);
  const firstPrice = dialog.locator("tbody tr").first().getByLabel("Цена в рублях");
  await firstPrice.fill("20");
  await page.waitForTimeout(500);
  await expect(dialog.locator("tbody tr").first().getByText("Тестовый товар D10")).toBeVisible();
  await dialog.getByRole("tab", {name: /^Состав закупки/}).click();
  await expect(dialog.locator("tbody tr").first().getByText("Олива D18")).toBeVisible();

  const costCell = dialog.locator("tbody tr").last().locator(".procurement-cost-cell");
  await expect(costCell.locator("strong")).toContainText("₽");
  expect(await costCell.locator("strong").evaluate(el=>el.scrollWidth-el.clientWidth)).toBeLessThanOrEqual(1);
});

test("@desktop procurement prices use a comma without trailing zeros", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Новая закупка", exact: true });
  const price = dialog.getByLabel("Цена в рублях");
  await expect(price).toHaveValue("5,3");
  await price.fill("4.2500");
  await expect(price).toHaveValue("4.2500");
  await dialog.getByRole("tab", {name: /^Состав закупки/}).click();
  await expect(price).toHaveValue("4,25");

  await dialog.getByRole("button", { name: "Закрыть", exact: true }).first().click();
  await page.getByRole("button", { name: /^Черновики/ }).last().click();
  await page.getByRole("button", { name: "Продолжить" }).first().click();
  const reopenedPrice = page.getByRole("dialog", { name: "Новая закупка", exact: true }).getByLabel("Цена в рублях");
  await expect(reopenedPrice).toHaveValue("4,25");
  await reopenedPrice.fill("0,0001");
  await dialog.getByRole("tab", {name: /^Состав закупки/}).click();
  await expect(reopenedPrice).toHaveValue("0,0001");
});

test("@desktop procurement touched rows highlight automatically and survive reopening a plan", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Новая закупка", exact: true });
  const row = dialog.locator("tbody tr").first();
  await expect(row).not.toHaveClass(/procurement-row-touched/);
  await row.click();
  await expect(row).toHaveClass(/procurement-row-touched/);
  await dialog.getByRole("button", { name: "Закрыть", exact: true }).first().click();
  await page.getByRole("button", { name: /^Черновики/ }).last().click();
  await page.getByRole("button", { name: "Продолжить" }).first().click();
  const reopenedRow = page.getByRole("dialog", { name: "Новая закупка", exact: true }).locator("tbody tr").first();
  await expect(reopenedRow).toHaveClass(/procurement-row-touched/);
  await reopenedRow.getByLabel("Цена в рублях").fill("6,7");
  await expect(reopenedRow).toHaveClass(/procurement-row-touched/);
});

test("@desktop procurement can add a site variant without a Saby card outside recommendations", async ({ page }) => {
  await mockProcurement(page);
  await page.goto("/admin");
  await openProcurementSection(page);
  await page.getByRole("button", { name: "Создать закупку", exact: true }).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await page.getByLabel("Выбрать Тестовый товар D10").check();
  await page.getByRole("button", { name: "Добавить выбранное", exact: true }).click();

  const dialog = page.getByRole("dialog", { name: "Новая закупка", exact: true });
  await dialog.getByRole("button",{name:"Добавить из каталога",exact:true}).click();
  const drawer = page.getByLabel("Рекомендации к закупке", { exact: true });
  await drawer.getByPlaceholder("Название, код или артикул").fill("Bonsai Zantaxilum");
  await expect(drawer.getByText("Bonsai Zantaxilum D15", { exact: true })).toBeVisible();
  await expect(drawer.getByText("SITE-777", {exact:true})).toBeVisible();
  await drawer.getByRole("button", { name: "+ Добавить", exact: true }).click();

  await expect(dialog.locator("tbody tr")).toHaveCount(2);
  await expect(dialog.getByText("Bonsai Zantaxilum D15", { exact: true })).toBeVisible();
  await expect(dialog.getByText("2 позиции", { exact: false })).toBeVisible();
});

test("@desktop @phone invoice picker stays in viewport from a scrolled row and restores focus", async ({ page }) => {
  await mockProcurement(page, { invoicePicker: true });
  await page.goto("/admin?section=procurement&view=orders&order=4");
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
  const order = page.getByRole("dialog", { name: "Закупка № 4", exact: true });
  await order.getByRole("tab", { name: /^Все / }).click();
  await expect(order.getByRole("tabpanel")).toBeVisible();
  const more = order.getByRole("button", { name: "Показать ещё строки закупки", exact: true });
  await order.getByRole("button", { name: "Раскрыть всё", exact: true }).click();
  await expect(order.getByRole("tabpanel").locator("tbody > tr")).toHaveCount(91);
  await expect(more).toHaveCount(0);
  const trigger = order.getByRole("button", { name: "Выбрать из инвойса", exact: true });
  await trigger.scrollIntoViewIfNeeded();
  const table = order.locator(".procurement-order-body");
  const scroll = await table.evaluate(element => element.scrollTop);
  expect(scroll).toBeGreaterThan(300);
  await trigger.press("Enter");
  const picker = page.getByRole("dialog", { name: "Выбрать строки инвойса", exact: true });
  await expect(picker).toBeVisible();
  await expect(picker).toBeFocused();
  const bounds = await picker.boundingBox();
  const viewport = page.viewportSize()!;
  expect(bounds!.y).toBeGreaterThanOrEqual(0);
  expect(bounds!.y + bounds!.height).toBeLessThanOrEqual(viewport.height);
  expect(bounds!.x).toBeGreaterThanOrEqual(0);
  expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(viewport.width);
  await expect(picker.getByRole("heading", { name: "Выбрать строки инвойса" })).toBeInViewport();
  await expect(picker.getByRole("button", { name: "Отмена", exact: true })).toBeInViewport();
  await picker.getByRole("button", { name: "Отмена", exact: true }).press("Tab");
  await expect(picker.getByRole("button", { name: "Закрыть выбор строки инвойса", exact: true })).toBeFocused();
  await picker.press("Escape");
  await expect(picker).toBeHidden();
  await expect(order).toBeVisible();
  await expect(trigger).toBeFocused();
  expect(await table.evaluate(element => element.scrollTop)).toBeCloseTo(scroll, 0);
  const lastRow=order.locator(".procurement-order-lines").getByRole("row").filter({hasText:"Товар 60"});
  await lastRow.locator(".procurement-row-more > summary").click();
  await lastRow.getByRole("button", { name: "Сменить строку инвойса", exact: true }).click();
  await expect(picker).toBeVisible();
  await expect(picker.getByRole("heading")).toBeInViewport();
  await picker.getByRole("button", { name: "Отмена", exact: true }).click();
  await trigger.click();
  await picker.getByRole("button", { name: "Сопоставить", exact: true }).first().click();
  await expect(picker).toBeHidden();
  await expect(order.getByRole("table",{name:"Требуют решения"}).getByRole("row").filter({hasText:"Нижняя строка без инвойса"})).toHaveCount(0);
  await order.getByRole("tab",{name:/^Все /}).click();
  await order.getByLabel("Поиск строки закупки").fill("Нижняя строка без инвойса");
  await expect(order.getByRole("row").filter({ hasText: "Нижняя строка без инвойса" })).toContainText("Added invoice 1");
});


test("@desktop @phone procurement uses quiet checks, styled controls and a single dimension form",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,blockers:[]});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const order=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 await expect(order.getByText('Проверки пройдены',{exact:true})).toHaveCount(0);
 await expect(order.getByText('Артикул в PDF не указан',{exact:true})).toHaveCount(0);
 await order.getByRole('tab',{name:'Только в закупке 1',exact:true}).click();
 const row=order.getByRole('row').filter({hasText:'Нижняя строка без инвойса'});
 await row.locator('.procurement-row-more > summary').click();
 await row.getByRole('button',{name:'Исправить размеры',exact:true}).press("Enter");
 const editor=page.getByRole('dialog',{name:'Данные инвойса и размещение',exact:true});
 await expect(editor).toBeVisible();
 await editor.getByLabel('Высота растения, см').fill('0');
 await expect(editor.getByRole('button',{name:'Сохранить данные инвойса',exact:true})).toBeDisabled();
 await editor.getByLabel('Диаметр горшка, см').fill('15,5');
 await editor.getByLabel('Высота растения, см').fill('45');
 await editor.getByLabel('Телега / коробка').fill('2');
 const save=editor.getByRole('button',{name:'Сохранить данные инвойса',exact:true});
 expect(await save.evaluate(el=>getComputedStyle(el).borderRadius)).not.toBe('0px');
 const rect=await editor.boundingBox();expect(rect!.y).toBeGreaterThanOrEqual(0);expect(rect!.y+rect!.height).toBeLessThanOrEqual(page.viewportSize()!.height);
 await save.click();await expect(editor).toBeHidden();
 await expect(row).toContainText('D15.5 · 45 см');
 await expect(row.getByRole('button',{name:'Исправить размеры',exact:true})).toBeFocused();
 await order.locator(".procurement-order-final > details > summary").press("Tab");
 await expect(order.getByRole("button",{name:"Закрыть",exact:true})).toBeFocused();
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});


test("@desktop @phone purchase tabs switch groups, keep totals and return to all",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,receivingTabs:true,blockers:[]});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const order=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 const tabs=order.getByRole('tablist',{name:'Строки закупки'});
 const all=tabs.getByRole('tab',{name:'Все 91',exact:true});
 const missing=tabs.getByRole('tab',{name:'Только в закупке 1',exact:true});
 await expect(tabs.getByRole('tab',{name:/^Требуют решения/})).toHaveAttribute('aria-selected','true');
 await missing.click();
 await expect(order.getByRole('button',{name:'Выбрать из инвойса',exact:true})).toBeVisible();
 await expect(order.getByRole('button',{name:'Рассчитать',exact:true})).toHaveCount(0);
 await all.click();
 await expect(all).toHaveAttribute('aria-selected','true');
 await expect(tabs.getByRole('tab')).toHaveCount(4);
 await expect(order.getByRole('tabpanel').locator('tbody > tr')).toHaveCount(5);
 await order.getByRole('button',{name:'Показать ещё строки закупки',exact:true}).click();
 await expect(order.getByRole('tabpanel').locator('tbody > tr')).toHaveCount(10);
 await tabs.getByRole('tab',{name:'Только в инвойсе 30',exact:true}).click();
 await expect(order.getByRole('tabpanel').locator('tbody > tr')).toHaveCount(5);
 await expect(order.getByRole('button',{name:'Выбрать карточку сайта',exact:true})).toHaveCount(5);
 await order.getByLabel('Поиск строки закупки').fill('Added invoice 1');
 await expect(order.getByRole('tabpanel').locator('tbody > tr')).toHaveCount(5);
 await expect(tabs.getByRole('tab',{name:'Только в инвойсе 30',exact:true})).toHaveAttribute('aria-selected','true');
 const expand=order.getByRole('tabpanel').getByRole('button',{name:'Раскрыть всё',exact:true});
 await expand.click();
 await expect(order.getByRole('tabpanel').locator('tbody > tr')).toHaveCount(11);
 await expect(expand).toHaveCount(0);
 await tabs.getByRole('tab',{name:'Только в закупке 1',exact:true}).click();
 await expect(order.getByLabel('Поиск строки закупки')).toHaveValue('');
 await expect(order.getByRole('tabpanel').locator('tbody > tr')).toHaveCount(1);
 await expect(order.getByRole('button',{name:'Выбрать из инвойса',exact:true})).toBeVisible();
 await expect(tabs.getByRole('tab',{name:/Передать клиенту|Разобрать миксы/})).toHaveCount(0);
 await tabs.getByRole('tab').last().press('ArrowRight');
 await expect(tabs.getByRole('tab',{name:/^Требуют решения/})).toBeFocused();
 await tabs.getByRole('tab',{name:/^Требуют решения/}).press('ArrowRight');
 await expect(all).toBeFocused();
 await expect(all).toHaveAttribute('aria-selected','true');
 await expect(order.getByRole('tabpanel').locator('tbody > tr')).toHaveCount(5);
 await expect(all).toBeInViewport();
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});


test("@desktop @phone product pricing keeps market retail and Ozon FBS costs after reload",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,catalogMatch:true});
 await page.goto("/admin?section=procurement&order=4");
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const order=page.getByRole("dialog",{name:"Закупка № 4",exact:true});
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 const row=order.getByRole("row").filter({hasText:"Бонсай Зантоксилум D15"});
 await row.locator(".procurement-row-more > summary").click();
 await row.getByRole("button",{name:"Цена и расходы продажи",exact:true}).click();
 const editor=page.getByRole("dialog",{name:"Цена и расходы продажи",exact:true});
 await editor.getByLabel("Розничная цена после проверки рынка, ₽").fill("1650");
 await editor.locator("summary").filter({hasText:"Ozon · FBS"}).click();
 await editor.getByLabel("Отдельные расходы этого товара").last().check();
 await editor.getByLabel("Цена Ozon после проверки рынка, ₽").fill("2700");
 await editor.getByLabel("Комиссия, %",{exact:true}).fill("52");
 await editor.getByLabel("Эквайринг, %",{exact:true}).fill("1");
 await editor.getByLabel("Упаковка, ₽",{exact:true}).fill("150");
 await editor.getByLabel("Логистика, последняя миля, обработка, ₽",{exact:true}).fill("200");
 await editor.getByLabel("Потери, возвраты и прочие затраты, ₽",{exact:true}).fill("30");
 await editor.getByRole("button",{name:"Сохранить для пересчёта",exact:true}).click();
 await expect(editor).toBeHidden();
 await page.reload();
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 await order.getByRole('tab',{name:/^Все /}).click();
 await order.getByRole("textbox",{name:"Поиск строки закупки",exact:true}).fill("BONSAI");
 const reloaded=page.getByRole("dialog",{name:"Закупка № 4",exact:true}).getByRole("row").filter({hasText:"Бонсай Зантоксилум D15"});
 await reloaded.locator(".procurement-row-more > summary").click();
 await reloaded.getByRole("button",{name:"Цена и расходы продажи",exact:true}).click();
 await expect(editor.getByLabel("Розничная цена после проверки рынка, ₽")).toHaveValue("1650");
 await editor.locator("summary").filter({hasText:"Ozon · FBS"}).click();
 await expect(editor.getByLabel("Цена Ozon после проверки рынка, ₽")).toHaveValue("2700");
 await expect(editor.getByLabel("Комиссия, %",{exact:true})).toHaveValue("52");
 await expect(editor.getByLabel("Логистика, последняя миля, обработка, ₽",{exact:true})).toHaveValue("200");
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});

test("@desktop @phone pricing shows monthly costs and leaves unknown marketplace charges blank",async({page})=>{
 await mockProcurement(page);
 await openCalculatorSettings(page);
 await expect(page.getByLabel("Расходы в месяц, ₽",{exact:true})).toHaveValue("300000");
 const channels=page.locator("details.procurement-explanation").filter({has:page.locator("summary",{hasText:"FBS"})});
 await expect(channels).toHaveCount(2);
 for(const channel of await channels.all()) {
  await expect(channel.getByLabel("Комиссия, %",{exact:true})).toHaveValue("");
  await expect(channel.getByLabel("Логистика, последняя миля, обработка, ₽",{exact:true})).toHaveValue("");
 }
 await expect(page.getByLabel("Резерв, %",{exact:true})).toHaveCount(0);
 await expect(page.getByLabel("Логистика маркетплейса, ₽ за см высоты",{exact:true})).toHaveCount(0);
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});


test("@desktop defaults to active purchases and respects an explicit all filter",async({page})=>{
 await mockProcurement(page,{invoicePicker:true});
 await page.goto('/admin?section=procurement');
 await expect(page.getByLabel("Статус закупки")).toHaveValue("active");
 await page.getByLabel("Статус закупки").selectOption("all"); await page.reload();
 await expect(page.getByLabel("Статус закупки")).toHaveValue("all");
});
test("@desktop defaults to all purchases when there is no active purchase",async({page})=>{
 await mockProcurement(page,{unifiedReceived:true});
 await page.goto('/admin?section=procurement');
 await expect(page.getByLabel("Статус закупки")).toHaveValue("all");
 await expect(page.getByRole("table",{name:"Закупки",exact:true})).toContainText("Тестовый поставщик");
});
test("@desktop @phone invoice dimensions allow costing and receipt corrections preserve invoice values",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,currency:"EUR",dimensionReview:true});
 await page.goto('/admin?section=procurement&order=4');
 const order=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 await expect(order.getByRole('button',{name:'Проверить размеры',exact:true})).toHaveCount(0);
 await openPurchaseCosts(order);
 await expect(order.getByRole('button',{name:'Рассчитать',exact:true})).toBeEnabled();
 await order.getByRole('button',{name:'Приёмка',exact:true}).click();
 await order.getByRole('button',{name:'Внести изменения в размерах'}).click();
 const pot=order.getByRole('spinbutton',{name:'Горшок · Бонсай D10'});
 await expect(pot).toHaveValue('12');await pot.fill('10');
 await order.getByRole('button',{name:/Сохранить на сайте и отправить/}).click();
 await expect(order.getByText(/Размеры сохранены на сайте/)).toBeVisible();
 await expect(pot).toHaveValue('10');
 await expect(order.getByRole('row').filter({has:page.getByRole('spinbutton',{name:'Горшок · Бонсай D10'})})).toContainText('Ø 12 · 20');
});
test("@desktop @phone arithmetic mismatch blocks costing while receipt sizes stay available",async({page})=>{
 await mockProcurement(page,{invoicePicker:true,currency:"EUR",dimensionReview:true,blockers:["Итог документа не совпадает с суммой строк"]});
 await page.goto('/admin?section=procurement&order=4');
 const order=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 await expect(order.getByText("Итог документа не совпадает с суммой строк",{exact:true})).toBeVisible();
 await openPurchaseCosts(order);
 await expect(order.getByRole('button',{name:'Рассчитать',exact:true})).toBeDisabled();
 await order.getByRole('button',{name:'Приёмка',exact:true}).click();
 await order.getByRole('button',{name:'Внести изменения в размерах'}).click();
 await expect(order.getByRole('spinbutton',{name:'Горшок · Бонсай D10'})).toHaveValue('12');
});

 test("@desktop @phone unified prices are searchable and do not send prices",async({page})=>{
 await mockProcurement(page,{unified:true});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 await expect(dialog.getByRole('searchbox',{name:'Найти растение в расчёте'})).toHaveCount(0);
 await openPurchaseCosts(dialog);
 const preview=dialog.locator('details').filter({has:page.getByText('Цены по общей формуле',{exact:true})});
 await expect(preview.getByRole('searchbox',{name:'Найти растение в расчёте'})).toHaveCount(0);
 await preview.locator(':scope > summary').click();
 await expect(preview).toContainText('Рассчитано для 3 из 3 растений');
 await expect(preview.getByRole('button',{name:/Отправить|Применить/})).toHaveCount(0);
 await expect(preview).toContainText('1 705');
 await preview.getByRole('searchbox',{name:'Найти растение в расчёте'}).fill('absent');
 await expect(preview).toContainText('Растения не найдены');
 await preview.getByRole('searchbox',{name:'Найти растение в расчёте'}).fill('Unified');
 await expect(preview.getByRole('row').filter({hasText:'Unified plant D12'})).toHaveCount(1);
 for(const value of ['1 705','2 191']){
  const box=await preview.getByRole('cell').filter({hasText:value}).boundingBox();
  expect(box).not.toBeNull();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x+box!.width).toBeLessThanOrEqual(page.viewportSize()!.width);
 }
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
 });

 test("@desktop unified settings show the active markup and hide retired rounding",async({page})=>{
 await mockProcurement(page,{unified:true});
 await openCalculatorSettings(page);
 await expect(page.getByLabel('Заработок от себестоимости, %')).toHaveValue('60');
 await expect(page.getByLabel('Стартовая наценка на себестоимость, %')).toHaveCount(0);
 await expect(page.getByLabel('Округлять цены до ближайших 50 или 90')).toHaveCount(0);
 const wb=page.locator('details').filter({has:page.getByText('Wildberries · FBS',{exact:true})});
 await expect(wb.getByLabel('Упаковка, ₽',{exact:true})).toHaveCount(0);
 await expect(page.getByLabel('Материалы на отправление, ₽')).toHaveValue('100');
 });

 test("@desktop @phone completed supply publishes the selected channel from one list",async({page})=>{
 await mockProcurement(page,{unified:true,unifiedReceived:true});
 await page.goto('/admin?section=procurement&order=4');
 await page.getByLabel("Фильтр строк закупки",{exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'Закупка № 4',exact:true});
 await openPurchaseCosts(dialog);
 const list=dialog.getByRole('table',{name:'Изменения цен и размеров по каналам'});
 await expect(list.getByRole('columnheader')).toHaveText(['Растение','Сайт','СБИС','Ozon','Wildberries','Flowwow']);
 await expect(list.getByRole('row').filter({hasText:'Unified plant D12'})).toContainText('2 191');
 await dialog.getByRole('button',{name:'Выгрузить на Ozon',exact:true}).click();
 await expect(dialog.getByRole('region',{name:'Последняя выгрузка в Ozon'})).toContainText('Выгружено · 1');
 await expect(dialog.locator('#procurement-action-history')).toBeHidden();
 await expect(list).toBeVisible();
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
 });

test("@desktop @phone marketplace prices separate pending work, skipped plants and channel calculations",async({page})=>{
  await mockProcurement(page,{unified:true,unifiedReceived:true,marketplaceFeedback:true});
  await page.goto("/admin?section=procurement&order=4#procurement-prices");
  const order=page.getByRole("dialog",{name:"Закупка № 4",exact:true});
  const wb=order.getByRole("region",{name:"Последняя выгрузка в Wildberries"});
  await expect(wb).toContainText("В очереди · 1");
  await expect(wb).toContainText("Обрабатывается · 1");
  await wb.getByText("Пропущено · 1",{exact:true}).click();
  await expect(wb.getByText(/Араукария.*Нет связи с карточкой Wildberries/)).toBeVisible();
  await expect(order.getByText(/Сопоставить из зеркала/)).toHaveCount(0);
  const table=order.getByRole("table",{name:"Изменения цен и размеров по каналам"});
  await expect(table.getByRole("row").filter({hasText:"Араукария"})).not.toContainText("норматив");
  await expect(table.getByRole("row").filter({hasText:"Ликуала"})).toContainText("40 л");
  const ozonButton=order.getByRole("button",{name:"Выгрузить на Ozon",exact:true});
  await expect(ozonButton).toBeEnabled();
  await ozonButton.click();
  const ozon=order.getByRole("region",{name:"Последняя выгрузка в Ozon"});
  await expect(ozon).toContainText("Выгружено · 1");
  await ozon.getByText("Пропущено · 2",{exact:true}).click();
  await expect(ozon.getByText(/Араукария.*Нет связи/)).toBeVisible();
  await expect(ozon.getByText(/Ликуала.*норматива Ozon/)).toBeVisible();
  await expect(wb).toContainText("В очереди · 1");
});

test("@desktop @phone the Saby file downloads directly from the shared list",async({page},testInfo)=>{
 await mockProcurement(page,{firstSabyPrices:true});
 await page.goto('/admin?section=procurement&order=4#procurement-prices');
 const list=page.getByRole('table',{name:'Изменения цен и размеров по каналам'});
 await expect(list.getByRole('row').filter({hasText:'Новый товар 8'})).toContainText('643');
 const download=page.waitForEvent('download');
 await page.getByRole('button',{name:'Скачать цены для СБИС',exact:true}).click();
 expect((await download).suggestedFilename()).toBe('first-prices.xlsx');
 expect(await page.evaluate(()=>Reflect.get(window,'sabyExports'))).toEqual([{method:'POST',body:{firstPrices:Array.from({length:8},(_,index)=>({sabyId:`NEW-${index+1}`,priceRub:636+index}))}}]);
 await page.screenshot({path:testInfo.outputPath('first-saby-prices.png'),fullPage:true});
});

test('@desktop @phone поиск размера при закупке заполняет выбранный вариант',async({page},testInfo)=>{
 await mockProcurement(page,{sizeDefaults:true});
 await page.goto('/admin?section=procurement');
 await page.getByRole('button',{name:'Создать закупку',exact:true}).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
 await page.getByLabel('Выбрать Тестовый товар D10').check();
 await page.getByRole('button',{name:'Добавить выбранное',exact:true}).click();
 const d=page.getByRole('dialog',{name:'Новая закупка',exact:true});
 const picker=d.getByRole('combobox',{name:'Размер для Тестовый товар D10',exact:true});
 await picker.fill('SIZE-LARGE');
 await expect(d.getByRole('listbox',{name:'Найденные товары'}).getByRole('option')).toHaveCount(1);
 await page.screenshot({path:testInfo.outputPath('size-search.png')});
 await d.getByRole('listbox',{name:'Найденные товары'}).getByRole('option').click();
 await expect(d.getByLabel('Горшок, см',{exact:true})).toHaveValue('17');
 await expect(d.getByLabel('Высота, см',{exact:true})).toHaveValue('70');
 await expect(d.getByLabel('Штук в упаковке',{exact:true})).toHaveValue('8');
 await expect(d.locator('input[value="SIZE-LARGE"]')).toBeVisible();
});

test("@desktop @phone calculator infers source from edited amount and preserves parcel dimensions", async ({page}) => {
 await mockProcurement(page);
 await page.goto('/admin?section=procurement&view=calculator');
 await page.evaluate(()=>{
  const w=window as unknown as {calculatorInputs: Record<string,unknown>[]}; w.calculatorInputs=[];
  const original=window.fetch.bind(window);
  window.fetch=async (url,init)=>{
   if(String(url).includes('/pricing/preview')) {
    const input=JSON.parse(String(init?.body)); w.calculatorInputs.push(input);
    const retail=input.mode==='retail'?input.retailRub:1490;
    const q={priceRub:2490,contributionRub:600,missing:[]};
    return new Response(JSON.stringify({retailRub:retail,quotes:{site:{...q,priceRub:retail},wb:q,ozon:q}}),{headers:{'Content-Type':'application/json'}});
   }
   return original(url,init);
  };
 });
 const lastInput=()=>page.evaluate(()=>(window as unknown as {calculatorInputs: Record<string,unknown>[]}).calculatorInputs.at(-1));
 const calc=page.getByRole('region',{name:'Калькулятор цен'});
 await expect(calc.locator('input')).toHaveCount(3);
 await page.screenshot({path:test.info().outputPath("calculator-initial.png"),fullPage:true});
 await expect(calc.getByLabel('Курс, ₽/€')).toHaveCount(0);
 await calc.getByLabel('Цена поставщика, €').fill('4,85');
 await calc.getByLabel('Диаметр горшка, см').fill('14');
 await calc.getByLabel('Высота растения, см').fill('40');
 await calc.getByLabel('Длина коробки, см').fill('15');
 await calc.getByLabel('Ширина коробки, см').fill('15');
 await calc.getByLabel('Высота коробки, см').fill('50');
 await expect.poll(lastInput).toBeTruthy();
 await expect.poll(async()=>(await lastInput())?.mode).toBe('cost');
 await expect(calc.getByRole('combobox')).toHaveCount(0);
 await calc.getByLabel('Себестоимость, ₽').fill('1000,25');
 await expect(calc.getByLabel('Диаметр горшка, см')).toHaveCount(0);
 await calc.getByLabel('Наценка, %').fill('75');
 await expect.poll(async()=>(await lastInput())?.costRub).toBe(1000.25);
 await expect.poll(async()=>(await lastInput())?.mode).toBe('cost');
 await expect.poll(async()=>(await lastInput())?.markupRate).toBe(.75);
 await expect(calc.getByLabel('Цена в магазине, ₽')).toHaveValue('1490');
 await expect(calc.getByLabel('Цена WB, ₽')).toHaveCount(0);
 await expect(calc.getByLabel('Цена Ozon, ₽')).toHaveCount(0);
 await expect(calc.locator('aside')).toContainText('Wildberries');
 await expect(calc.locator('aside')).toContainText('Ozon');
 await calc.getByLabel('Цена в магазине, ₽').fill('2000,37');
 await expect.poll(async()=>(await lastInput())?.retailRub).toBe(2000.37);
 await expect.poll(async()=>(await lastInput())?.mode).toBe('retail');
 expect((await lastInput())?.costRub).toBeUndefined();
 await expect(calc.getByText(/остаётся .* с продажи/)).toHaveCount(0);
 await expect(calc.getByLabel('Наценка, %')).toHaveCount(0);
 await expect(calc.getByLabel('Диаметр горшка, см')).toHaveCount(0);
 await expect(calc.getByLabel('Высота растения, см')).toHaveCount(0);
 await expect(calc.getByLabel('Длина коробки, см')).toHaveValue('15');
 await expect(calc.getByRole('button',{name:'Копировать расчёт'})).toBeEnabled();
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
 await page.screenshot({path:test.info().outputPath("calculator.png"),fullPage:true});
 await page.getByRole('button',{name:"Закупки",exact:true}).click();
 await procurementTab(page, "Калькулятор цены");
 await expect(calc.getByLabel('Цена в магазине, ₽')).toHaveValue('2000,37');
 await expect(calc.getByLabel('Высота коробки, см')).toHaveValue('50');
 await calc.getByLabel('Цена поставщика, €').fill('4,85');
 await expect(calc.getByLabel('Диаметр горшка, см')).toBeEnabled();
 await expect(calc.getByLabel('Высота растения, см')).toHaveValue('40');
 await calc.getByLabel('Себестоимость, ₽').fill('1000,25');
 await expect(calc.getByLabel('Диаметр горшка, см')).toHaveCount(0);
 await expect(calc.getByLabel('Наценка, %')).toBeEnabled();
});

for (const width of [320, 390, 768]) {
  test(`@desktop кнопка закупки помещается на ${width} px`, async ({page}) => {
    await page.setViewportSize({width,height:844});
    await mockProcurement(page);
    await page.goto("/admin?section=procurement");
    await page.getByRole("button",{name:"Создать закупку",exact:true}).click();
  await page.getByRole("tab", {name:"Рекомендации",exact:true}).click();
    const button=await page.getByRole("button",{name:"Добавить выбранное",exact:true}).boundingBox();
    expect(button!.x).toBeGreaterThanOrEqual(0);
    expect(button!.x+button!.width).toBeLessThanOrEqual(width);
  });
}


test("@desktop создание закупки открывает состав и сохраняет доступ к рекомендациям", async ({page}) => {
  await mockProcurement(page);
  await page.goto("/admin?section=procurement");
  await expect(page.getByRole("navigation", {name:"Разделы закупок"}).getByRole("button", {name:/Что заказать/})).toHaveCount(0);
  await expect(page.getByRole("button", {name:"Загрузить инвойс / счёт",exact:true})).toBeVisible();
  await page.getByRole("button", {name:"Создать закупку",exact:true}).click();
  const draft=page.getByRole("dialog", {name:"Новая закупка",exact:true});
  await expect(draft.getByRole("tab", {name:/^Состав закупки/})).toHaveAttribute("aria-selected", "true");
  await expect(draft.getByRole("button", {name:"+ Новая строка",exact:true})).toBeVisible();
  await draft.getByRole("tab", {name:"Рекомендации",exact:true}).click();
  await expect(draft.getByRole("tabpanel",{name:"Рекомендации",exact:true})).toBeVisible();
  await draft.getByLabel("Выбрать Тестовый товар D10").check();
  await draft.getByRole("button",{name:"Добавить выбранное",exact:true}).click();
  await expect(draft.getByLabel("Количество упаковок",{exact:true})).toHaveValue("2");
  await draft.getByRole("tab",{name:"Рекомендации",exact:true}).click();
  await expect(draft.getByLabel("Выбрать Тестовый товар D10")).toHaveCount(0);
  await draft.getByRole("tab",{name:/^Состав закупки/}).click();
  await draft.getByRole("button",{name:"+ Новая строка",exact:true}).click();
  await expect(draft.getByLabel("Название у поставщика",{exact:true})).toHaveCount(2);
});

test("@desktop @phone Flowwow sends saved site prices only from the opened procurement price tab", async ({ page }) => {
  test.setTimeout(90_000);
  await mockProcurement(page, {flowwowPrices: "received", unified: true});
  let published = false;
  let queuedReads = 0;
  let reads = 0;
  const posts: unknown[] = [];
  await page.route("**/orders/4/flowwow-prices", async (route) => {
    if (route.request().method() === "POST") {
      posts.push(route.request().postDataJSON());
      published = true;
    } else {
      reads++;
      if (published) queuedReads++;
    }
    const synced = queuedReads > 1;
    await route.fulfill({ json: {
      fingerprint: published ? "confirmed" : "saved-prices-v1",
      items: [
        { variantId: 777, name: "Unified plant D12", currentMinor: synced ? 99050 : 75000, nextMinor: 99050, status: synced ? "synced" : published ? "queued" : "ready" },
        { variantId: 902, name: "Тестовый фикус", nextMinor: 59800, status: "unlinked" },
      ],
    }});
  });
  await page.goto("/admin?section=procurement&order=4");
  const order = page.getByRole("dialog", {name: "Закупка № 4", exact: true});
  const tab = order.getByRole("button", {name: "Расчёт и цены", exact: true});
  await expect(tab).toBeVisible({timeout: 15000});
  expect(reads).toBe(0);
  await tab.click();
  const cell = order.getByRole("row").filter({hasText: "Unified plant D12"}).locator('td[data-label="Flowwow"]');
  await expect(cell).toContainText(/750\s*₽\s*→\s*990,50\s*₽/, {timeout: 15000});
  const unlinked = order.getByRole("row").filter({hasText: "Тестовый фикус"}).locator('td[data-label="Flowwow"]');
  await expect(unlinked).toHaveText("Нет связи");
  const publish = order.getByRole("button", {name: "Выгрузить на Flowwow"});
  await page.clock.install();
  const afterPublish = page.waitForResponse(response =>
    response.request().method() === "GET" && response.url().endsWith("/flowwow-prices"));
  await publish.click();
  await afterPublish;
  await expect(cell).toContainText("В очереди");
  await expect(publish).toBeDisabled();
  await page.clock.runFor(250);
  await page.clock.fastForward(30_001);
  await expect(cell).toContainText("Цена совпадает", {timeout: 15000});
  expect(queuedReads).toBeGreaterThanOrEqual(2);
  expect(posts).toEqual([{fingerprint: "saved-prices-v1"}]);
  expect(await page.evaluate(() => Reflect.get(window, "otherPriceWrites"))).toEqual([]);
  await expect(unlinked).toHaveText("Нет связи");
});

test("@desktop @phone Flowwow shows persistent results and retries only failed prices", async ({
  page,
}) => {
  test.setTimeout(90_000);
  await mockProcurement(page, { flowwowPrices: "received" });
  const items = [
    { variantId: 930, name: "Совпадающий размер", status: "synced" },
    { variantId: 931, name: "Новая цена", status: "ready", currentMinor: 120000, nextMinor: 130000 },
    {
      variantId: 932,
      name: "Ошибка обновления",
      status: "failed",
      currentMinor: 100000,
      nextMinor: 110000,
      message: "Цена отклонена",
    },
    { variantId: 933, name: "Размер в очереди", status: "queued" },
    { variantId: 934, name: "Размер обрабатывается", status: "processing" },
    { variantId: 935, name: "Проверяемый размер", status: "needs_attention" },
    { variantId: 936, name: "Размер без связи", status: "unlinked" },
    {
      variantId: 937,
      name: "Размер недоступен",
      status: "blocked",
      message: "Не удалось проверить цену связанного товара в Flowwow",
    },
    ...Array.from({ length: 20 }, (_, i) => ({
      variantId: 950 + i,
      name: `Размер без связи ${i + 1}`,
      status: "unlinked",
    })),
    {
      variantId: 980,
      name: "Поздняя строка с ошибкой",
      status: "failed",
      message: "Flowwow вернул ошибку цены",
    },
  ];
  const posts: unknown[] = [];
  let reads = 0;
  await page.route("**/orders/4/flowwow-prices", async (route) => {
    if (route.request().method() === "POST") {
      const request = route.request().postDataJSON();
      posts.push(request);
      const target = request.retryFailed ? "failed" : "ready";
      for (const item of items) {
        if (item.status === target) item.status = "queued";
      }
      return route.fulfill({ json: { items, fingerprint: "not-a-GET-token" } });
    }
    reads++;
    return route.fulfill({ json: { items, fingerprint: `preview-${reads}` } });
  });

  await page.goto("/admin?section=procurement&order=4#procurement-prices");
  const summary = page.getByRole("group", { name: "Результат выгрузки Flowwow" });
  const retry = page.getByRole("button", { name: "Повторить ошибки Flowwow", exact: true });
  const publish = page.getByRole("button", { name: "Выгрузить на Flowwow", exact: true });
  for (const status of [
    "Цены совпадают · 1",
    "В работе · 2",
    "Готовы · 1",
    "Ошибки · 2",
    "Требуют проверки · 1",
    "Без связи · 21",
    "Выгрузка недоступна · 1",
  ]) {
    await expect(summary.getByText(status, { exact: true })).toBeVisible();
  }
  await expect(page.getByRole("row").filter({ hasText: "Поздняя строка с ошибкой" })).toHaveCount(0);
  await summary.getByText("Ошибки · 2", { exact: true }).click();
  await expect(summary.getByText("Ошибка обновления — Цена отклонена", { exact: true })).toBeVisible();
  await expect(
    summary.getByText("Поздняя строка с ошибкой — Flowwow вернул ошибку цены", { exact: true }),
  ).toBeVisible();
  const initialReads = reads;
  await summary.getByRole("button", { name: "Обновить цены Flowwow", exact: true }).click();
  await expect.poll(() => reads).toBeGreaterThan(initialReads);
  expect(posts).toHaveLength(0);
  await expect(retry).toBeEnabled();
  const retryToken = `preview-${reads}`;
  await retry.click();
  await expect(summary.getByText("В работе · 4", { exact: true })).toBeVisible();
  await expect(summary.getByText("Готовы · 1", { exact: true })).toBeVisible();
  await expect(summary.getByText("Требуют проверки · 1", { exact: true })).toBeVisible();
  await expect(retry).toHaveCount(0);
  expect(posts).toEqual([{ fingerprint: retryToken, retryFailed: true }]);

  await page.reload();
  await expect(summary.getByText("В работе · 4", { exact: true })).toBeVisible();
  await expect(summary.getByText(/^Ошибки/)).toHaveCount(0);
  await expect(publish).toBeEnabled();
  const publicationToken = `preview-${reads}`;
  expect(publicationToken).not.toBe(retryToken);
  await publish.click();
  await expect(summary.getByText("В работе · 5", { exact: true })).toBeVisible();
  expect(posts).toEqual([
    { fingerprint: retryToken, retryFailed: true },
    { fingerprint: publicationToken },
  ]);
  expect(await page.evaluate(() => Reflect.get(window, "otherPriceWrites"))).toEqual([]);
});

test("@desktop Flowwow preview without an edit token shows errors without allowing a retry", async ({
  page,
}) => {
  await mockProcurement(page, { flowwowPrices: "received" });
  let posts = 0;
  await page.route("**/orders/4/flowwow-prices", async (route) => {
    if (route.request().method() === "POST") posts++;
    await route.fulfill({
      json: { items: [{ variantId: 932, name: "Ошибка обновления", status: "failed" }] },
    });
  });
  await page.goto("/admin?section=procurement&order=4#procurement-prices");
  const summary = page.getByRole("group", { name: "Результат выгрузки Flowwow" });
  await expect(summary.getByText("Ошибки · 1", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Повторить ошибки Flowwow", exact: true }),
  ).toBeDisabled();
  await expect(page.getByRole("button", { name: "Выгрузить на Flowwow", exact: true })).toBeDisabled();
  expect(posts).toBe(0);
});

test("@desktop Flowwow procurement refreshes a stale price preview before another explicit send", async ({page}) => {
  test.setTimeout(90_000);
  await mockProcurement(page, {flowwowPrices: "ready_to_receive"});
  const posts: unknown[] = [];
  let reads = 0;
  await page.route("**/orders/4/flowwow-prices", async (route) => {
    if (route.request().method() === "POST") {
      posts.push(route.request().postDataJSON());
      return route.fulfill({status: 409, json: {error: "Цены или связи Flowwow изменились."}});
    }
    reads++;
    return route.fulfill({json: {
      fingerprint: "preview-" + reads,
      items: [{variantId: 921, name: "Папоротник", nextMinor: 52000, status: reads === 1 ? "ready" : "blocked", message: reads === 1 ? "" : "Проверьте цену на сайте"}],
    }});
  });
  await page.goto("/admin?section=procurement&order=4#procurement-prices");
  const button = page.getByRole("button", {name: "Выгрузить на Flowwow"});
  await expect(button).toBeEnabled({timeout: 15000});
  await button.click();
  await expect(page.getByText(/Цены или связи Flowwow изменились/)).toBeVisible();
  await expect(page.getByText("Проверьте цену на сайте")).toBeVisible();
  await expect(button).toBeDisabled();
  expect(posts).toEqual([{fingerprint: "preview-1"}]);
});

test("@desktop an empty Flowwow price preview finishes without offering an export", async ({page}) => {
  await mockProcurement(page, {flowwowPrices: "received"});
  let finish!: () => void;
  const released = new Promise<void>(resolve => {finish = resolve;});
  let posts = 0;
  await page.route("**/orders/4/flowwow-prices", async route => {
    if (route.request().method() === "POST") posts++;
    await released;
    return route.fulfill({json: {items: []}});
  });
  await page.goto("/admin?section=procurement&order=4#procurement-prices");
  const button = page.getByRole("button", {name: "Выгрузить на Flowwow"});
  const checking = page.getByText("Проверяем цены Flowwow…");
  try {
    await expect(checking).toBeVisible({timeout: 15000});
    await expect(button).toBeDisabled();
    await expect(page.getByText("Нет сопоставленных растений для публикации.")).toHaveCount(0);
  } finally {
    finish();
  }
  await expect(checking).toBeHidden();
  await expect(button).toBeDisabled();
  await expect(page.getByText("Нет сопоставленных растений для публикации.")).toBeVisible();
  expect(posts).toBe(0);
});
