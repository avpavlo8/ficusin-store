import { expect, test } from "@playwright/test";
import { horizontalOverflow, mockApi, owner } from "./helpers";

test("@desktop @phone сертификат резервируется только при самовывозе", async ({
  page,
}) => {
  await mockApi(page);
  await page.route("**/api/v1/gifts/check", (r) =>
    r.fulfill(
      r.request().postDataJSON().code === "001"
        ? { json: { balance: 100000 } }
        : { status: 400, json: { error: "Неверный код" } },
    ),
  );
  await page.route("**/api/v1/orders", (r) =>
    r.fulfill({ json: { orderNumber: "WEB-1001" } }),
  );
  await page.goto("/");
  const card = page.locator(".storefront-card", { hasText: "Аглаонема Мария" });
  await card.getByRole("button", { name: "В корзину" }).click();
  await card.getByRole("button", { name: /Перейти в корзину/ }).click();
  await page
    .locator(".cart-page-panel")
    .getByRole("button", { name: "Оформить заказ" })
    .click();
  const panel = page.locator(".checkout-page-panel");
  await panel.getByLabel("Имя").fill("Анна");
  await panel.getByLabel("Телефон").fill("9151234567");
  await panel.getByLabel("Email для чека").fill("buyer@example.com");
  for (const name of ["delivery", "consent", "offerAccepted"])
    await panel
      .locator(
        'input[name="' +
          name +
          '"]' +
          (name === "delivery" ? '[value="pickup"]' : ""),
      )
      .check();
  await panel.locator("[name=paymentMethod][value=gift]").check();
  const submit = panel.getByRole("button", { name: /Оформить заказ/ });
  await expect(submit).toBeDisabled();
  await panel.getByLabel("Номер сертификата").fill("001");
  await panel.getByLabel("PIN", { exact: true }).fill("87654321");
  await panel.getByRole("button", { name: "Проверить и применить" }).click();
  await expect(panel.locator(".gift-checkout")).toContainText(
    /К доплате при выдаче · 490/,
  );
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
  const order = page.waitForRequest("**/api/v1/orders");
  await submit.click();
  expect((await order).postDataJSON()).toMatchObject({
    paymentMethod: "on_delivery",
    gift: { code: "001", pin: "87654321", expectedMinor: 100000 },
  });
  await expect(panel.getByText(/Сумма зарезервирована/)).toBeVisible();
});
test("@desktop @phone выдача сертификата и скачивание макета", async ({
  page,
}, testInfo) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/admin/dashboard", (r) =>
    r.fulfill({
      json: {
        user: { fullName: "Анна" },
        role: "owner",
        permissions: ["orders.edit"],
        dashboard: {},
      },
    }),
  );
  await page.route("**/api/v1/admin/gifts*", (r) => {
    if (r.request().method() === "GET")
      return r.fulfill({ json: { items: [] } });
    const data = r.request().postDataJSON();
    expect(data).toMatchObject({
      kind: "issue",
      saby: "001",
      receipt: "1234567890123456/123",
      amount: 4000,
    });
    return r.fulfill({
      json: {
        ...data,
        code: "123456789012",
        pin: "87654321",
        face: data.amount,
        balance: data.amount,
        events: [],
      },
    });
  });
  await page.goto("/admin?section=gifts");
  await page.getByText("Выпустить сертификат", { exact: true }).click();
  await page.getByLabel("Номинал в рублях").fill("40");
  await page.getByLabel("Номер проданного").fill("001");
  await page.getByLabel("Кому", { exact: true }).fill("Екатерине");
  await page.getByLabel("От кого").fill("Александра");
  await page
    .getByLabel("Поздравление")
    .fill("Пусть дома станет ещё больше зелени!");
  await page.getByLabel("ФН/ФД").fill("1234567890123456/123");
  await page.getByLabel("Сверил сумму").check();
  page.once("dialog", (dialog) => dialog.accept());
  await page.getByRole("button", { name: /Выпустить на/ }).click();
  await expect(page.getByText(/PIN 87654321/)).toBeVisible();
  await expect(page.getByText(/Скачать PDF/)).toBeVisible();
  if (testInfo.project.name === "desktop") {
    for (const ext of ["PNG", "PDF"]) {
      const [file] = await Promise.all([
        page.waitForEvent("download"),
        page.getByText("Скачать " + ext).click(),
      ]);
      expect(file.suggestedFilename()).toBe("ficusin-001." + ext.toLowerCase());
      await file.saveAs(testInfo.outputPath("gift." + ext.toLowerCase()));
    }
  }
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});

