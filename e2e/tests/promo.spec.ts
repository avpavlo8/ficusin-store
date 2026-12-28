import { expect, test } from "@playwright/test";
import { horizontalOverflow, mockApi, owner } from "./helpers";

test("@desktop @phone промокод меняет итог и передаётся при оформлении", async ({
  page,
}) => {
  await mockApi(page);
  await page.route("**/api/v1/promo-codes/check", (r) =>
    r.fulfill(
      r.request().postDataJSON().code === "04217"
        ? { json: { percent: 10 } }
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
  const field = panel.locator("#promo-code");
  await expect(field).toHaveAttribute("inputmode", "numeric");
  await field.fill("ABCD");
  await expect(field).toHaveValue("");
  await field.fill("1234");
  await expect(
    panel.getByRole("button", { name: "Применить", exact: true }),
  ).toBeDisabled();
  await field.fill("99999");
  await field.press("Enter");
  await expect(panel.getByText(/Неверный код/)).toBeVisible();
  const submit = panel.getByRole("button", { name: /Оформить заказ/ });
  await expect(submit).toBeDisabled();
  await field.fill("04217");
  await panel.getByRole("button", { name: "Применить", exact: true }).click();
  await expect(panel.locator(".checkout-summary-total")).toContainText(
    /1\s?341/,
  );
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
  await panel.locator(".checkout-promo").getByText("Убрать").click();
  await expect(panel.locator(".checkout-summary-total")).toContainText(
    /1\s?490/,
  );
  await field.fill("04217");
  await field.press("Enter");
  const order = page.waitForRequest("**/api/v1/orders");
  await submit.click();
  expect((await order).postDataJSON().promoCode).toBe("04217");
});

test("@desktop @phone менеджер выпускает промокод", async ({ page }) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/admin/dashboard", (r) =>
    r.fulfill({
      json: {
        user: { fullName: "Анна" },
        role: "manager",
        permissions: ["orders.read"],
        dashboard: {},
      },
    }),
  );
  const code = "04217";
  let issued = false;
  await page.route("**/api/v1/admin/promo-codes", (r) => {
    if (r.request().method() === "POST") {
      issued = true;
      expect(r.request().postDataJSON()).toEqual({ percent: 10, count: 1 });
      return r.fulfill({ json: { codes: [code] } });
    }
    return r.fulfill({
      json: {
        codes: issued
          ? [
              {
                code,
                percent: 10,
                issuer: "Анна",
                createdAt: new Date().toISOString(),
              },
            ]
          : [],
      },
    });
  });
  await page.goto("/admin?section=promos");
  await page.getByLabel("Скидка, %").fill("10");
  await page.getByRole("button", { name: "Выпустить", exact: true }).click();
  await expect(page.getByText(code, { exact: false })).toBeVisible();
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
});
