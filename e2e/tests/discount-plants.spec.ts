import { expect, test } from "@playwright/test";
import { horizontalOverflow, mockApi, owner } from "./helpers";

test("@desktop @phone discount plant keeps its individual price and identity through checkout", async ({ page }) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/auth/me", route => route.fulfill({ json: { user: { ...owner.user, retailDiscountBps: 1000 } } }));
  const plant = { id: 1, cartKey: "discount:1", article: "RET-000001", name: "Аглаонема Вайт Ленс", label: "D12", price: 1000, discountPercent: 30, discountedPrice: 700, image: "/assets/hero-monstera.webp" };
  await page.route("**/api/v1/discount-plants", route => route.fulfill({ json: { items: [plant] } }));
  const regular = { id: "77", sku: "77", name: plant.name, variantLabel: "D12", price: 1000, stock: 5, available: true, image: plant.image };
  const discounted = { ...regular, id: plant.cartKey, sku: plant.cartKey, variantLabel: "D12 · " + plant.article, price: 700, stock: 1 };
  let saved: Record<string, number> = { "77": 1 };
  const writes: Array<Record<string, number>> = [];
  await page.route("**/api/v1/cart", route => {
    if (route.request().method() === "PUT") {
      saved = route.request().postDataJSON().items;
      writes.push(saved);
    }
    return route.fulfill({ json: { items: saved, lines: [regular, discounted].filter(item => saved[item.sku]), missingSkus: [] } });
  });
  let ordered;
  await page.route("**/api/v1/orders", route => {
    ordered = route.request().postDataJSON().items;
    return route.fulfill({ status: 201, json: { orderNumber: "WEB-DISCOUNT" } });
  });
  await page.goto("/discounts");
  const card = page.getByRole("article").filter({hasText: plant.article});
  await expect(card).toContainText("700 ₽");
  await expect(card.locator("del")).toHaveText("1 000 ₽");
  await expect(card.getByRole("link", { name: /Посмотреть в магазине/ })).toHaveAttribute("href", "/contacts");
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
  await card.getByRole("button", { name: "В корзину", exact: true }).click();
  await card.getByRole("link", { name: "Перейти в корзину" }).click();
  expect(writes).toEqual([{ "77": 1, [plant.cartKey]: 1 }]);
  const cart = page.locator(".cart-page-panel");
  const line = cart.locator(".cart-line").filter({hasText: plant.article});
  await expect(line).toContainText("700 ₽");
  await expect(line.getByRole("button", { name: /Увеличить количество/ })).toBeDisabled();
  await cart.getByRole("button", { name: "Оформить заказ" }).click();
  const checkout = page.locator(".checkout-page-panel");
  await checkout.locator('input[name="delivery"][value="pickup"]').check();
  await expect(checkout.locator(".checkout-summary-total strong")).toHaveText("1 600 ₽");
  await checkout.locator('input[name="consent"]').check();
  await checkout.locator('input[name="offerAccepted"]').check();
  await checkout.getByRole("button", { name: /Оформить заказ/ }).click();
  await expect(checkout.getByRole("heading", { name: "Заказ принят" }).last()).toBeVisible();
  expect(ordered).toEqual([{ id: regular.sku, quantity: 1 }, { id: plant.cartKey, quantity: 1, expectedUnitPriceMinor: 70000 }]);
});

test("@desktop discount page distinguishes an empty list from a failed request", async ({page})=>{
 await mockApi(page);await page.route("**/api/v1/discount-plants",route=>route.fulfill({json:{items:[]}}));await page.goto("/discounts");await expect(page.getByRole("heading",{name:"Сейчас таких растений нет"})).toBeVisible();await page.unroute("**/api/v1/discount-plants");await page.route("**/api/v1/discount-plants",route=>route.fulfill({status:503,json:{error:"unavailable"}}));await page.reload();await expect(page.getByRole("alert")).toContainText("Не удалось загрузить растения");
});
