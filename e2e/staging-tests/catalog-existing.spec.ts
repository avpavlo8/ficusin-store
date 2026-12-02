import { expect, test } from "@playwright/test";

type Product = { id: number; name: string; sku: string; status: string };
type Variant = { id: number; label: string; archived: boolean };

test("менеджер открывает опубликованную карточку из каталога и переключает размеры", async ({ page, context }) => {
  const request = context.request;
  const list = await request.get("/api/v1/admin/products");
  expect(list.headers()["x-ficusin-environment"]).toBe("staging");
  expect(list.ok()).toBe(true);
  const { products }: { products: Product[] } = await list.json();
  const published = products.filter(product => product.status === "published" && product.sku);
  // Prefer the two reported cards when they are present in the staging snapshot.
  const selected = ["Мирт на штамбе", "Бонсай Самшит Харланда"]
    .map(name => published.find(product => product.name === name))
    .filter((product): product is Product => Boolean(product));
  if (!selected.length && published.length) selected.push(published[0]);
  expect(selected.length).toBeGreaterThan(0);

  // A transient disabled notice was visible even when the seller API was active.
  await page.addInitScript(() => {
    const observer = new MutationObserver(() => {
      if (document.querySelector(".editor-publication-mode")?.textContent?.includes("отключена")) {
        document.documentElement.dataset.falsePublicationNotice = "true";
      }
    });
    observer.observe(document, { subtree: true, childList: true, characterData: true });
  });
  const exceptions: string[] = [];
  page.on("pageerror", error => exceptions.push(error.message));
  for (const product of selected) {
    const root = `/api/v1/admin/products/${product.id}`;
    // A tab opened before a rollout still reads this single-product API.
    const detail = await request.get(root);
    expect(detail.status()).toBe(200);
    expect((await detail.json()).product.id).toBe(product.id);
    const variants = await request.get(root + "/variants");
    expect(variants.ok()).toBe(true);
    const active = ((await variants.json()).variants as Variant[]).filter(row => !row.archived);
    expect(active.length).toBeGreaterThan(0);

    await page.goto("/admin?section=products");
    await page.getByLabel("Поиск товаров", { exact: true }).fill(product.name);
    await page.getByRole("button", { name: "Изменить " + product.name, exact: true }).click();
    const editor = page.locator(".editor-page");
    await expect(editor.getByRole("heading", { name: product.name, exact: true })).toBeVisible();
    const sizes = editor.locator(".editor-variant-card button[aria-pressed]");
    await expect(sizes).toHaveCount(active.length);
    await editor.getByRole("tab", { name: "Маркетплейсы", exact: true }).click();
    await expect(editor.getByText("Локальная проверка API.", { exact: false })).toBeVisible();
    const flowwowLogo = editor.getByRole("region", { name: "Flowwow", exact: true })
      .locator("h3 img, h2 img");
    await expect(flowwowLogo).toBeVisible();
    await expect.poll(() => flowwowLogo.evaluate((image: HTMLImageElement) => image.naturalWidth))
      .toBeGreaterThan(0);
    for (const button of await sizes.all()) {
      await button.click();
      await expect(button).toHaveAttribute("aria-pressed", "true");
    }
    await expect(page.locator("html")).not.toHaveAttribute("data-false-publication-notice", "true");
    await expect(editor.getByText(/HTTP 405|Cannot read properties|Мои предыдущие черновики|Архив размеров|Отправка на площадки отключена/)).toHaveCount(0);
  }
  expect(exceptions).toEqual([]);
});
