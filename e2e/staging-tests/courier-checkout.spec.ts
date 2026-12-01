import { expect, test } from "@playwright/test";

test("staging checkout offers CDEK delivery to the door", async ({ page, context, baseURL }, testInfo) => {
  await context.clearCookies({ name: "ficusin_session" });
  const ready = await page.request.get("/api/v1/ready");
  expect(ready.headers()["x-ficusin-environment"]).toBe("staging");

  const availability = await page.request.get("/api/v1/delivery/cdek?action=status");
  expect(await availability.json()).toMatchObject({ available: true, courierAvailable: true });

  const response = await page.request.get("/api/v1/catalog");
  expect(response.ok()).toBeTruthy();
  const { products } = (await response.json()) as { products: { sku: string; stock: number }[] };
  const headers = { Origin: baseURL! };
  let sku = "";
  for (const product of products.filter((item) => item.stock > 0 && item.sku).slice(0, 20)) {
    const quote = await page.request.post("/api/v1/delivery/cdek", {
      headers,
      data: { mode: "courier", cityCode: 44, items: [{ id: product.sku, quantity: 1 }] },
    });
    if (quote.ok() && (await quote.json()).quote?.tariffCode === 137) {
      sku = product.sku;
      break;
    }
  }
  expect(sku, "staging catalog includes an in-stock product with measured packaging").toBeTruthy();

  try {
    const cart = await page.request.put("/api/v1/cart", { headers, data: { items: { [sku]: 1 } } });
    expect(cart.ok()).toBeTruthy();
    await page.goto("/checkout");

    await page.getByLabel("Имя", { exact: true }).fill("Проверка доставки");
    await page.getByLabel("Телефон", { exact: true }).fill("9990000901");
    await page.getByLabel("Email для чека", { exact: true }).fill("preview@example.invalid");
    await page.locator('input[name="delivery"][value="cdek"]').check();
    await page.getByRole("radio", { name: "Курьером до двери" }).check();
    await page.getByLabel("Город получения").fill("Моск");
    await page.getByRole("button", { name: /Москва/ }).click();
    await page.getByLabel("Адрес доставки").fill("Тверская");
    await page.getByRole("button", { name: "Тверская улица, 1", exact: true }).click();

    await expect(page.getByText("Посылка до двери", { exact: true })).toBeVisible();
    await page.getByRole("radio", { name: /Экспресс до двери/ }).check();
    await expect(page.locator(".checkout-order-summary")).toContainText(/Доставка\s*\d/);
    await page.locator(".checkout-delivery-section").screenshot({
      path: testInfo.outputPath("courier-checkout.png"),
    });
  } finally {
    await page.request.put("/api/v1/cart", { headers, data: { items: {} } });
  }
});
