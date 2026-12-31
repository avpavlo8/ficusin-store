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

test("@desktop @phone пробное согласование не затрагивает очередь и расписание бота", async ({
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
  const writes: string[] = [];
  const plan = ["Telegram", "VK", "MAX"].map((platform, id) => ({
    platform,
    id: id + 1,
    title: "Съёмка " + platform,
    draft: "Покажем новые листья",
    brief: "Снять листья",
    revision: 1,
    sku: "",
    status: "draft",
    publish_at: "2030-01-01T10:01:00+03:00",
  }));
  await page.route("**/api/v1/admin/social", (r) => {
    if (r.request().method() !== "GET") writes.push(r.request().method());
    return r.fulfill({
      json: {
        products: [],
        tasks: [],
        service: {
          online: true,
          seen: "2030-01-01T07:00:00Z",
          channels: { telegram: true, vk: true, max: true },
        },
        plan,
      },
    });
  });
  await page.clock.install({ time: new Date("2030-01-01T07:00:00Z") });
  await page.goto("/admin?section=social");
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true });
  const preview = button("Проверить без отправки");
  await expect(preview).toHaveCount(3);
  const outgoing: string[] = [];
  page.on("request", (r) => {
    if (r.method() !== "GET") outgoing.push(r.method());
  });
  for (const [index, entry] of plan.entries()) {
    await preview.nth(index).click();
    const region = page.getByRole("region", { name: "Пробное согласование" });
    await expect(region).toContainText("Фикусин · " + entry.platform);
    await expect(region).toContainText(entry.draft);
    if (index === 0) {
      await region.getByLabel("Фото или видео для проверки").setInputFiles({
        name: "test.svg",
        mimeType: "image/svg+xml",
        buffer: Buffer.from("<svg/>"),
      });
      await expect(region.getByRole("alert")).toContainText("JPEG");
      await expect(region.getByRole("img")).toHaveCount(0);
      await expect(button("Одобрить для проверки")).toBeDisabled();
      await region.getByLabel("Фото или видео для проверки").setInputFiles({
        name: "test.png",
        mimeType: "image/png",
        buffer: Buffer.from(
          "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
          "base64",
        ),
      });
      await expect(region.getByRole("img")).toHaveJSProperty("naturalWidth", 1);
    }
    if (index === 1) {
      await region
        .getByLabel("Фото или видео для проверки")
        .setInputFiles("fixtures/chat-video.mp4");
      await expect(region.locator("video")).toHaveAttribute("src", /^blob:/);
    }
    await expect(button("Передать в Telegram").first()).toBeDisabled();
    await button("Одобрить для проверки").click();
    await expect(
      region.getByLabel("Фото или видео для проверки"),
    ).toBeDisabled();
    await expect(region.getByRole("status")).toContainText("Отправки не будет");
    expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
    if (index < 2) {
      await button("Снять с расписания").click();
      await button("Закрыть проверку").click();
    }
  }
  await page.clock.fastForward(70000);
  await expect(
    page.getByText("Время наступило. Ничего не отправлено."),
  ).toBeVisible();
  await button("Вернуть на доработку").click();
  await expect(page.getByLabel("Тема", { exact: true })).toHaveValue(
    "Съёмка MAX",
  );
  await button("Закрыть").click();
  await preview.first().click();
  await expect(button("Одобрить для проверки")).toBeDisabled();
  expect(writes).toEqual([]);
  expect(outgoing).toEqual([]);
});
