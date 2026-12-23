import { expect, test } from "@playwright/test";
import { mockApi } from "./helpers";

test("@desktop @phone analytics requires opt-in and stops on withdrawal", async ({page}) => {
  await mockApi(page, undefined, {firstCookieVisit: true});
  const requests: string[] = [];
  page.on("request", r => {
    if (/\/analytics[./]|mc\.yandex/.test(r.url())) requests.push(r.url());
  });
  await page.goto("/privacy");
  const banner = page.getByRole("complementary", {name: "Настройки cookies"});
  const settings = page.getByRole("link", {name: "Настройки cookies"});
  await banner.getByText("Отказаться").click();
  await page.reload();
  await expect(settings).toBeVisible();
  await expect(banner).toHaveCount(0);
  expect(requests).toEqual([]);
  await settings.click();
  await banner.getByText("Принять").click();
  await expect.poll(() => requests.some(url => url.endsWith("/analytics/events"))).toBe(true);
  await page.reload();
  await expect(banner).toHaveCount(0);
  await settings.click();
  await Promise.all([page.waitForEvent("load"), banner.getByText("Отказаться").click()]);
  requests.length = 0;
  await page.reload();
  await expect(settings).toBeVisible();
  await expect(banner).toHaveCount(0);
  expect(requests).toEqual([]);
  expect(await page.evaluate(() => localStorage.getItem("ficusin-analytics-visitor"))).toBeNull();
});