test("@desktop @phone старый QR открывает номер Saby и повторную печать без смены PIN", async ({
  page,
}) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/admin/dashboard", (r) =>
    r.fulfill({
      json: {
        user: { fullName: "Анна" },
        role: "owner",
        permissions: ["orders.edit"],
        dashboard: {},
      },
    }),
  );
  const card = {
    code: "123456789012",
    saby: "001",
    face: 4000,
    balance: 4000,
    held: 0,
    version: 1,
    recipient: "Анна",
    sender: "",
    greeting: "",
    events: [],
  };
  const actions: string[] = [];
  await page.route("**/api/v1/admin/gifts*", (r) => {
    if (r.request().method() === "GET") {
      const query = new URL(r.request().url()).searchParams.get("q");
      return r.fulfill({
        json: {
          items: query === card.saby || query === card.code ? [card] : [],
        },
      });
    }
    const data = r.request().postDataJSON();
    actions.push(data.kind);
    expect(data.code).toBe(card.code);
    if (data.kind === "reprint") expect(data.pin).toBe("87654321");
    return r.fulfill({
      json: { ...card, pin: data.kind === "reprint" ? data.pin : undefined },
    });
  });
  await page.goto("/admin?section=gifts");
  for (const key of [card.saby, card.code]) {
    await page.getByLabel("Поиск сертификата").fill(key);
    await page.getByRole("button", { name: "Найти", exact: true }).click();
    await expect(
      page.getByRole("heading", { name: /Сертификат № 001/ }),
    ).toBeVisible();
    await expect(page.locator(".gift-admin")).not.toContainText(card.code);
    if (key === card.saby)
      await page.getByRole("button", { name: "К журналу" }).click();
  }
  await page.getByLabel("PIN с сертификата").fill("87654321");
  await page.getByRole("button", { name: /Скачать повторно/ }).click();
  await expect(page.getByText(/Скачать PDF/)).toBeVisible();
  expect(actions).toEqual(["view", "view", "reprint"]);
});

test("@desktop @phone выбор продажи Saby сохраняет нули и не дублирует чек", async ({
  page,
}) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/admin/dashboard", (r) =>
    r.fulfill({
      json: {
        user: { fullName: "Анна" },
        role: "owner",
        permissions: ["orders.edit"],
        dashboard: {},
      },
    }),
  );
  await page.route("**/api/v1/admin/gifts?*", (r) =>
    r.fulfill({ json: { items: [] } }),
  );
  await page.route("**/api/v1/admin/gifts/payments", (r) =>
    r.fulfill({
      json: {
        items: [],
        issues: [
          {
            number: "001",
            amount: 4000,
            receipt: "1234567890123456/123",
            time: "13:12",
          },
          {
            number: "002",
            amount: 40050,
            receipt: "1234567890123456/124",
            time: "13:20",
          },
        ],
        links: { "1234567890123456/123": "001" },
      },
    }),
  );
  await page.goto("/admin?section=gifts");
  await expect(
    page.getByRole("button", { name: /Бланк уже создан/ }),
  ).toBeDisabled();
  await page.route("**/api/v1/admin/gifts/sales?day=2026-01-02", (r) =>
    r.fulfill({
      json: {
        day: "2026-01-02",
        items: [
          {
            number: "0009",
            time: "13:00",
            amount: 100000,
            receipt: "1234567890123456/55",
          },
        ],
        links: {},
      },
    }),
  );
  await page.getByText("Продажи СБИС за другую дату").click();
  const day = page.getByLabel("Дата продажи по Москве");
  await day.fill("2026-01-02");
  await page.getByRole("button", { name: "Показать продажи" }).click();
  await expect(page.getByText(/№ 0009 · 13:00/)).toBeVisible();
  await expect(page.getByRole("button", { name: /0009/ })).toHaveCount(0);
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
  const archive = page.locator("details").filter({hasText:"Продажи СБИС за другую дату"});
  await archive.getByRole("button",{name:"Печать оплаченного сертификата"}).click();
  const original=archive.getByLabel("Номер с телефона покупателя");
  await original.fill("9");
  const proof=archive.getByLabel(/Сверил оригинал/);
  await expect(proof).toBeDisabled();
  await original.fill("0009");
  await proof.check();
  const pdf=archive.getByRole("button",{name:/Скачать PDF/});
  await expect(pdf).toBeVisible();
  const download=page.waitForEvent("download");
  await pdf.click();
  expect((await download).suggestedFilename()).toBe("ficusin-0009.pdf");
  await original.fill("9");
  await expect(pdf).toHaveCount(0);
  await day.fill("2026-01-03");
  await expect(page.getByText(/№ 0009 · 13:00/)).toHaveCount(0);
  await page.getByRole("button", { name: /Оформить по чеку СБИС/ }).click();
  await expect(page.getByLabel("Номер проданного")).toHaveValue("002");
  await expect(page.getByLabel("Номер проданного")).not.toBeEditable();
  await expect(page.getByLabel("Номинал в рублях")).not.toBeEditable();
  await expect(page.getByLabel("ФН/ФД из чека")).not.toBeEditable();
  await page.getByLabel("Сверил сумму").check();
  page.once("dialog", (dialog) => dialog.accept());
  let sent;
  await page.route("**/api/v1/admin/gifts", (r) => {
    sent = r.request().postDataJSON();
    return r.fulfill({
      status: 409,
      json: { error: "Продажа не подтверждена СБИС" },
    });
  });
  await page.getByRole("button", { name: /Выпустить на/ }).click();
  await expect(page.getByText("Продажа не подтверждена СБИС")).toBeVisible();
  expect(sent).toMatchObject({
    kind: "sabyIssue",
    saby: "002",
    amount: 40050,
    receipt: "1234567890123456/124",
  });
  await page.route("**/api/v1/admin/gifts/sales", (r) =>
    r.fulfill({
      json: {
        items: [
          {
            number: "001",
            amount: 4000,
            receipt: "1234567890123456/123",
            time: "13:12",
          },
          {
            number: "002",
            amount: 40050,
            receipt: "1234567890123456/124",
            time: "13:20",
          },
        ],
        links: { "1234567890123456/123": "0001" },
      },
    }),
  );
  await page.goto("/admin?section=gifts");
  await page.getByText("Выпустить сертификат", { exact: true }).click();
  await page.getByRole("button", { name: /Выбрать продажу из Saby/ }).click();
  await expect(
    page.getByRole("button", { name: /Расхождение/ }),
  ).toBeDisabled();
  await page.getByRole("button", { name: /Заполнить по чеку/ }).click();
  await expect(page.getByLabel("Номинал в рублях")).toHaveValue("400.5");
  await expect(page.getByLabel("Номер проданного")).toHaveValue("002");
  await expect(page.getByLabel("ФН/ФД из чека")).toHaveValue(
    "1234567890123456/124",
  );
  await expect(
    page.getByRole("button", { name: /Выпустить на/ }),
  ).toBeDisabled();
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});

