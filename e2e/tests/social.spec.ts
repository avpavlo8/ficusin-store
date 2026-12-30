import { expect, test } from "@playwright/test";
import { horizontalOverflow, mockApi, owner } from "./helpers";

test("@desktop @phone владелец планирует съёмку без работающего бота", async ({
  page,
}) => {
  await mockApi(page, owner);
  await page.route("**/api/v1/admin/dashboard", (r) =>
    r.fulfill({
      json: {
        user: { fullName: "Анна" },
        role: "owner",
        permissions: ["dashboard.read"],
        dashboard: {},
      },
    }),
  );
  const product = {
    sku: "A",
    name: "Антуриум",
    code: "221",
    label: "D12",
    arrival: "2027-01-15",
    stock: 2,
    minor: 125050,
  };
  const writes: Record<string, string>[] = [];
  await page.route("**/api/v1/admin/social", async (route) => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ json: {} });
    }
    await route.fulfill({
      json: {
        service: null,
        products: [product],
        tasks: [],
        plan: writes.map((b) => ({
          ...b,
          publish_at: b.publishAt,
          id: 1,
          revision: 1,
          status: "draft",
          product,
        })),
      },
    });
  });
  await page.goto("/admin?section=social");
  await page.getByRole("button", { name: "Новое задание" }).click();
  await page.getByLabel("Тема", { exact: true }).fill("Съёмка антуриума");
  await page.getByLabel("Публикация, МСК").fill("2027-01-14T12:15");
  await page.getByLabel("С ожидаемой поставкой").check();
  await page.getByLabel("Вариант товара").selectOption("A");
  await page.getByRole("button", { name: "Добавить в текст" }).click();
  await page.getByLabel("Что снять и рассказать").fill("Снять листья");
  expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
  await page.getByRole("button", { name: "Сохранить черновик" }).click();
  await expect(
    page.getByRole("button", { name: "Передать в Telegram" }),
  ).toBeDisabled();
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({
    action: "save",
    sku: "A",
    publishAt: "2027-01-14T12:15:00+03:00",
  });
  expect(writes[0].draft).toContain("https://ficusin.ru/product/221");
  await page.getByRole("button", { name: "Изменить", exact: true }).click();
  await expect(page.getByLabel("Публикация, МСК")).toHaveValue(
    "2027-01-14T12:15",
  );
});
