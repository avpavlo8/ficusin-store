import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { expect, test, type Page } from '@playwright/test';
import { mockApi, owner } from './helpers';

// Vite preview does not emit the Go server's CSP. Exercise the deployed policy,
// otherwise a blocked blob preview looks healthy in every layout test.
const security = readFileSync(resolve(__dirname, '../../backend/internal/httpapi/security.go'), 'utf8');
const declaration = security.match(/const contentSecurityPolicy = ([\s\S]*?)\n\n/);
if (!declaration) throw new Error('Go Content-Security-Policy declaration not found');
const policy = [...declaration[1].matchAll(/"([^"]*)"/g)].map(match => match[1]).join('');
const webp = readFileSync(resolve(__dirname, '../../public/assets/hero-monstera.webp'));

async function fixture(page: Page) {
  await mockApi(page, owner);
  await page.route('**/*', async route => {
    if (route.request().resourceType() !== 'document') return route.fallback();
    const response = await route.fetch();
    return route.fulfill({ response, headers: { ...response.headers(), 'content-security-policy': policy } });
  });
  await page.addInitScript(() => {
    const violations: string[] = [];
    (window as unknown as { mediaPolicyViolations: string[] }).mediaPolicyViolations = violations;
    document.addEventListener('securitypolicyviolation', event => {
      if (event.effectiveDirective === 'img-src' || event.effectiveDirective === 'media-src') violations.push(event.effectiveDirective);
    });
  });
  let writes = 0;
  await page.route('**/api/v1/admin/**', route => {
    const request = route.request(), path = new URL(request.url()).pathname;
    if (!['GET', 'HEAD'].includes(request.method())) writes++;
    const json = path.endsWith('/dashboard')
      ? { user: { fullName: 'Проверка' }, role: 'owner', permissions: ['products.read', 'products.edit', 'products.manage'], dashboard: { products: 0, variants: 0, orders: 0, customers: 0, wholesalePending: 0, recentOrders: [] } }
      : path.endsWith('/products') ? { products: [] }
      : path.endsWith('/categories') ? { categories: [{ id: 1, name: 'Растения', slug: 'plants', sortOrder: 1, parentId: null, childrenCount: 0, productsCount: 0 }] }
      : path.endsWith('/collection-definitions') ? { collections: [] }
      : path.endsWith('/settings') ? { values: { 'cdek.packaging_season': 'summer' } }
      : path.endsWith('/references') ? { categories: [], folders: [] }
      : { attributes: [] };
    return route.fulfill({ json });
  });
  await page.goto('/admin?section=products&create=1');
  await expect(page.locator('.editor-page')).toBeVisible();
  return { writes: () => writes };
}

test('@desktop @phone uploaded WebP previews survive draft reload and cover changes under the Go CSP', async ({ page }, info) => {
  const f = await fixture(page);
  const gallery = page.getByRole('complementary', { name: 'Фото и видео товара' });
  const upload = gallery.locator('input[type="file"]');
  await upload.setInputFiles({ name: '4 (1).webp', mimeType: 'image/webp', buffer: webp });
  await expect(upload).toBeEnabled();
  const cover = gallery.locator('.editor-gallery-cover img');
  await gallery.getByRole('button', { name: /^Фото 1: 4 \(1\)/ }).press('Enter');
  await expect(cover).toHaveAttribute('alt', '4 (1).webp');
  await expect.poll(() => cover.evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth > 0)).toBe(true);
  await upload.setInputFiles({ name: 'Ещё одно.webp', mimeType: 'image/webp', buffer: webp });
  await upload.setInputFiles({ name: 'Фото варианта.webp', mimeType: 'image/webp', buffer: webp });
  const images = gallery.locator('.editor-gallery-cover img, .editor-photo-thumb img');
  await expect(images).toHaveCount(3);
  const assertDecoded = async () => {
    await expect.poll(() => images.evaluateAll(nodes => nodes.every(node => (node as HTMLImageElement).complete && (node as HTMLImageElement).naturalWidth > 0))).toBe(true);
    expect(await page.evaluate(() => (window as unknown as { mediaPolicyViolations: string[] }).mediaPolicyViolations)).toEqual([]);
  };
  await assertDecoded();
  const second = gallery.getByRole('button', { name: /^Фото 1: Ещё одно/ });
  await second.press('Enter');
  await expect(cover).toHaveAttribute('alt', 'Ещё одно.webp');
  await expect(gallery.getByRole('button', { name: /^Фото 1: Фото варианта/ })).toBeVisible();
  await assertDecoded();
  await page.reload();
  await expect(images).toHaveCount(2);
  await expect(cover).toHaveAttribute('alt', 'Ещё одно.webp');
  await expect(gallery.getByRole('button', { name: /^Фото 1: Фото варианта/ })).toBeVisible();
  await assertDecoded();
  await gallery.screenshot({ path: info.outputPath('restored-webp-gallery.png') });
  await page.getByRole('button', { name: 'Закрыть редактор', exact: true }).click();
  await page.getByRole('button', { name: 'Добавить товар', exact: true }).click();
  await expect(images).toHaveCount(2);
  await assertDecoded();
  expect(f.writes()).toBe(0);
});

test('@desktop @phone an unreadable image shows an explanation without discarding its draft', async ({ page }) => {
  const f = await fixture(page);
  const gallery = page.getByRole('complementary', { name: 'Фото и видео товара' });
  await gallery.locator('input[type="file"]').setInputFiles({ name: 'Повреждённое.webp', mimeType: 'image/webp', buffer: Buffer.from('not an image') });
  const tile = gallery.locator('.editor-photo-thumb');
  await expect(tile.getByRole('img', { name: 'Повреждённое.webp', exact: true })).toContainText('Не удалось открыть файл');
  await expect(tile.locator('img')).toHaveCount(0);
  await page.reload();
  await expect(tile.getByRole('img', { name: 'Повреждённое.webp', exact: true })).toContainText('Не удалось открыть файл');
  await expect(tile.locator('img')).toHaveCount(0);
  const saved = await page.evaluate(() => JSON.parse(localStorage.getItem('ficusin:product-creation-draft:v1')!));
  const variant = saved.variants.find((row: {id: string}) => row.id === saved.selectedVariantId);
  expect(variant.photoOrder).toHaveLength(1);
  const localPhoto = variant.photoOrder[0].url;
  expect(localPhoto).toMatch(/^draft-photo:[^/]+\//);
  expect(decodeURIComponent(localPhoto.split('/')[1])).toBe('Повреждённое.webp');
  const bytes = await page.evaluate(async (id) => {
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const open = indexedDB.open('ficusin-product-drafts', 1);
      open.onsuccess = () => resolve(open.result);
      open.onerror = () => reject(open.error);
    });
    try {
      const file = await new Promise<{bytes: ArrayBuffer}>((resolve, reject) => {
        const get = db.transaction('media').objectStore('media').get(id);
        get.onsuccess = () => resolve(get.result);
        get.onerror = () => reject(get.error);
      });
      return new TextDecoder().decode(file.bytes);
    } finally { db.close(); }
  }, localPhoto.slice('draft-photo:'.length).split('/')[0]);
  expect(bytes).toBe('not an image');
  expect(f.writes()).toBe(0);
});
