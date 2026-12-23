import { expect, test, type Page } from "@playwright/test";
import { mockApi, owner, setStoredCounts } from "./helpers";

test("@desktop @phone delivery animations keep one shop image and checkout actions align", async ({ page }) => {
  await mockApi(page);
  await setStoredCounts(page, [], { "1": 1 });
  await page.route("**/api/v1/delivery/cdek?action=status", route => route.fulfill({ json: { available: true } }));
  await page.goto("/checkout");
  for (let selection = 0; selection < 3; selection++) {
    await page.locator('input[name="delivery"][value="pickup"]').check();
    await expect(page.locator('.checkout-delivery-art[data-kind="pickup"] img')).toHaveCount(1);
    await expect(page.locator('.delivery-shop-entrance')).toHaveCount(1);
    await page.locator('input[name="delivery"][value="cdek"]').check();
  }
  await page.route("**/api/v1/delivery/cdek?action=cities&city=*", route => {
    expect(new URL(route.request().url()).searchParams.get("city")).toBe("Ряз");
    return route.fulfill({ json: { cities: [{ code: 159, city: "Рязань, Рязанская область, Россия" }] } });
  });
  await page.getByLabel("Город получения", { exact: true }).fill("Ряз");
  await expect(page.getByRole("listbox", { name: "Найденные города" }).getByRole("button", { name: /Рязань/ })).toBeVisible();
  const widths = (page.viewportSize()!.width > 850) ? [1280] : [390, 375, 320];
  for (const width of widths) {
    await page.setViewportSize({ width, height: 844 });
    const back = (await page.getByRole("link", { name: "Назад в корзину" }).boundingBox())!;
    const submit = (await page.locator('.checkout-navigation .primary-button').boundingBox())!;
    expect(Math.abs(back.y - submit.y)).toBeLessThanOrEqual(1);
    expect(back.x + back.width).toBeLessThanOrEqual(submit.x);
    expect(submit.x + submit.width).toBeLessThanOrEqual(width);
    const frame = (await page.locator('.checkout-delivery-art[data-kind="pickup"] .delivery-art-frame').boundingBox())!;
    const image = (await page.locator('.delivery-shop-image').boundingBox())!;
    expect(Math.abs(frame.height - image.height)).toBeLessThanOrEqual(1);
    expect(Math.abs(frame.y - image.y)).toBeLessThanOrEqual(1);
  }
});

async function openDeliveryStep(page: Page, quantity = 1) {
  await setStoredCounts(page, [], { "1": quantity });
  await page.goto("/checkout");
  const contact = page.locator(".checkout-contact-section");
  await contact.getByLabel("Имя").fill("Александр");
  await contact.getByLabel("Телефон").fill("9151234567");
  await contact.getByLabel("Email для чека").fill("client@example.com");
  await expect(page.locator(".checkout-delivery-section")).toBeVisible();
}

test("@desktop покупателю доступны только самовывоз и СДЭК", async ({ page }) => {
  await mockApi(page);
  await page.route("**/api/v1/delivery/cdek?action=status", (route) =>
    route.fulfill({ json: { available: true } }));
  await openDeliveryStep(page);

  const methods = page.locator('.checkout-delivery-section input[name="delivery"]');
  await expect(methods).toHaveCount(2);
  await expect(methods.nth(0)).toHaveValue("pickup");
  await expect(methods.nth(1)).toHaveValue("cdek");
  await methods.nth(1).check();
  await expect(page.getByLabel("Курьером до двери")).toHaveCount(0);
  await expect(page.getByLabel("Курьер по Рязани")).toHaveCount(0);
  await expect(page.getByLabel("Почта России")).toHaveCount(0);
});

test("@desktop оформление показывает персональную скидку до отправки", async ({ page }) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/auth/me", (route) => route.fulfill({
    json: { user: { ...owner.user, retailDiscountBps: 100 } },
  }));
  await setStoredCounts(page, [], { "1": 1 });
  await page.goto("/checkout");

  const summary = page.locator(".checkout-order-summary");
  await expect(summary).toContainText(/До персональной скидки\s*1.?490/);
  await expect(summary).toContainText(/Персональная скидка 1%\s*−14,90/);
  await expect(summary).toContainText(/Растения, без доставки\s*1.?475,10/);
  await expect(summary).toContainText("Выберите способ получения");
});

