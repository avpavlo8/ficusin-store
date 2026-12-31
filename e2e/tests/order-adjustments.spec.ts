import { expect, test } from "@playwright/test";
import { mockApi, owner } from "./helpers";

test("@desktop самовывоз с наличными не предлагает оплату картой", async ({ page }) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/account/orders/0001-cash", (route) => route.fulfill({ json: {
    order: {
      orderNumber: "0001-cash", deliveryMethod: "pickup", address: "Магазин", comment: "",
      customerName: "Александр", phone: "+79990000000", email: "test@example.com",
      status: "confirmed", paymentStatus: "on_delivery", paymentMethod: "on_delivery",
      deliveryFee: 0, hasPreorder: false, deliveryFeePending: false,
      subtotal: 1490, total: 1490, paidAmount: 0, refundedAmount: 0,
      amountDue: 1490, paymentReady: true, createdAt: "2026-10-21T12:00:00Z",
      items: [{ productName: "Аглаонема", unitPrice: 1490, quantity: 1 }], shipmentOffers: [],
    },
  } }));
  await page.goto("/account/orders/0001-cash");
  await expect(page.getByText("Наличными при получении", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: /Оплатить/ })).toHaveCount(0);
});

test("@desktop кабинет показывает возврат и оплачивает только остаток", async ({ page }) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/account/orders/0001-7", (route) => route.fulfill({
    json: {
      order: {
        orderNumber: "0001-7",
        deliveryPayee: "shop",
        deliveryMethod: "cdek",
        address: "Рязань, пункт СДЭК",
        comment: "",
        customerName: "Александр",
        phone: "+79990000000",
        email: "test@example.com",
        status: "confirmed",
        paymentStatus: "partially_paid",
        paymentMethod: "online",
        deliveryFee: 500,
        deliveryFeePending: false,
        repackRequested: false,
        hasPreorder: false,
        subtotal: 2500,
        total: 3000,
        paidAmount: 2000,
        refundedAmount: 500,
        amountDue: 1500,
        paymentReady: true,
        createdAt: "2026-08-20T12:00:00Z",
        items: [
          { productName: "Апельсин", unitPrice: 1000, quantity: 1 },
          { productName: "Ананас", unitPrice: 1500, quantity: 1 },
        ],
      },
    },
  }));

  await page.goto("/account/orders/0001-7");

  await expect(page.getByText("Оплачено", { exact: true })).toBeVisible();
  await expect(page.getByText("Возвращено", { exact: true })).toBeVisible();
  await expect(page.getByText("К доплате", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: /Оплатить заказ 1.?500/ })).toBeVisible();
});

test("@desktop кабинет не предлагает оплату до расчёта доставки", async ({ page }) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/account/orders/0001-8", (route) => route.fulfill({
    json: {
      order: {
        orderNumber: "0001-8",
        deliveryPayee: "shop",
        deliveryMethod: "cdek",
        address: "Адрес требует проверки",
        comment: "",
        customerName: "Александр",
        phone: "+79990000000",
        email: "test@example.com",
        status: "new",
        paymentStatus: "pending",
        paymentMethod: "online",
        deliveryFee: 0,
        deliveryFeePending: true,
        repackRequested: false,
        hasPreorder: false,
        subtotal: 2500,
        total: 2500,
        paidAmount: 0,
        refundedAmount: 0,
        amountDue: 2500,
        paymentReady: true,
        createdAt: "2026-08-20T12:00:00Z",
        items: [{ productName: "Апельсин", unitPrice: 2500, quantity: 1 }],
      },
    },
  }));

  await page.goto("/account/orders/0001-8");

  await expect(page.getByText(/Менеджер уточнит стоимость доставки/)).toBeVisible();
  await expect(page.getByRole("button", { name: /Оплатить/ })).toHaveCount(0);
});

test("@desktop отменённый предзаказ не обещает будущую оплату", async ({ page }) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/account/orders/0001-34", (route) => route.fulfill({ json: {
    order: {
      orderNumber: "0001-34", deliveryMethod: "pickup", address: "", comment: "",
      customerName: "Александр", phone: "+79990000000", email: "test@example.com",
      status: "cancelled", paymentStatus: "pending", paymentMethod: "online",
      deliveryFee: 0, hasPreorder: true, deliveryFeePending: false,
      subtotal: 3890.7, total: 3890.7, paidAmount: 0, refundedAmount: 0,
      amountDue: 3890.7, paymentReady: false, createdAt: "2026-10-11T07:39:01Z",
      items: [{ productName: "Аглаонема", unitPrice: 3890.7, quantity: 1 }],
      shipmentOffers: [],
    },
  } }));
  await page.goto("/account/orders/0001-34");

  await expect(page.getByText("Заказ отменён. Если растения ещё нужны, оформите новый заказ по актуальным цене и наличию.")).toBeVisible();
  await expect(page.getByText("Сумма отменённого заказа")).toBeVisible();
  await expect(page.locator(".order-detail-summary")).toContainText("3 890,70 ₽");
  await expect(page.getByText("К доплате")).toHaveCount(0);
  await expect(page.getByText(/Оплата откроется после подтверждения/)).toHaveCount(0);
  await expect(page.getByText(/после его решения здесь появится кнопка оплаты/)).toHaveCount(0);
});

