import {test,expect,type Page} from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import {mockApi,owner,horizontalOverflow} from './helpers';
import type {MarketplaceReturn,ReturnIntake} from '../../frontend/src/adminTypes';

async function setup(page:Page, saleStatus?: MarketplaceReturn["saleStatus"]) {
 await mockApi(page,owner);
 await page.route('**/api/v1/admin/dashboard',route=>route.fulfill({json:{user:{fullName:'Александр'},role:'owner',permissions:['dashboard.read','orders.read','returns.read','returns.edit','returns.delete','returns.receipt.create'],dashboard:{products:2,variants:2,orders:0,customers:1,wholesalePending:0,lastSync:null,recentOrders:[]}}}));
 const item=(id:number,condition:MarketplaceReturn['condition'],receipt=false):MarketplaceReturn=>({id,article:`RET-${String(id).padStart(6,'0')}`,intakeId:'11111111-1111-4111-8111-111111111111',label:'D12',price:1000,discountPercent:condition==='restoring'?10:0,discountedPrice:condition==='restoring'?900:1000,publicComment:'',channel:'wb',sourceReturnId:'test',sourceShipmentId:'',sourceUnitIndex:id,variantId:101,productName:`Фикус ${id}`,sku:'FIC-D12',returnedAt:'2026-10-14',condition,comment:'',unitCost:500,costOutcome:'unknown',financialStatus:'incomplete',receiptStatus:receipt?'draft_created':'none',receiptExternalUrl:receipt?'https://ret.saby.ru/test':undefined,photoIds:[],history:[]});
 let items=[item(1,'inspection'),item(2,'ready'),item(3,'ready',true),item(4,'restoring')];
 if (saleStatus) items[3] = { ...items[3], saleStatus, orderNumber: 'WEB-904' };
 let archived:MarketplaceReturn[]=[];
 let fail=false,delay=0,loseResponse=false,receiptCalls=0,receiptFail=false;
 const doc:ReturnIntake={id:'11111111-1111-4111-8111-111111111111',documentNumber:7,createdAt:'2026-10-14T12:00:00Z',revision:1,status:'saved',receiptStatus:'none',data:{channel:'wb',channelComment:'',rows:[{key:'r',variantId:101,name:'Фикус 4',sku:'FIC-D12',search:'Фикус 4 · D12',quantity:1,condition:'restoring',comment:'',discountPercent:10}]},items:[items[3]]};
 await page.route('**/api/v1/admin/returns',async route=>{if(route.request().method()==='DELETE'){const input=route.request().postDataJSON();const removed=items.filter(i=>input.all||input.ids?.includes(i.id)||input.documentId===i.intakeId);archived.push(...removed);items=items.filter(i=>!removed.includes(i));return route.fulfill({json:{ok:true}});}return route.fulfill({json:{items:items.filter(i => !i.saleStatus)}});});
 await page.route('**/api/v1/admin/returns?status=*',route=>route.fulfill({json:{items:items.filter(i=>i.saleStatus===new URL(route.request().url()).searchParams.get('status'))}}));
 await page.route('**/api/v1/admin/returns/documents',route=>route.fulfill({json:{items:[{...doc,items:items.filter(i=>i.intakeId===doc.id)}]}}));
 await page.route('**/api/v1/admin/returns/archive',route=>route.fulfill({json:{items:archived,documents:[]}}));
 await page.route('**/api/v1/admin/returns/restore',route=>{const input=route.request().postDataJSON();const restored=archived.filter(i=>input.ids?.includes(i.id));items.push(...restored);archived=archived.filter(i=>!restored.includes(i));return route.fulfill({json:{ok:true}});});
 await page.route('**/api/v1/admin/returns/products',route=>route.fulfill({json:{items:[{variantId:101,name:'Фикус 4',label:'D12',sku:'FIC-D12',price:1000}]}}));
 await page.route('**/api/v1/admin/returns/intake-draft',route=>route.fulfill({json:{intake:null}}));
 await page.route('**/api/v1/admin/returns/intakes/*',route=>route.fulfill({json:{intake:{...doc,items:items.filter(i=>i.id===4)}}}));
 await page.route(/\/api\/v1\/admin\/returns\/\d+$/,async route=>{const id=Number(new URL(route.request().url()).pathname.split('/').at(-1));let current=items.find(i=>i.id===id)!;if(route.request().method()==='PATCH'){if(fail)return route.fulfill({status:503,json:{error:'Нет связи. Изменения не сохранены.'}});if(delay)await new Promise(resolve=>setTimeout(resolve,delay));current={...current,...route.request().postDataJSON()};current.discountedPrice=Math.round(current.price!*100*(100-current.discountPercent!)/100)/100;items=items.map(i=>i.id===id?current:i);if(loseResponse){loseResponse=false;return route.fulfill({status:502,json:{error:'Ответ сохранения потерян'}});}}return route.fulfill({json:{item:current}});});
 await page.route('**/api/v1/admin/returns/receipt-batch',route=>{receiptCalls++;if(receiptFail)return route.fulfill({status:400,json:{error:"Нет связи растения с СБИС"}});return route.fulfill({json:{items}});});
 await page.goto('/admin?section=returns');await expect(page.getByRole('heading',{name:'Возвраты',exact:true})).toBeVisible();
 await expect(page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Документы/})).toHaveAttribute('aria-current','page');
 await page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Растения/}).click();
 const open=async(id=4)=>{await page.locator('.return-unit').filter({hasText:`RET-${String(id).padStart(6,'0')}`}).getByRole('button').click();return page.getByRole('complementary',{name:`Экземпляр RET-${String(id).padStart(6,'0')}`});};
 const back=async()=>{if((page.viewportSize()?.width||0)<=900)await page.getByRole('button',{name:'К списку растений',exact:false}).click();};
 return {open,back,get:(id=4)=>items.find(i=>i.id===id),fail:(value:boolean)=>{fail=value;},delay:(value:number)=>{delay=value;},loseResponse:()=>{loseResponse=true;},receiptCalls:()=>receiptCalls,receiptFail:(value:boolean)=>{receiptFail=value;}};
}