test("@desktop @phone СДЭК рассчитывает тариф для нескольких растений при оформлении", async ({ page }) => {
  await mockApi(page);
  await page.route("**/api/v1/delivery/cdek?action=status", (route) =>
    route.fulfill({ json: { available: true } }));
  await page.route("**/api/v1/delivery/cdek?action=cities&city=*", (route) =>
    route.fulfill({ json: { cities: [{ code: 44, city: "Москва", region: "Москва" }] } }));
  await page.route("**/api/v1/delivery/cdek?action=offices&cityCode=*", (route) =>
    route.fulfill({ json: { offices: [{ code: "MSK1", name: "ПВЗ", location: { city: "Москва", address: "Тверская, 1" } }] } }));
  await page.route("**/api/v1/delivery/cdek", (route) =>
    route.fulfill({ json: { quotes: [{ tariffCode: 136, tariffName: "Склад — склад", price: 590, daysMin: 2, daysMax: 3 }, { tariffCode: 137, tariffName: "Экспресс", price: 810, daysMin: 1, daysMax: 2 }] } }));
  await openDeliveryStep(page, 2);

  const submit = page.locator('.checkout-navigation button.primary-button');
  await expect(submit).toBeDisabled();
  await page.locator('input[name="delivery"][value="cdek"]').check();
  const summary = page.locator(".checkout-order-summary");
  await expect(summary).toContainText("Выберите город");
  await expect(summary).not.toContainText("Уточнит менеджер");
  await expect(page.getByLabel("Город получения")).toHaveAttribute("required", "");
  await page.getByLabel("Город получения").fill("Моск");
  await expect(submit).toBeDisabled();
  await page.getByRole("listbox", { name: "Найденные города" }).getByRole("button", { name: /Москва/ }).click();
  await expect(summary).toContainText("Выберите пункт выдачи");
  await expect(submit).toBeDisabled();
  await page.getByLabel("Пункт выдачи").click();
  await page.getByRole("listbox", { name: "Пункты выдачи" }).getByRole("button", { name: /Тверская, 1/ }).click();

  await expect(summary).toContainText(/Растения\s*2.?980/);
  await expect(summary).toContainText(/Доставка\s*590/);
  await expect(summary).toContainText(/Итого\s*3.?570/);
  await expect(page.getByRole("switch", { name: /упаковать в одну коробку/i })).toHaveCount(0);
  await page.getByRole("radio", { name: /Экспресс/ }).check();
  await expect(summary).toContainText(/Итого\s*3.?790/);
  await expect(submit).toBeDisabled();
  await page.locator('input[name="offerAccepted"]').check();
  await page.locator('input[name="consent"]').check();
  await expect(submit).toBeEnabled();
  await page.getByLabel("Email для чека").fill("invalid-email");
  await expect(submit).toBeDisabled();
  await page.getByLabel("Email для чека").fill("client@example.com");
  await expect(submit).toBeEnabled();
  await page.getByLabel("Город получения").fill("Моск");
  await expect(summary).toContainText("Выберите город");
  await expect(summary).not.toContainText("Уточнит менеджер");
  await expect(submit).toBeDisabled();
});