test("@desktop открытая карточка сама показывает оплату после подтверждения менеджером", async ({ page }) => {
  await mockApi(page, owner);
  let confirmed = false;
  await page.route("**/api/v1/account/orders/0001-9", (route) => route.fulfill({
    json: {
      order: {
        orderNumber: "0001-9",
        deliveryPayee: "shop",
        deliveryMethod: "cdek",
        address: "Москва, пункт СДЭК",
        comment: "",
        customerName: "Александр",
        phone: "+79990000000",
        email: "test@example.com",
        status: confirmed ? "confirmed" : "new",
        paymentStatus: "pending",
        paymentMethod: "online",
        deliveryFee: confirmed ? 1000 : 0,
        deliveryFeePending: !confirmed,
        repackRequested: false,
        hasPreorder: false,
        subtotal: 2970,
        total: confirmed ? 3970 : 2970,
        paidAmount: 0,
        refundedAmount: 0,
        amountDue: confirmed ? 3970 : 2970,
        paymentReady: confirmed,
        createdAt: "2026-08-20T12:00:00Z",
        items: [{ productName: "Аглаонема", unitPrice: 2970, quantity: 1 }],
      },
    },
  }));

  await page.goto("/account/orders/0001-9");
  await expect(page.getByText(/Менеджер уточнит стоимость доставки/)).toBeVisible();
  await expect(page.getByRole("button", { name: /Оплатить/ })).toHaveCount(0);

  // Имитируем сохранение заказа менеджером, пока клиент не закрывал вкладку.
  // Сначала ждём, пока React установит listener focus, чтобы тест проверял
  // поведение продукта, а не гонку между commit и useEffect.
  confirmed = true;
  await page.waitForTimeout(100);
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));

  await expect(page.getByRole("button", { name: /Оплатить заказ 3.?970/ })).toBeVisible({ timeout: 5_000 });
  await expect(page.locator(".order-detail-summary")).toContainText(/Доставка\s*1.?000/);
});

test("@desktop оплаченный заказ продолжает обновлять этап получения", async ({ page }) => {
  await mockApi(page, owner);
  let status = "confirmed";
  await page.route("**/api/v1/account/orders/0001-tracking", (route) => route.fulfill({ json: {
    order: {
      orderNumber: "0001-tracking", deliveryMethod: "pickup", address: "Магазин", comment: "",
      customerName: "Александр", phone: "+79990000000", email: "test@example.com",
      status, paymentStatus: "paid", paymentMethod: "online",
      deliveryFee: 0, hasPreorder: false, deliveryFeePending: false,
      subtotal: 1490, total: 1490, paidAmount: 1490, refundedAmount: 0,
      amountDue: 0, paymentReady: true, createdAt: "2026-10-21T12:00:00Z",
      items: [{ productName: "Аглаонема", unitPrice: 1490, quantity: 1 }], shipmentOffers: [],
    },
  } }));
  await page.goto("/account/orders/0001-tracking");
  await expect(page.getByRole("heading", { name: "Подтверждён", exact: true })).toBeVisible();
  await page.waitForTimeout(100);
  status = "ready";
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("heading", { name: "Готов к выдаче", exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: /Оплатить/ })).toHaveCount(0);
});

test("@desktop @phone ожидание поступления блокирует оплату до звонка", async ({ page }) => {
  await mockApi(page, owner);
  let status = "waiting_stock";
  await page.route("**/api/v1/account/orders/0001-wait", (route) => route.fulfill({ json: {
    order: {
      orderNumber: "0001-wait", deliveryMethod: "cdek", address: "Пункт СДЭК", comment: "",
      customerName: "Покупатель", phone: "+79990000000", email: "test@example.com",
      status, paymentStatus: "pending", paymentMethod: "online",
      deliveryFee: 200, hasPreorder: false, deliveryFeePending: false,
      subtotal: 1490, total: 1690, paidAmount: 0, refundedAmount: 0,
      amountDue: 1690, paymentReady: true, createdAt: "2026-10-21T12:00:00Z",
      items: [{ productName: "Бонсай", unitPrice: 1490, quantity: 1 }], shipmentOffers: [],
    },
  } }));
  await page.goto("/account/orders/0001-wait");
  await expect(page.getByRole("heading", { name: "В ожидании поступления" })).toBeVisible();
  await expect(page.getByText(/мы позвоним вам/)).toBeVisible();
  await expect(page.getByRole("button", { name: /Оплатить/ })).toHaveCount(0);
  status = "confirmed";
  await page.reload();
  await expect(page.getByRole("button", { name: /Оплатить/ })).toBeVisible();
});