test("@desktop @phone владелец сверяет заблокированный сертификат по двум чекам", async ({
  page,
}) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/admin/dashboard", (r) =>
    r.fulfill({
      json: {
        user: { fullName: "Анна" },
        role: "owner",
        permissions: ["orders.edit"],
        dashboard: {},
      },
    }),
  );
  const receipt = "1234567890123456/55",
    paid = "1234567890123456/56";
  const card = {
    code: "123456789012",
    saby: "00072",
    face: 5000,
    balance: 5000,
    blocked: true,
    held: 0,
    version: 2,
    recipient: "Тест",
    events: [
      { kind: "issue", receipt, amount: 5000, at: "2026-01-02T09:00:00Z" },
    ],
  };
  await page.route("**/api/v1/admin/gifts?*", (r) =>
    r.fulfill({ json: { items: [card] } }),
  );
  await page.route("**/api/v1/admin/gifts/sales", (r) =>
    r.fulfill({
      json: {
        items: [{ number: "0072", receipt, time: "12:00", amount: 5000 }],
        payments: [
          { paymentOrder: "222", receipt: paid, time: "12:07", amount: 5000 },
        ],
        links: { [receipt]: card.saby },
      },
    }),
  );
  await page.route("**/api/v1/admin/gifts", (r) => {
    const body = r.request().postDataJSON();
    if (body.kind === "view") return r.fulfill({ json: card });
    expect(body).toMatchObject({
      kind: "reconcile",
      saby: "0072",
      amount: 5000,
      version: 2,
      receipt: paid,
    });
    return r.fulfill({
      json: {
        ...card,
        saby: "0072",
        balance: 0,
        version: 3,
        events: [
          {
            ...card.events[0],
            kind: "spend",
            receipt: paid,
            previous: card.saby,
          },
        ],
      },
    });
  });
  await page.goto("/admin?section=gifts");
  await page.getByRole("button", { name: /№ 00072/ }).click();
  await page.getByText(/Сверить ошибку/).click();
  await page.getByText("Сверить чеки за сегодня").click();
  await page.getByRole("radio", { name: /Продажа № 222/ }).check();
  const submit = page.getByRole("button", { name: /Исправить номер/ });
  await expect(submit).toBeDisabled();
  await page.getByRole("checkbox", { name: /В истории № 0072/ }).check();
  await submit.click();
  await expect(
    page.getByRole("heading", { name: /0072 · Исчерпан · Заблокирован/ }),
  ).toBeVisible();
  await expect(page.getByText(/Сверка № 00072/)).toBeVisible();
});