test('@desktop @phone assessment survives immediate tab navigation and uses one price',async({page})=>{const state=await setup(page);const detail=await state.open();await detail.getByRole('textbox',{name:'Скидка экземпляра'}).fill('30');await detail.getByRole('textbox',{name:'Комментарий осмотра'}).fill('Новый осмотр ');await state.back();await page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Документы/}).click();await expect(page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Документы/})).toHaveAttribute('aria-current','page');expect(state.get()?.discountPercent).toBe(30);expect(state.get()?.comment).toBe('Новый осмотр');await page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Растения/}).click();await state.open();await expect(detail.locator('.return-price strong')).toHaveText('700 ₽');await expect(detail.getByRole('textbox',{name:'Скидка экземпляра'})).toHaveValue('30');});
test('@desktop @phone failure keeps the card open and retries without discarding edits',async({page})=>{const state=await setup(page);state.fail(true);const detail=await state.open();await detail.getByRole('textbox',{name:'Комментарий осмотра'}).fill('Не потерять');await expect(detail.getByRole('alert')).toContainText('Нет связи');if((page.viewportSize()?.width||0)<=900)await detail.getByRole('button',{name:'К списку растений',exact:false}).click();else await page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Документы/}).click();await expect(detail.getByRole('textbox',{name:'Комментарий осмотра'})).toHaveValue('Не потерять');state.fail(false);await detail.getByRole('button',{name:'Повторить сохранение'}).click();await expect.poll(()=>state.get()?.comment).toBe('Не потерять');});
test('@desktop slow assessment responses preserve newer edits and lost responses are verified',async({page})=>{const state=await setup(page);state.delay(1000);state.loseResponse();const detail=await state.open();const input=detail.getByRole('textbox',{name:'Комментарий осмотра'});await input.fill('Первый');await expect(detail.getByText('Сохраняется…',{exact:true})).toBeVisible();await input.fill('Последний');await expect.poll(()=>state.get()?.comment).toBe('Последний');await expect(detail.getByText('Все изменения сохранены',{exact:true})).toBeVisible();});
test('@phone selected plant opens within the first screen and returns to the list',async({page})=>{const state=await setup(page);const detail=await state.open();await expect(page.locator('.returns-list')).not.toBeVisible();const box=await detail.getByRole('heading',{name:'Фикус 4',exact:true}).boundingBox();expect(box!.y).toBeLessThan(400);await state.back();await expect(page.locator('.returns-list')).toBeVisible();expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);});
test('@desktop @phone saved document opens the requested unit despite previously active filters',async({page})=>{await setup(page);await page.getByRole('combobox',{name:'Канал возврата'}).selectOption('ozon');await page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Документы/}).click();await page.getByRole('button',{name:'Сбросить фильтры',exact:true}).click();await page.getByRole('button',{name:/^Документ приёмки №7/}).click();const dialog=page.getByRole('dialog',{name:'Документ приёмки №7'});await expect(dialog.getByRole('spinbutton')).toHaveCount(0);await dialog.getByRole('button',{name:'Открыть экземпляр'}).click();await expect(page.getByRole('complementary',{name:'Экземпляр RET-000004'})).toBeVisible();});
test('@desktop @phone batch preview excludes existing receipts and states the exact number',async({page})=>{const state=await setup(page);await page.getByRole('checkbox',{name:'Выбрать все растения',exact:true}).check();await page.getByRole('button',{name:'Создать поступление · 1'}).click();const dialog=page.getByRole('dialog',{name:'Состав нового поступления'});await expect(dialog.locator('li')).toHaveCount(1);await expect(dialog).toContainText('RET-000002');await expect(dialog).not.toContainText('RET-000003');await dialog.getByRole('button',{name:'Создать поступление',exact:true}).click();await expect.poll(()=>state.receiptCalls()).toBe(1);});
test('@desktop @phone deletion is recoverable and whole-section deletion is isolated in a menu',async({page})=>{await setup(page);await expect(page.getByRole('button',{name:'Удалить все записи раздела',exact:true})).toHaveCount(0);await page.getByRole('checkbox',{name:'Выбрать RET-000004',exact:true}).check();await page.getByRole('button',{name:'Удалить выбранные',exact:true}).click();const dialog=page.getByRole('dialog',{name:'Удалить записи возвратов?'});await expect(dialog).toContainText('1 растение');await expect(dialog).toContainText('можно восстановить');await dialog.getByRole('button',{name:'Удалить записи',exact:true}).click();await expect(page.locator('.return-unit').filter({hasText:'RET-000004'})).toHaveCount(0);await page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Удалённые/}).click();await page.getByRole('button',{name:'Восстановить экземпляр'}).click();await page.getByRole('navigation',{name:'Журналы возвратов'}).getByRole('button',{name:/^Растения/}).click();await expect(page.locator('.return-unit').filter({hasText:'RET-000004'})).toBeVisible();});
test('@desktop @phone main journal and assessment meet accessibility checks',async({page})=>{const state=await setup(page);await state.open();const result=await new AxeBuilder({page}).withTags(['wcag2a','wcag2aa','wcag21aa']).analyze();expect(result.violations.filter(v=>['serious','critical'].includes(v.impact||''))).toEqual([]);expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);const input=page.locator('.return-file-input');await expect(input).toHaveAttribute('tabindex','-1');});

