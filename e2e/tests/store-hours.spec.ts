import { expect, test } from "@playwright/test";
import { mockApi } from "./helpers";

test("@desktop @phone holiday shop hours appear on public information pages and expire", async ({ page }) => {
  await mockApi(page);
  const routes = ["/contacts", "/requisites", "/delivery-and-returns"];
  await page.clock.setFixedTime(new Date("2026-12-30T12:00:00Z"));
  for (const route of routes) {
    await page.goto(route);
    const information = page.locator("main.legal-page");
    await expect(information).toContainText("31 декабря 2026: 08:00–16:00");
    await expect(information).toContainText("1–3 января 2027: выходные");
    await expect(information).toContainText("С 4 января: ежедневно, 08:00–20:00");
  }
  await page.clock.setFixedTime(new Date("2027-01-03T21:00:00Z"));
  for (const route of routes) {
    await page.goto(route);
    const information = page.locator("main.legal-page");
    await expect(information).toContainText("Ежедневно, 08:00–20:00");
    await expect(information).not.toContainText("1–3 января 2027");
  }
});
