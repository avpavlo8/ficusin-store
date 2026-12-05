import {expect, type BrowserContext, type Page} from "@playwright/test";


export async function verifyFlowwowPrice(page:Page, context:BrowserContext, productId:number, variantId:number, checkSeason:boolean) {
  const request = context.request;
  const root = `/api/v1/admin/products/${productId}`;
  const access = await request.get("/api/v1/admin/flowwow");
  expect(access.ok()).toBe(true);
  expect(await access.json()).toMatchObject({publicationMode:"mock",shopId:"255831"});
  const offer = `STG-PRICE-${variantId}`;
  const remoteId = 8_000_000_000 + variantId;
  const editor = page.locator(".editor-page");
  await editor.getByRole("tab", {name:"Маркетплейсы",exact:true}).click();
  await expect(editor.getByRole("tab", {name:"Маркетплейсы",exact:true})).toHaveAttribute("aria-selected", "true");
  await expect(editor.getByRole("heading", {name:"Цены площадок",exact:true})).toHaveCount(0);
  const article = editor.getByRole("textbox", {name:"Артикул Flowwow",exact:true});
  await expect(article).toHaveValue("");
  await article.fill(offer);
  await expect(editor.getByRole("status", {name:"Карточка Flowwow найдена"})).toBeVisible();
  const committed = page.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === root + "/editor-commit");
  await editor.getByRole("button", {name:"Сохранить",exact:true}).click();
  const link = await committed;
  expect(link.ok(), await link.text()).toBe(true);
  await expect(page.locator(".catalog-action-notice")).toContainText("Сохранено на сайте");
  const remote = async () => {
    const pageSize = 50;
    for (let pageIndex = 0; ; pageIndex++) {
      const result = await request.get(`/api/v1/admin/flowwow/products?page=${pageIndex}`);
      expect(result.ok()).toBe(true);
      const {items,total} = await result.json();
      const found = items.find((row:{offerId:string}) => row.offerId === offer);
      if (found || !items.length || (pageIndex + 1) * pageSize >= total) return found;
    }
  };
  async function checkExchange(phase:string, check:()=>Promise<void>) {
    try {
      await check();
    } catch (error) {
      // Capture only counts, states and dimensions from the test card. Never
      // attach the seller catalog, card content, raw headers or account data.
      const [editorPlan,exchange,card] = await Promise.all([
        request.get(root+"/editor-plan").then(r=>r.json()).catch(()=>null),
        request.get("/api/v1/admin/products/exchange-status").then(r=>r.json()).catch(()=>null),
        remote().catch(()=>null),
      ]);
      const queue = exchange?.products as {productId:number,pending:boolean,errors?:{channel:string}[]}[] | undefined;
      const item = queue?.find(row=>row.productId === productId);
      const publication = editorPlan?.publications?.find((row:{channel:string,variantId:number})=>row.variantId === variantId && row.channel === "flowwow");
      const summary = {phase,productId,variantId,publication:publication?.status ?? null,
        linked:editorPlan?.links?.[String(variantId)]?.flowwow === offer,pending:item?.pending ?? false,
        rejectedChannels:item?.errors?.map(row=>row.channel) ?? [],pendingCatalogProducts:queue?.filter(row=>row.pending).length,
        remotePresent:Boolean(card),sellerPrice:card?.price,boxWidthCm:card?.properties?.postWidth?.val};
      console.error("Staging Flowwow",JSON.stringify(summary));
      throw error;
    }
  }
  await checkExchange("initial-link",()=>expect.poll(async()=> (await (await request.get(root+"/editor-plan")).json()).links[String(variantId)]?.flowwow,{timeout:60_000}).toBe(offer));
  expect(await remote()).toMatchObject({productId:remoteId,subCategoryId:14});
  const reopen = async () => {
    await page.goto(`/admin?section=products&product=${productId}&editor=product`);
    await expect(editor.getByRole("tab", {name:"Товар",exact:true})).toHaveAttribute("aria-selected", "true");
  };
  // The initial save can wake the price check before the link worker commits.
  // Saving the linked card schedules the check against its confirmed identity.
  await reopen();
  const linkedSave = page.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === root + "/editor-commit");
  await editor.getByRole("button", {name:"Сохранить",exact:true}).click();
  const savedLink = await linkedSave;
  expect(savedLink.ok(), await savedLink.text()).toBe(true);
  await checkExchange("initial-seller-price", () => expect.poll(async () => {
    const response = await request.get(root + "/editor-prices");
    expect(response.ok()).toBe(true);
    return (await response.json()).prices;
  }, {timeout:90_000}).toEqual(expect.arrayContaining([
    expect.objectContaining({variantId,channel:"flowwow",priceMinor:179000,status:"synced"}),
  ])));
  expect(Number((await remote())?.price)).toBe(1790);
  await reopen();
  await editor.getByLabel("Цена на сайте, ₽ *",{exact:true}).fill("1000.01");
  await expect(editor.getByLabel("Цена Flowwow, ₽",{exact:true})).toHaveValue("1201");
  const save=editor.getByRole("button",{name:"Сохранить",exact:true});
  const [preview] = await Promise.all([
    page.waitForResponse(response => new URL(response.url()).pathname === root + "/editor-price-preview" && response.request().method() === "POST"),
    save.click(),
  ]);
  expect(preview.ok(), await preview.text()).toBe(true);
  expect((await preview.json()).prices).toEqual(expect.arrayContaining([
    expect.objectContaining({variantId,channel:"flowwow",previousMinor:179000,nextMinor:120100}),
  ]));
  await expect(page.locator(".catalog-action-notice")).toContainText("Сохранено на сайте");
  const site=await (await request.get(root+"/variants")).json();
  expect(Math.round(site.variants.find((row:{id:number})=>row.id===variantId).price*100)).toBe(100001);
  await checkExchange("seller-price",()=>expect.poll(async()=>Number((await remote())?.price),{timeout:90_000}).toBe(1201));
  if (!checkSeason) return;

  // The runner is serial. Exercise this global setting once, on isolated
  // staging only, and restore it even if publication or readback fails.
  const key = "cdek.packaging_season";
  const settings = await request.get("/api/v1/admin/catalog-editor/settings");
  expect(settings.ok()).toBe(true);
  const original = (await settings.json()).values[key];
  expect(["winter","summer"]).toContain(original);
  const next = original === "winter" ? "summer" : "winter";
  const changeSeason = async (season:string) => {
    const response = await request.put("/api/v1/admin/settings",{
      headers:{Origin:new URL(page.url()).origin},data:{values:{[key]:season}},
    });
    expect(response.ok(),await response.text()).toBe(true);
  };
  const expectedBox = (season:string) => {
    const side = season === "winter" ? 20 : 15;
    return {postLength:{val:40,measure:3},postWidth:{val:side,measure:3},postHeight:{val:side,measure:3},postWeight:{val:1250,measure:2}};
  };
  const before = await remote();
  const stableFields = {productId:remoteId,offerId:offer,price:before.price,discount:before.discount,images:before.images,name:before.name,description:before.description};
  try {
    await changeSeason(next);
    await checkExchange("season-"+next,()=>expect.poll(remote,{timeout:120_000}).toMatchObject({...stableFields,properties:expectedBox(next)}));
  } finally {
    await changeSeason(original);
  }
  await checkExchange("restore-"+original,()=>expect.poll(remote,{timeout:120_000}).toMatchObject({...stableFields,properties:expectedBox(original)}));
}