test('@desktop @phone receipt failure stays in its dialog and can be retried',async({page})=>{const state=await setup(page);state.receiptFail(true);await page.getByRole('checkbox',{name:'Выбрать RET-000002',exact:true}).check();await page.getByRole('button',{name:'Создать поступление · 1'}).click();const dialog=page.getByRole('dialog',{name:'Состав нового поступления'});await dialog.getByRole('button',{name:'Создать поступление',exact:true}).click();await expect(dialog.getByRole('alert')).toContainText('Нет связи растения с СБИС');await expect(dialog.locator('li')).toHaveCount(1);state.receiptFail(false);await dialog.getByRole('button',{name:'Создать поступление',exact:true}).click();await expect(dialog).toHaveCount(0);expect(state.receiptCalls()).toBe(2);});

for (const saleStatus of ["ordered", "sold"] as const) {
 test(`@desktop @phone ${saleStatus} discount specimen remains read-only in the return intake`, async ({page}) => {
  const state = await setup(page, saleStatus);
  const label = saleStatus === "sold" ? "Продан · заказ № WEB-904" : "Заказан · заказ № WEB-904";
  await expect(page.locator(".return-unit").filter({hasText: "RET-000004"})).toHaveCount(0);
  await page.getByRole("navigation", {name: "Журналы возвратов"}).getByRole("button", {name: /^Документы/}).click();
  const document = page.getByRole("button", {name: /Документ приёмки №7/});
  await expect(document).toContainText(label);
  await document.click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText(label)).toBeVisible();
  await expect(dialog.getByRole("button", {name: "Скачать этикетки"})).toHaveCount(0);
  await dialog.getByRole("button", {name:"Редактировать документ"}).click();
  await expect(dialog.getByRole("textbox", {name:"Количество 1"})).toBeDisabled();
  await expect(dialog.getByRole("combobox", {name:"Состояние 1"})).toBeDisabled();
  await dialog.getByRole("button", {name:"Отменить изменения"}).click();
  await dialog.getByRole("button", {name:"Открыть экземпляр"}).click();
  const detail = page.getByRole("complementary", {name:"Экземпляр RET-000004"});
  await expect(detail.getByText(label)).toBeVisible();
  await expect(detail.getByRole("textbox", {name:"Скидка экземпляра"})).toBeDisabled();
  await expect(detail.getByRole("button", {name:"Подготовить к продаже"})).toHaveCount(0);
  expect(state.receiptCalls()).toBe(0);
 });
}