test("@desktop @phone одна оплата для бумаги и электронной версии без чата", async ({page},info) => {
  await mockApi(page, owner);
  let enabled = false;
  let loads = 0;
  await page.route("https://site.saby.ru/booking/**", (r) => {
    loads++;
    return r.fulfill({ contentType: "text/html; charset=utf-8", body: "<input aria-label='Amount'>" });
  });
  await page.route("**/api/v1/gifts/widget", (r) => r.fulfill({json:{enabled}}));
  await page.goto("/certificates");
  const main = page.locator(".certificate-page");
  await expect(page.getByRole("heading", { name: "Подарочный сертификат", exact: true })).toBeVisible();
  await expect(main.getByRole("status")).toContainText(/временно недоступна|более новой/);
  await expect(main.locator("iframe")).toHaveCount(0);
  await page.getByRole("button", { name: /Бумажный/ }).click();
  await expect(page.getByText(/распечатаем сертификат при вас/)).toBeVisible();
  await expect(main).not.toContainText(/СБИС|Saby|в чат/i);
  await expect(page).toHaveURL(/format=paper/);
  enabled = true;
  await page.reload();
  await expect(page.getByRole("button", {name:/Бумажный/})).toHaveAttribute("aria-pressed","true");
  if (info.project.name === "iphone" && /iPhone OS 15_/.test(info.project.use.userAgent ?? "")) {
    await expect(main.getByRole("status")).toContainText(/более новой/);
    await expect(main.locator("iframe")).toHaveCount(0);
    return;
  }
  const widget = page.getByTitle("Покупка сертификата Фикусина");
  await expect(widget).toHaveAttribute("src", /^https:\/\/site\.saby\.ru\/booking\/.*pointId=278$/);
  await expect(page.locator(".tab-bar")).toBeHidden();
  const amount=widget.contentFrame().getByLabel("Amount");
  await amount.fill("3500");
  await page.getByRole("button", {name:/Электронный/}).click();
  await expect(page.getByText(/Ссылка по СМС/)).toBeVisible();
  await expect(amount).toHaveValue("3500");
  await expect(page).toHaveURL(/\/certificates$/);
  await page.getByRole("button", {name:/Бумажный/}).click();
  await expect(amount).toHaveValue("3500");
  expect(loads).toBe(1);
  await expect(page.locator("#quick-chat")).toBeHidden();
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});

test("@desktop @phone кассир выбирает чек на сумму резерва без ручного ввода", async ({
  page,
}) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/admin/dashboard", (r) =>
    r.fulfill({
      json: {
        user: { fullName: "Анна" },
        role: "manager",
        permissions: ["orders.edit"],
        dashboard: {},
      },
    }),
  );
  const card = {
    code: "123456789012",
    saby: "0072",
    face: 5000,
    balance: 5000,
    held: 3000,
    mine: true,
    claimed: true,
    version: 3,
    recipient: "Тест",
    events: [],
  };
  const receipt = "1234567890123456/55";
  await page.route("**/api/v1/admin/gifts?*", (r) =>
    r.fulfill({ json: { items: [card] } }),
  );
  await page.route("**/api/v1/admin/gifts/payments", (r) =>
    r.fulfill({
      json: {
        items: [
          {
            paymentOrder: "222",
            receipt,
            time: "12:07",
            amount: 3000,
            mixed: true,
          },
          {
            paymentOrder: "223",
            receipt: "1234567890123456/56",
            time: "12:08",
            amount: 5000,
          },
        ],
      },
    }),
  );
  await page.route("**/api/v1/admin/gifts", (r) => {
    const body = r.request().postDataJSON();
    if (body.kind === "view") return r.fulfill({ json: card });
    expect(body).toMatchObject({
      kind: "receiptSpend",
      code: card.code,
      version: 3,
      receipt,
    });
    return r.fulfill({
      json: {
        ...card,
        mine: false,
        claimed: false,
        balance: 2000,
        held: 0,
        version: 4,
      },
    });
  });
  await page.goto("/admin?section=gifts");
  await page.getByRole("button", { name: /№ 0072/ }).click();
  await page.getByRole("button", { name: /Продажа № 222/ }).click();
  await expect(page.getByText(/Продажа № 223/)).toHaveCount(0);
  await page.getByRole("button", { name: /Сверил в СБИС/ }).click();
  await expect(page.getByText("20 ₽ из 50 ₽", { exact: true })).toBeVisible();
});