test("@desktop @phone СДЭК курьером требует адрес и отправляет тариф до двери", async ({ page }) => {
  await mockApi(page);
  await page.route("**/api/v1/delivery/cdek?action=status", (route) =>
    route.fulfill({ json: { available: true, courierAvailable: true } }));
  await page.route("**/api/v1/delivery/cdek?action=cities&city=*", (route) =>
    route.fulfill({ json: { cities: [{ code: 44, city: "Москва" }] } }));
  await page.route("**/api/v1/address/suggest?*", (route) => {
    const { searchParams } = new URL(route.request().url());
    expect(searchParams.get("city")).toBe("Москва");
    expect(searchParams.get("q")).not.toContain("кв.");
    const suggestions = searchParams.get("q") === "Тверская" ? ["Тверская улица, 3"] : [];
    return route.fulfill({ json: { suggestions } });
  });
  let officeRequests = 0;
  await page.route("**/api/v1/delivery/cdek?action=offices&cityCode=*", (route) => {
    officeRequests++;
    return route.fulfill({ json: { offices: [{ code: "MSK1", name: "ПВЗ", location: { city: "Москва", address: "Тверская, 1" } }] } });
  });
  await page.route("**/api/v1/delivery/cdek", (route) => {
    const { cityCode, mode } = route.request().postDataJSON();
    expect(cityCode).toBe(44);
    const quotes = mode === "courier" ? [
      { tariffCode: 137, tariffName: "Посылка до двери", price: 860, daysMin: 2, daysMax: 3 },
      { tariffCode: 122, tariffName: "Экспресс до двери", price: 1240, daysMin: 1, daysMax: 2 },
    ] : [
      { tariffCode: 136, tariffName: "Посылка до ПВЗ", price: 590, daysMin: 3, daysMax: 5 },
    ];
    return route.fulfill({ json: { quotes } });
  });
  await page.route("**/api/v1/orders", (route) =>
    route.fulfill({ status: 201, json: {
      orderNumber: "COURIER-TEST", paymentStatus: "pending", deliveryFeePending: true,
    } }));
  let paymentAttempts = 0;
  await page.route("**/api/v1/payments/orders/**", (route) => {
    paymentAttempts++;
    return route.fulfill({ status: 409, json: {} });
  });
  await openDeliveryStep(page);
  await page.locator('input[name="delivery"][value="cdek"]').check();
  await page.getByRole("radio", { name: "Курьером до двери" }).check();
  await page.getByLabel("Город получения").fill("Моск");
  await page.getByRole("button", { name: /Москва/ }).click();
  const address = page.getByLabel("Адрес доставки");
  const submit = page.locator(".checkout-navigation button.primary-button");
  const summary = page.locator(".checkout-order-summary");

  await expect(page.getByText("Посылка до двери")).toBeVisible();
  expect(officeRequests).toBe(0);
  await page.locator('input[name="offerAccepted"]').check();
  await page.locator('input[name="consent"]').check();
  await address.fill("   ");
  await expect(submit).toBeDisabled();
  await address.fill("Тверская");
  await page.getByRole("button", { name: "Тверская улица, 3" }).click();
  await page.getByLabel(/Квартира или офис/).fill("7");
  await expect(summary).toContainText(/Доставка\s*860/);
  await expect(page.getByLabel("Пункт выдачи", { exact: true })).toHaveCount(0);

  await page.getByRole("radio", { name: "В пункте выдачи" }).check();
  await page.getByLabel("Пункт выдачи", { exact: true }).click();
  await page.getByRole("button", { name: /Тверская, 1/ }).click();
  await expect(summary).toContainText(/Доставка\s*590/);
  await page.getByRole("radio", { name: "Курьером до двери" }).check();
  await expect(address).toHaveValue("Тверская улица, 3");
  await expect(page.getByLabel(/Квартира или офис/)).toHaveValue("7");
  await page.getByRole("radio", { name: /Экспресс до двери/ }).check();
  await expect(summary).toContainText(/Доставка\s*1.?240/);
  await expect(submit).toBeEnabled();

  const orderRequest = page.waitForRequest((request) =>
    request.method() === "POST" && new URL(request.url()).pathname === "/api/v1/orders");
  await submit.click();
  const payload = (await orderRequest).postDataJSON();
  expect(payload.delivery).toBe("cdek");
  expect(payload.cdek).toEqual({
    mode: "courier", cityCode: 44, cityName: "Москва", courierAddress: "Тверская улица, 3, кв. 7", tariffCode: 122,
  });
  await expect(page.getByText(/Менеджер уточнит стоимость доставки/)).toBeVisible();
  expect(paymentAttempts).toBe(0);
});

test("@desktop растение под заказ оформляется без выбора оплаты", async ({ page }) => {
  await mockApi(page);
  await page.route("**/api/v1/payments/methods?*", (route) =>
    route.fulfill({ json: { methods: [] } }));
  let submittedPayment: string | undefined;
  await page.route("**/api/v1/orders", (route) => {
    submittedPayment = (route.request().postDataJSON() as { paymentMethod?: string }).paymentMethod;
    return route.fulfill({ json: { orderNumber: "PRE-TEST", hasPreorder: true, paymentStatus: "pending" } });
  });
  await setStoredCounts(page, [], { "3": 1 });
  await page.goto("/checkout");
  await page.locator(".checkout-contact-section").getByLabel("Имя").fill("Александр");
  await page.locator(".checkout-contact-section").getByLabel("Телефон").fill("9151234567");
  await page.locator(".checkout-contact-section").getByLabel("Email для чека").fill("client@example.com");
  await page.locator('input[name="delivery"][value="pickup"]').check();
  await expect(page.locator(".checkout-order-summary")).toContainText("Сейчас платить не нужно");
  await expect(page.getByText("Способ оплаты заказа")).toHaveCount(0);
  await page.locator('.checkout-submit-section input[name="offerAccepted"]').check();
  await page.locator('.checkout-submit-section input[name="consent"]').check();
  await page.getByRole("button", { name: "Отправить заказ" }).click();
  await expect(page.getByText("Заказ отправлен менеджеру")).toBeVisible();
  expect(submittedPayment).toBe("");
});