test('@desktop @phone discount sticker downloads without changing returns', async ({page}) => {
 await setup(page);
 const writes: string[] = [];
 page.on('request', request => { if (request.url().includes('/api/v1/admin/returns') && request.method() !== 'GET') writes.push(request.url()); });
 await page.getByRole('button', {name:'Создать стикер',exact:true}).click();
 const dialog = page.getByRole('dialog',{name:'Создать стикер'});
 const input = dialog.getByRole('spinbutton',{name:'Размер скидки, %'});
 const button = dialog.getByRole('button',{name:'Скачать',exact:true});
 for (const invalid of ['', '0', '101', '-20', '2.5']) {
  await input.fill(invalid);
  await expect(button).toBeDisabled();
 }
 await input.fill('35');
 await expect(dialog).toContainText('−35%');
 const downloadPromise = page.waitForEvent('download');
 await button.click();
 const download = await downloadPromise;
 expect(download.suggestedFilename()).toBe('discount-35-58x40.pdf');
 const stream = await download.createReadStream();
 const chunks: Buffer[] = [];
 for await (const chunk of stream!) chunks.push(Buffer.from(chunk));
 const pdf = Buffer.concat(chunks).toString('ascii');
 expect(pdf).toContain('%PDF-1.4');
 expect(pdf).toContain('(-35%) Tj');
 expect(pdf).toContain('/MediaBox [0 0 164.409449 113.385827]');
 expect(writes).toEqual([]);
 expect(await horizontalOverflow(page)).toBeLessThanOrEqual(1);
 await dialog.getByRole('button',{name:'Отмена',exact:true}).click();
 await expect(dialog).toHaveCount(0);
});