test("@desktop самовывоз сохраняет оплату наличными для растения под заказ", async ({ page }) => {
  await mockApi(page);
  await page.route("**/api/v1/payments/methods?*", (route) => route.fulfill({ json: { methods: [
    { id: "online", title: "Картой на сайте", note: "После оформления" },
    { id: "on_delivery", title: "Наличными при получении", note: "В магазине при самовывозе" },
  ] } }));
  let submittedPayment: string | undefined;
  let paymentAttempts = 0;
  await page.route("**/api/v1/orders", (route) => {
    submittedPayment = route.request().postDataJSON().paymentMethod;
    return route.fulfill({ json: { orderNumber: "PRE-CASH", hasPreorder: true, paymentStatus: "on_delivery" } });
  });
  await page.route("**/api/v1/payments/orders/**", (route) => {
    paymentAttempts++;
    return route.fulfill({ status: 400, json: {} });
  });
  await setStoredCounts(page, [], { "3": 1 });
  await page.goto("/checkout");
  await page.getByLabel("Имя", { exact: true }).fill("Тест");
  await page.getByLabel("Телефон", { exact: true }).fill("9000000000");
  await page.getByLabel("Email для чека", { exact: true }).fill("checkout-test@example.test");
  await page.locator('input[name="delivery"][value="pickup"]').check();
  await page.locator('input[name="paymentMethod"][value="on_delivery"]').check();
  await expect(page.getByText("Растения и доставка оплачиваются на сайте.", { exact: false })).toHaveCount(0);
  await page.locator('input[name="offerAccepted"]').check();
  await page.locator('input[name="consent"]').check();
  await page.getByRole("button", { name: "Отправить заказ" }).click();
  await expect(page.getByText("Заказ отправлен менеджеру")).toBeVisible();
  expect(submittedPayment).toBe("on_delivery");
  expect(paymentAttempts).toBe(0);
});

test("@desktop @phone гостевая оплата передаёт отдельный ключ заказа", async ({page})=>{
 await mockApi(page);
 const token="a".repeat(64);
 await page.route("**/api/v1/payments/methods?*",route=>route.fulfill({json:{methods:[{id:"online",title:"Картой на сайте",note:"После оформления"}]}}));
 await page.route("**/api/v1/orders",route=>route.fulfill({status:201,json:{orderNumber:"0000-101",guestPaymentToken:token,hasPreorder:false,paymentStatus:"pending"}}));
 let suppliedToken="";
 await page.route("**/api/v1/payments/orders/0000-101",route=>{
  suppliedToken=route.request().headers()["x-order-payment-token"] ?? "";
  return route.fulfill({status:409,json:{error:"Test provider unavailable"}});
 });
 await setStoredCounts(page,[],{"1":1});
 await page.goto("/checkout");
 await page.getByLabel("Имя",{exact:true}).fill("Тест");
 await page.getByLabel("Телефон",{exact:true}).fill("9000000000");
 await page.getByLabel("Email для чека",{exact:true}).fill("guest@example.invalid");
 await page.locator('input[name="delivery"][value="pickup"]').check();
 await page.locator('input[name="paymentMethod"][value="online"]').check();
 await page.locator('input[name="offerAccepted"]').check();
 await page.locator('input[name="consent"]').check();
 await page.locator('.checkout-navigation button.primary-button').click();
 await expect.poll(()=>suppliedToken).toBe(token);
 const stored=await page.evaluate(()=>JSON.stringify({...localStorage}));
 expect(stored).not.toContain(token);
});

test("@desktop @phone оферта и согласие подтверждаются независимо", async ({page},testInfo)=>{
 await mockApi(page);
 await setStoredCounts(page,[],{"1":1});
 await page.goto("/checkout");
 const offer=page.locator('input[name="offerAccepted"]');
 const consent=page.locator('input[name="consent"]');
 await expect(offer).not.toBeChecked();
 await expect(consent).not.toBeChecked();
 await consent.check();
 await expect(offer).not.toBeChecked();
 await offer.check();
 await consent.uncheck();
 await expect(offer).toBeChecked();
 await expect(consent).not.toBeChecked();
 await expect(page.locator('.checkout-submit-section a[href="/personal-data-consent"]')).toBeVisible();
 await page.locator('.checkout-submit-section').scrollIntoViewIfNeeded();
 await page.screenshot({path:testInfo.outputPath("separate-consents.png")});
 await page.goto("/personal-data-consent");
 await expect(page.getByRole("heading",{level:1,name:"Согласие на обработку персональных данных"})).toBeVisible();
 await expect(page.getByText("Это согласие не является согласием на рекламную рассылку.",{exact:false})).toBeVisible();
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
});

test("@desktop выбор доставки не означает создание заказа", async ({ page }) => {
  await mockApi(page, undefined, { firstCookieVisit: true });
  await page.addInitScript(() => localStorage.setItem("ficusin-analytics-choice-v1", "yes"));
  const events: string[] = [];
  await page.route("**/api/v1/analytics/events", route => {
    for (const event of route.request().postDataJSON().events) events.push(event.name);
    return route.fulfill({ json: {} });
  });
  await openDeliveryStep(page);
  await page.locator('.checkout-delivery-section input[value="pickup"]').check();
  await expect.poll(() => events).toContain("checkout_step");
  expect(events).not.toContain("add_shipping_info");
  expect(events).not.toContain("add_payment_info");
});
