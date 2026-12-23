import {expect,test,type Locator,type Page} from '@playwright/test';
import {owner} from './helpers';
const categories=[{id:1,parentId:null,name:'Растения',slug:'plants',sortOrder:1,productsCount:0},{id:2,parentId:1,name:'Аглаонемы',slug:'aglaonema',sortOrder:2,productsCount:2}];
const passport={origin:'',lighting:'Рассеянный свет',watering:'Умеренный',humidity:'',temperature:'',soil:'',fertilizer:'',repotting:'',careDifficulty:'',growthRate:'',matureSize:'',toxicity:'',problems:'',pests:'',faq:[]};
const product=(id:number)=>({id,editorRevision:0,sabyCode:'',slug:`plant-${id}`,name:id===1?'Аглаонема Мария':id===2?'Хлорофитум':`Растение ${id}`,latinName:'Aglaonema',shortDescription:'Старое краткое описание',description:id===2?'':'Описание растения',careInstructions:'Уход',status:'draft',featured:false,image:'https://gallery.example.test/assets/hero-monstera.webp',price:1490,stock:0,sku:String(id),variantLabel:'D11',wholesaleMinQty:1,passport,importantWarnings:[],externalIds:[],attributes:{light:'diffused'},categoryId:2,catalogSection:'plants',variantCount:2,updatedAt:'2026-10-15T12:00:00Z'});
const schema=[{id:1,code:'light',name:'Освещение',dataType:'enum',unit:'',options:['diffused'],optionLabels:{diffused:'Рассеянный свет'},audience:'customer',scope:'product',required:false,filterable:true,showOnPdp:true,keyCharacteristic:true,badge:false,sortOrder:1}];
const effective=['length_cm','width_cm','height_cm','weight_grams'].map((code,i)=>({id:i+2,code:`package_${code}`,name:['Длина упаковки','Ширина упаковки','Высота упаковки','Вес упаковки'][i],unit:i===3?'г':'см',dataType:'number',scope:'variant',audience:'technical',active:true,excluded:false,required:false,options:[],global:true}));
effective.push(...['length_cm','width_cm','height_cm'].map((code,i)=>({id:20+i,code:`package_winter_${code}`,name:['Длина зимней упаковки','Ширина зимней упаковки','Высота зимней упаковки'][i],unit:'см',dataType:'number',scope:'variant',audience:'technical',active:true,excluded:false,required:false,options:[],global:false})));
const size=(id:number,pid:number,label:string)=>({id,productId:pid,sku:String(id),label,price:1490,stock:0,wholesaleMinQty:1,active:false,archived:false,sabyId:`fixture-saby-${id}`,attributes:{pot_diameter_cm:Number(label.slice(1)),height_cm:40,package_length_cm:20,package_width_cm:20,package_height_cm:50,package_weight_grams:1000},externalIds:[{provider:'saby',type:'id',externalId:`fixture-saby-${id}`}],images:[],stockSource:'saby'});
async function fixture(page:Page,{total=2,failSave=false,loseCreateResponse=false,loseCommitResponse=false,sharedGalleryPhoto=false,variantGalleryPhoto=false,variantTasks=[] as string[],role='owner' as 'owner'|'administrator'|'manager',removeAction='deleted' as 'deleted'|'archived',failRemove=false}={}){
 let products=Array.from({length:total},(_,i)=>product(i+1));if(variantTasks.length)Object.assign(products[0],{variantTasks});const variants=new Map(products.map(p=>[p.id,[size(p.id*10,p.id,'D11'),size(p.id*10+1,p.id,'D17')]]));const updates:Array<Record<string,any>>=[],calls:string[]=[],plans=new Map<number,any>(),creations=new Map<string,any>(),mutations:Array<{path:string;method:string;body:any}>=[];let nextId=1000;
 const receipts=new Map<string,any>();
 let nextMediaId=100000;
 const media:Array<{id:number;productId:number;variantId?:number;url:string;primary:boolean;sortOrder:number}>=products.map(p=>({id:p.id*100,productId:p.id,url:p.image,primary:true,sortOrder:0}));
 if(sharedGalleryPhoto)media.push({id:++nextMediaId,productId:1,url:'https://gallery.example.test/assets/hero-monstera.webp?photo=own',primary:false,sortOrder:1});
 if(variantGalleryPhoto)media.push({id:++nextMediaId,productId:1,variantId:10,url:'https://gallery.example.test/assets/hero-monstera.webp?photo=variant',primary:true,sortOrder:0});
 await page.route('https://gallery.example.test/assets/**',route=>route.fulfill({path:'../public/assets/hero-monstera.webp',contentType:'image/webp'}));
 await page.route('**/api/v1/**',async route=>{const req=route.request(),path=new URL(req.url()).pathname,method=req.method();calls.push(path);if(path.endsWith('/editor-price-preview'))return route.fulfill({json:{prices:[],fingerprint:''}});if(path.endsWith('/marketplace-gallery'))return route.fulfill({json:{cards:{},groups:[],errors:{},warnings:[]}});if(path.endsWith('/editor-uploads'))return route.fulfill({status:201,json:{token:'fixture-upload',url:'https://gallery.example.test/upload.png'}});if(!['GET','HEAD'].includes(method)&&!path.endsWith('/pricing/preview'))mutations.push({path,method,body:req.postDataJSON()});const expected=req.headers()['x-editor-revision'];
 const ownerId=Number(path.match(/products\/(\d+)/)?.[1]) || [...variants].find(([,rows])=>rows.some(v=>v.id===Number(path.match(/variants\/(\d+)/)?.[1])))?.[0];
 const card=products.find(p=>p.id===ownerId);
 if(expected!==undefined && (!card || card.editorRevision!==Number(expected)))return route.fulfill({status:409,json:{error:'Карточка уже изменилась'}});
 const send=(body:unknown,status=200)=>route.fulfill({status,json:body,headers:expected!==undefined && card && status<300?{'X-Editor-Revision':String(++card.editorRevision)}:{}});
 if(path==='/api/v1/auth/me')return send({user:{...owner.user,adminRole:role}});
 if(path==='/api/v1/admin/dashboard')return send({user:{id:1,fullName:'Владелец'},role,permissions:['dashboard.read','products.read','products.edit','products.manage',...(role==='owner'?['integrations.edit','catalog.delete']:[])],dashboard:{products:products.length,variants:products.length*2,orders:0,customers:0,wholesalePending:0,lastSync:null,recentOrders:[]}});
 if(path==='/api/v1/admin/products'&&method==='GET')return send({products});
 const atomic=path.match(/\/admin\/products\/(\d+)\/editor-commit$/);
 if(atomic && method==='POST'){
  const id=Number(atomic[1]), command=req.postDataJSON();
  const p=products.find(row=>row.id===id)!;
  if(receipts.has(command.saveId))return send(receipts.get(command.saveId));
  if(command.baseRevision!==p.editorRevision)return send({error:'Карточка уже изменилась'},409);
  if(failSave)return send({error:'Ошибка сохранения'},400);
  const rows=variants.get(id)!;
  const ids=new Map<number,number>();
  const archived:number[]=[];
  if(Object.keys(command.product).length)updates.push({id,body:command.product});
  const {variants:edits,...fields}=command.product;Object.assign(p,fields);
  for(const v of edits||[]){const old=rows.find(row=>row.id===v.id);
   if(old)Object.assign(old,v,{price:v.priceMinor===undefined?old.price:v.priceMinor/100,attributes:{...old.attributes,...v.attributes}});
   else{const n=++nextId;ids.set(v.id,n);rows.push({...size(n,id,v.label),...v,id:n,price:v.priceMinor/100});}}
  const obsolete=new Set<number>();
  for(const g of command.galleries){
   const variantId=ids.get(g.variantId)||g.variantId||undefined;
   if(variantId) Object.assign(rows.find(row=>row.id===variantId)!,{siteGalleryExplicit:true});
   const own=media.filter(row=>row.productId===id&&row.variantId===variantId);
   const wanted=g.photos.map((ref:{mediaId:number;upload?:string;primary?:boolean},i:number)=>{
    let row=own.find(item=>item.id===ref.mediaId);
    if(!row){const src=media.find(item=>item.id===ref.mediaId);row={id:++nextMediaId,productId:id,variantId,url:src?.url||(ref as {externalUrl?:string}).externalUrl||String(ref.upload),primary:false,sortOrder:0};media.push(row);}
    row.primary=g.photos.some((photo:any)=>photo.primary)?!!ref.primary:i===0;row.sortOrder=i;return row.id;
   });
   for(const row of own)if(!wanted.includes(row.id))obsolete.add(row.id);
  }
  for(const n of obsolete)media.splice(media.findIndex(row=>row.id===n),1);
  for(const n of command.remove){
   const v=rows.find(row=>row.id===n)!;
   if(v.sabyId||v.externalIds.length){v.archived=true;v.active=false;archived.push(n);}
   else{rows.splice(rows.indexOf(v),1);for(const photo of media.filter(row=>row.variantId===n)){if(photo.primary&&!media.some(row=>row.productId===id&&!row.variantId&&row.url===photo.url)){photo.variantId=undefined;photo.primary=!media.some(row=>row!==photo&&row.productId===id&&!row.variantId&&row.primary);}else media.splice(media.indexOf(photo),1);}}
  }
  if(command.config){for(const row of command.config.variants)row.variantId=ids.get(row.variantId)||row.variantId;plans.set(id,command.config);}
  const defaultSize=rows.find(v=>!v.archived);const explicit=command.config?.variants?.find((v:any)=>v.variantId===defaultSize?.id)?.photoOrder;
  p.editorRevision++;p.image=media.find(row=>row.productId===id && row.variantId===(explicit?defaultSize?.id:undefined) && row.primary)?.url || '';const result=structuredClone({product:p,saveId:command.saveId,archived,variantIds:Object.fromEntries(ids)});receipts.set(command.saveId,result);if(loseCommitResponse){loseCommitResponse=false;return route.abort('failed')}return send(result);
 }
 if(path.includes('/editor-commits/')){const receipt=receipts.get(path.split('/').pop()!);return receipt?send(receipt):send({error:'Нет квитанции'},404);}
 if(path.endsWith('/exchange-status'))return send({products:[]});
 if(path==='/api/v1/admin/products'&&method==='POST'){const body=req.postDataJSON();if(body.creationId&&creations.has(body.creationId))return send({product:creations.get(body.creationId)});const p={...product(++nextId),...body,image:'',price:body.priceMinor/100,status:'draft'};products.push(p);variants.set(p.id,[{...size(++nextId,p.id,'Основной'),externalIds:[],price:p.price,attributes:body.variantAttributes}]);if(body.creationId)creations.set(body.creationId,p);if(loseCreateResponse){loseCreateResponse=false;return send({error:'Ответ создания потерян'},503)}return send({product:p});}
 if(path==='/api/v1/admin/flowwow/references')return send({data:[]});
 if(path==='/api/v1/admin/catalog-editor/references'&&new URL(req.url()).searchParams.get('kind')==='attributes')return send({data:new URL(req.url()).searchParams.get('channel')==='wb'?{data:[]}:{result:[]}});
 if(path==='/api/v1/admin/catalog-editor/references')return send({categories:[{id:'fixture-category',name:'Тестовая категория СБИС'}],folders:[{id:'fixture-folder',name:'Тестовый раздел СБИС'}]});
 if(path.endsWith('/editor-plan/sync-existing')&&method==='POST')return send({queued:0});
 const planMatch=path.match(/\/products\/(\d+)\/editor-plan$/);if(planMatch){const id=Number(planMatch[1]);if(method==='PUT'){plans.set(id,req.postDataJSON().config)};return send({config:plans.get(id)||{variants:[]},publications:[],links:{},barcodes:{},publicationMode:'disabled'});}
 if(path==='/api/v1/admin/catalog-editor/settings')return send({values:{'cdek.packaging_season':'summer'}});
 if(path==='/api/v1/admin/settings')return role==='owner'?send({values:{'cdek.packaging_season':'summer'}}):send({error:'Недостаточно прав'},403);
 if(path==='/api/v1/admin/procurement/pricing/preview')return send({quotes:{wb:{priceRub:2490,missing:[]},ozon:{priceRub:2990,missing:[]}}});
 if(path==='/api/v1/admin/categories')return send({categories});
 if(/\/categories\/\d+\/attributes$/.test(path))return send({attributes:[...schema,...effective,...[{code:'pot_diameter_cm',name:'Диаметр горшка'},{code:'height_cm',name:'Высота'}].map((f,i)=>({...schema[0],...f,id:40+i,dataType:'number',unit:'см',scope:'variant',options:[]}))]});
 if(/\/categories\/\d+\/effective-attributes$/.test(path))return send({attributes:effective});
 const rows=path.match(/\/products\/(\d+)\/variants$/);if(rows)return send({variants:variants.get(Number(rows[1]))||[]});
 const mediaRoute=path.match(/\/(products|variants)\/(\d+)\/media(?:\/(copy|\d+)(?:\/(primary))?)?$/);
 if(mediaRoute){const [,kind,rawId,action,primary]=mediaRoute;const id=Number(rawId);const belongs=(row:typeof media[number])=>kind==='products'?row.productId===id:row.variantId===id;
  if(method==='GET')return send({media:media.filter(belongs).sort((a,b)=>a.sortOrder-b.sortOrder || a.id-b.id)});
  if(action==='copy'&&method==='POST'){const source=media.find(row=>row.id===req.postDataJSON().mediaId);const variant=[...variants.values()].flat().find(row=>row.id===id);if(!source||!variant||source.productId!==variant.productId)return send({error:'Фото не найдено'},404);const owned=media.filter(belongs);const copy={...source,id:++nextMediaId,variantId:id,primary:owned.length===0,sortOrder:owned.length};media.push(copy);return send({media:copy},201);}
  if(primary){for(const row of media.filter(belongs))row.primary=row.id===Number(action);return send({ok:true});}
  if(method==='DELETE'){const index=media.findIndex(row=>belongs(row)&&row.id===Number(action));if(index>=0)media.splice(index,1);return send({ok:true});}
  return send({error:'Unmocked media mutation'},400);
 }
 if(path==='/api/v1/admin/collection-definitions')return send({collections:[{id:1,title:'Для тёмной комнаты',slug:'shade',active:true,mode:'dynamic',rules:[{attribute:'light',operator:'eq',value:'diffused'}],products:[1],coverImage:'https://gallery.example.test/assets/hero-monstera.webp',sortOrder:1}]});
 if(path.endsWith('/collection-definitions/preview'))return send({products:products.map(p=>p.id)});
 if(path==='/api/v1/admin/attributes')return send({attributes:schema.map(a=>({...a,active:true,options:[{code:'diffused',label:'Рассеянный свет',active:true}]}))});
 if(path==='/api/v1/admin/catalog-filters')return send({filters:[]});if(path.endsWith('/reviews'))return send({reviews:[]});
 if(path.endsWith('/products/publish'))return send({published:[1],blocked:[{productId:2,name:'Хлорофитум',reason:'Нет активного размера'}]});
 const update=path.match(/\/products\/(\d+)$/);if(update&&method==='DELETE'){const id=Number(update[1]);if(failRemove)return send({error:'Удаление временно недоступно'},503);if(removeAction==='deleted')products=products.filter(p=>p.id!==id);else products=products.map(p=>p.id===id?{...p,status:'archived'}:p);return send({productId:id,action:removeAction})}if(update&&method==='PATCH'){const id=Number(update[1]),body=req.postDataJSON();updates.push({id,body});if(failSave)return send({error:'Ошибка сохранения'},500);for(const v of body.variants||[]){const current=variants.get(id)||[];const old=current.find(x=>x.id===v.id);if(v.remove){if(old?.sabyId||old?.externalIds?.length){Object.assign(old,{active:false,archived:true})}else if(old)current.splice(current.indexOf(old),1);continue;}if(old)Object.assign(old,v,{price:typeof v.priceMinor==='number'?v.priceMinor/100:old.price,attributes:{...old.attributes,...v.attributes}});else current.push({...size(++nextId,id,v.label),...v,id:nextId,price:v.priceMinor/100});variants.set(id,current)}const i=products.findIndex(p=>p.id===id);const {variants:_,...patch}=body;Object.assign(products[i],patch);return send({product:products[i]})}
 return send({});});return{products,updates,calls,variants,plans,mutations,creations,media};
}
async function open(page:Page){await page.goto('/admin?section=products');await expect(page.locator('table.products tbody tr').first()).toBeVisible()}
async function edit(page:Page, state:"ready"|"loading-plan"="ready"){
 const openingPlan = state === "loading-plan" && page.waitForRequest(request=>
   request.method()==="GET" && new URL(request.url()).pathname==="/api/v1/admin/products/1/editor-plan");
 await page.getByRole('link',{name:'Аглаонема Мария',exact:true}).click();
 const editor=page.locator('.editor-page');
 const save=editor.getByRole('button',{name:'Сохранить',exact:true});
 if(openingPlan){await openingPlan;await expect(save).toBeDisabled();}
 else await expect(save).toBeEnabled();
 return editor;
}

async function sabyFields(editor:ReturnType<Page['locator']>){
 for(const [label,name] of [['Категория в СБИС','Тестовая категория СБИС'],['Раздел в СБИС','Тестовый раздел СБИС']]){
  await editor.getByRole('combobox',{name:label,exact:true}).click();await editor.locator('.editor-reference-options').getByRole('button',{name,exact:true}).click();
 }
}
async function chooseCategory(editor:ReturnType<Page['locator']>){await editor.getByRole('combobox',{name:'Найти категорию'}).fill('Аглаонемы');await editor.locator('.category-picker-list').getByRole('button',{name:'Растения / Аглаонемы',exact:true}).click();}
const savedMessages=new WeakMap<object,string>();
async function saveEditor(editor:ReturnType<Page['locator']>){
 const page=editor.page(),url=page.url();await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(editor).toHaveCount(0,{timeout:15000});const notice=page.locator('.catalog-action-notice');await expect(notice).toContainText('Сохранено на сайте');savedMessages.set(editor,await notice.innerText());
 // Subsequent assertions explicitly reopen the card; Save itself returns to the list.
 await page.goto(url);await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
}
async function expectCreated(page:Page,id:number){await expect(page.locator('.editor-page')).toHaveCount(0,{timeout:15000});await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');await page.goto(`/admin?section=products&product=${id}`);await expect(page.locator('.editor-page').getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();}


async function manualCollection(page:Page,fail=false){
 await fixture(page);
 let collection={id:1,title:'Ручная подборка',slug:'manual',note:'',coverUrl:'https://gallery.example.test/assets/hero-monstera.webp',active:false,mode:'manual',rules:[],products:[1],sortOrder:1};
 const writes:any[]=[];
 await page.route('**/api/v1/admin/collection-definitions',route=>route.fulfill({json:{collections:[collection]}}));
 await page.route('**/api/v1/admin/collection-definitions/1',route=>{const body=route.request().postDataJSON();writes.push(body);if(fail)return route.fulfill({status:500,json:{error:'Ошибка записи подборки'}});collection={...collection,...body};return route.fulfill({json:{collection}})});
 return writes;
}

test('@desktop selected variant survives tabs and a new variant saves with category-based naming',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);
 await e.locator('.editor-variant-card').getByRole('button',{name:/^D17/}).click();
 await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();await e.getByRole('tab',{name:'Товар',exact:true}).click();
 await expect(e.getByLabel('Диаметр горшка',{exact:true})).toHaveValue('17');
 await e.getByRole('button',{name:'+ Добавить вариант',exact:true}).click();await e.getByLabel('Диаметр горшка',{exact:true}).fill('24');await sabyFields(e);await saveEditor(e);
 expect(f.variants.get(1)).toHaveLength(3);expect(f.variants.get(1)?.at(-1)?.label).toBe('D24');await expect(e.locator('.editor-variant-card').getByRole('button',{name:/^D24/})).toHaveAttribute('aria-pressed','true');
});

test('@desktop follow-up collection settings and members save together and survive reload',async({page})=>{
 const writes=await manualCollection(page);await page.goto('/admin?section=collections&collection=1');const e=page.locator('.collection-editor-v2');
 await e.getByLabel('Название',{exact:true}).fill('Обновлённая подборка');await e.locator('.admin-collection-list input').last().check();
 expect(writes).toHaveLength(0);await expect(e.getByRole('status')).toContainText('несохранённые');
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e.getByRole('status')).toContainText('сохранены');
 expect(writes).toHaveLength(1);expect(writes[0].products).toEqual([1,2]);expect(writes[0].title).toBe('Обновлённая подборка');
 await page.reload();await expect(e.getByLabel('Название',{exact:true})).toHaveValue('Обновлённая подборка');await expect(e.locator('.admin-collection-list input').last()).toBeChecked();
});

test('@desktop follow-up failed collection save and cancelled close/navigation preserve the draft',async({page})=>{
 await manualCollection(page,true);await page.goto('/admin?section=collections&collection=1');const e=page.locator('.collection-editor-v2');
 await e.getByLabel('Название',{exact:true}).fill('Не терять');await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e.getByRole('alert')).toContainText('Ошибка записи');
 page.on('dialog',dialog=>void dialog.dismiss());await page.getByRole('button',{name:/Ручная подборка Скрыта/}).click();await expect(e.getByLabel('Название',{exact:true})).toHaveValue('Не терять');
 await page.getByRole('navigation',{name:'Каталог',exact:true}).getByRole('link',{name:'Категории'}).click();await expect(e).toBeVisible();await expect(page).toHaveURL(/section=collections/);
});

test('@desktop follow-up Cyrillic collection slug and cancel guard',async({page})=>{
 await fixture(page);await page.goto('/admin?section=collections');await page.getByRole('button',{name:'Новая подборка',exact:true}).click();const e=page.getByRole('region',{name:'Новая подборка',exact:true});
 await e.getByLabel('Название',{exact:true}).fill('Для офиса');await expect(e.getByLabel('Адрес подборки',{exact:true})).toHaveValue('dlya-ofisa');page.once('dialog',dialog=>void dialog.dismiss());await e.getByRole('button',{name:'Отмена',exact:true}).click();await expect(e).toBeVisible();
});

test('@phone follow-up collection controls stay visible and selection stays local until save',async({page})=>{
 const writes=await manualCollection(page);await page.goto('/admin?section=collections&collection=1');const e=page.locator('.collection-editor-v2');
 await e.getByLabel('Найти товар в подборку').fill('  Хлорофитум  ');await expect(e.locator('.admin-collection-list label')).toHaveCount(1);
 const checkbox=e.locator('.admin-collection-list input');expect(await checkbox.evaluate(el=>({width:el.getBoundingClientRect().width,opacity:getComputedStyle(el).opacity}))).toEqual({width:18,opacity:'1'});
 await checkbox.check();expect(writes).toHaveLength(0);expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
});

test('@desktop follow-up category search and Cyrillic address',async({page})=>{
 await fixture(page);await page.goto('/admin?section=categories');await page.getByLabel('Название категории').fill('Редкие растения');await expect(page.getByLabel('Адрес категории')).toHaveValue('redkie-rasteniya');
 await page.getByLabel('Поиск категорий').fill('Аглаонемы');await expect(page.locator('tbody tr')).toHaveCount(1);await expect(page.locator('tbody tr')).toContainText('Аглаонемы');
});

test('@desktop explicit false plant attribute is saved without losing the selected tab draft',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);
 await expect(e.getByLabel('Цветущее',{exact:true})).toHaveValue('');await e.getByLabel('Цветущее',{exact:true}).selectOption('false');
 await e.getByRole('tab',{name:'Вопросы и ответы',exact:true}).click();await e.getByRole('tab',{name:'Товар',exact:true}).click();await expect(e.getByLabel('Цветущее',{exact:true})).toHaveValue('false');await saveEditor(e);expect(f.updates[0].body.attributes.flowering).toBe(false);
});

test('@desktop follow-up collection rules use readable boolean and multi-select values',async({page})=>{
 await fixture(page);
 const attributes=[{id:1,code:'flowering',name:'Цветение',dataType:'boolean',active:true,unit:'',options:[]},{id:2,code:'rooms',name:'Помещения',dataType:'multi_enum',active:true,unit:'',options:[{code:'office',label:'Офис',active:true},{code:'bedroom',label:'Спальня',active:true}]}];
 await page.route('**/api/v1/admin/attributes',route=>route.fulfill({json:{attributes}}));
 await page.route('**/api/v1/admin/collection-definitions',route=>route.fulfill({json:{collections:[{id:1,title:'По правилам',slug:'rules',note:'',coverUrl:'',sortOrder:1,active:false,mode:'dynamic',rules:[{attribute:'flowering',operator:'eq',value:false}],products:[]}]}}));
 await page.goto('/admin?section=collections&collection=1');await expect(page.getByLabel('Значение условия 1')).toHaveValue('false');
 await page.getByLabel('Характеристика условия 1').selectOption('rooms');await page.getByLabel('Сравнение условия 1').selectOption('contains');
 await page.getByLabel('Значение условия 1').selectOption('bedroom');await expect(page.getByLabel('Значение условия 1')).toHaveValue('bedroom');
 await page.getByLabel('Сравнение условия 1').selectOption('in');const choices=page.getByRole('group',{name:'Значение условия 1'});await choices.getByLabel('Офис').check();await choices.getByLabel('Спальня').check();
 await expect(choices.getByRole('checkbox')).toHaveCount(2);await expect(page.locator('.collection-editor-v2').getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
});

test('@desktop @phone a restored draft waits for category and schema metadata before creating D variants',async({page})=>{
 const f=await fixture(page);let hold=false,categoryRequests=0,schemaRequests=0;let releaseCategories!:()=>void,releaseSchema!:()=>void;const categoriesGate=new Promise<void>(resolve=>{releaseCategories=resolve});const schemaGate=new Promise<void>(resolve=>{releaseSchema=resolve});
 await page.route('**/api/v1/admin/categories',async route=>{if(hold){categoryRequests++;await categoriesGate;}await route.fallback();});await page.route('**/api/v1/admin/categories/2/attributes',async route=>{if(hold){schemaRequests++;await schemaGate;}await route.fallback();});
 await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await e.getByLabel('Название товара *',{exact:true}).fill('Черновик с поздними категориями');await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill('11.3');await e.getByLabel('Высота',{exact:true}).fill('40');await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1490.99');
 hold=true;await page.reload();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Черновик с поздними категориями');await expect.poll(()=>categoryRequests).toBeGreaterThan(0);await expect.poll(()=>schemaRequests).toBeGreaterThan(0);const create=e.getByRole('button',{name:'Создать товар',exact:true});await expect(create).toBeDisabled();expect(f.creations.size).toBe(0);
 releaseCategories();await expect(e.getByRole('combobox',{name:'Найти категорию'})).toHaveValue('Растения / Аглаонемы');await expect(create).toBeDisabled();expect(f.creations.size).toBe(0);releaseSchema();hold=false;await expect(create).toBeEnabled();await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();await page.getByRole('button',{name:'Добавить товар',exact:true}).click();await expect(create).toBeEnabled();await create.click();await expectCreated(page,1001);
 expect(f.mutations.find(r=>r.path==='/api/v1/admin/products')!.body.catalogSection).toBe('plants');expect(f.variants.get(1001)?.[0].label).toBe('D11.3');expect(f.variants.get(1001)?.[0].attributes.pot_diameter_cm).toBe(11.3);expect(f.variants.get(1001)?.[0].price).toBe(1490.99);
});

test('@desktop category load errors preserve the existing draft and can be retried before Save',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Не потерять правку при ошибке категорий');await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();let fail=true;await page.route('**/api/v1/admin/categories',route=>fail?route.fulfill({status:503,json:{error:'Категории временно недоступны'}}):route.fallback());await page.getByRole('link',{name:'Аглаонема Мария',exact:true}).click();await expect(e.getByRole('button',{name:'Повторить загрузку категорий',exact:true})).toBeVisible();await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeDisabled();await expect(e.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Не потерять правку при ошибке категорий');expect(f.updates).toHaveLength(0);fail=false;await e.getByRole('button',{name:'Повторить загрузку категорий',exact:true}).click();await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();await saveEditor(e);expect(f.updates[0].body.description).toBe('Не потерять правку при ошибке категорий');
});

test('@desktop an unavailable saved category blocks Save with a retry and preserves the draft',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Черновик с недоступной категорией');await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();let missing=true;await page.route('**/api/v1/admin/categories',route=>route.fulfill({json:{categories:missing?[categories[0]]:categories}}));await page.getByRole('link',{name:'Аглаонема Мария',exact:true}).click();await expect(e.getByRole('alert').filter({hasText:'Выбранная категория недоступна'})).toBeVisible();await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeDisabled();await expect(e.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Черновик с недоступной категорией');expect(f.updates).toHaveLength(0);missing=false;await e.getByRole('button',{name:'Повторить загрузку категорий',exact:true}).click();await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();await saveEditor(e);expect(f.updates[0].body.description).toBe('Черновик с недоступной категорией');
});

test('@desktop @phone category picker supports keyboard selection after retaining pointer focus',async({page})=>{
 await fixture(page);await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');const search=e.getByRole('combobox',{name:'Найти категорию'});await search.fill('Аглаонемы');const option=e.locator('.category-picker-list').getByRole('button',{name:'Растения / Аглаонемы',exact:true});await expect(option).toBeVisible();await search.press('ArrowDown');await expect(e.locator('.category-picker-list').getByRole('button',{name:'Не указано',exact:true})).toBeFocused();await page.keyboard.press('ArrowDown');await expect(option).toBeFocused();await page.keyboard.press('Escape');await expect(e.locator('.category-picker-list')).toHaveCount(0);await expect(search).toBeFocused();await search.fill('Аглаонемы');await expect(option).toBeVisible();await search.press('ArrowDown');await page.keyboard.press('End');await expect(option).toBeFocused();await page.keyboard.press('Home');await expect(e.locator('.category-picker-list').getByRole('button',{name:'Не указано',exact:true})).toBeFocused();await page.keyboard.press('End');await page.keyboard.press('Enter');await expect(search).toHaveValue('Растения / Аглаонемы');await expect(e.getByLabel('Диаметр горшка',{exact:true})).toBeVisible();
});

test('@desktop @phone creation destinations have native accessible checkboxes and stay near Save',async({page})=>{
 await fixture(page);await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page'),dest=e.getByRole('group',{name:'Где создать товар'});
 await expect(dest.getByLabel('Сайт',{exact:true})).toBeChecked();await expect(dest.getByLabel('СБИС',{exact:true})).toBeDisabled();
 await expect(dest.getByLabel('Wildberries',{exact:true})).toHaveCount(0);await expect(dest.getByLabel('Ozon',{exact:true})).toHaveCount(0);
 const box=await dest.getByLabel('Сайт',{exact:true}).boundingBox();expect(box!.width).toBeGreaterThanOrEqual(16);expect(box!.height).toBeGreaterThanOrEqual(16);await expect(e.locator('.editor-save-actions').getByRole('button',{name:'Создать товар',exact:true})).toBeVisible();expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
});

test('@desktop route editor has product, marketplace and FAQ tabs with editable care notes',async({page})=>{
 await fixture(page);await open(page);const e=await edit(page);await expect(page).toHaveURL(/product=1/);await expect(page.getByRole('dialog')).toHaveCount(0);
 await expect(e.getByRole('tab')).toHaveCount(3);
 await e.locator('.editor-care-topic > summary').filter({hasText:'На заметку'}).click();await expect(e.getByLabel('На заметку',{exact:true})).toBeVisible();
});

test('@desktop unified product and two variant edits survive reload',async({page})=>{
 const f=await fixture(page);await open(page);let e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Новое описание');await e.getByLabel('Диаметр горшка',{exact:true}).fill('13');await e.getByLabel('Вес, кг',{exact:true}).fill('1.25');
 await e.locator('.editor-variant-card').getByRole('button',{name:/^D17/}).click();await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1990');await e.locator('.editor-variant-card').getByRole('button',{name:/^D13/}).click();await expect(e.getByLabel('Вес, кг',{exact:true})).toHaveValue('1.25');await saveEditor(e);
 expect(f.updates).toHaveLength(1);expect(f.updates[0].body.description).toBe('Новое описание');expect(f.updates[0].body.variants).toHaveLength(2);expect(f.variants.get(1)?.[0].attributes.package_weight_grams).toBe(1250);expect(f.variants.get(1)?.[1].price).toBe(1990);
 await page.reload();e=page.locator('.editor-page');await expect(e.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Новое описание');await expect(e.getByLabel('Диаметр горшка',{exact:true})).toHaveValue('13');await expect(e.getByLabel('Вес, кг',{exact:true})).toHaveValue('1.25');
});

test('@desktop failed save preserves the draft across reload',async({page})=>{
 const f=await fixture(page,{failSave:true});await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Ручной текст');await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e.getByRole('alert')).toContainText('Ошибка сохранения');expect(f.plans.size).toBe(0);
 await page.reload();await expect(e.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Ручной текст');await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Аглаонема Мария');
});

test('@desktop выделение сбрасывается при поиске и смене страницы',async({page})=>{await fixture(page,{total:65});await open(page);await page.getByLabel('Выбрать товары на странице').check();await expect(page.getByRole('region',{name:'Выбранные товары'})).toContainText('Выбрано: 50');await page.getByLabel('Поиск товаров').fill('Хлорофитум');await expect(page.getByRole('region',{name:'Выбранные товары'})).toHaveCount(0);await expect(page.locator('table.products tbody tr')).toHaveCount(1);await page.getByRole('button',{name:'Сбросить фильтры',exact:true}).click();await page.getByLabel('Выбрать Аглаонема Мария',{exact:true}).check();await page.getByRole('button',{name:'Далее →',exact:true}).click();await expect(page.locator('table.products tbody tr')).toHaveCount(15);await expect(page.getByRole('region',{name:'Выбранные товары'})).toHaveCount(0)});

test('@desktop пробелы не ломают поиск, URL восстанавливает контекст, пустой список имеет сброс',async({page})=>{await fixture(page);await open(page);await page.getByLabel('Поиск товаров').fill('  Аглаонема   Мария  ');await expect(page.locator('table.products tbody tr')).toHaveCount(1);await page.reload();await expect(page.getByLabel('Поиск товаров')).toHaveValue('  Аглаонема   Мария  ');await page.getByLabel('Поиск товаров').fill('Такого товара нет');await expect(page.getByRole('heading',{name:'Товары не найдены'})).toBeVisible();await page.locator('.catalog-empty').getByRole('button',{name:'Сбросить фильтры'}).click();await expect(page.locator('table.products tbody tr')).toHaveCount(2);await expect(page.getByRole('heading',{name:'Отзывы'})).toHaveCount(0)});

test('@desktop new variant has no inherited external IDs or stock',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByRole('button',{name:'+ Добавить вариант',exact:true}).click();await e.getByLabel('Диаметр горшка',{exact:true}).fill('24');await sabyFields(e);expect(f.updates).toHaveLength(0);await saveEditor(e);
 const v=f.updates[0].body.variants.find((v:any)=>v.id<0);expect(v.active).toBe(false);expect(v.externalIds).toEqual([]);expect(v.stock).toBeUndefined();
});

test('@desktop @phone creation keeps a local draft until an explicit create and uses the same route editor',async({page})=>{
 const f=await fixture(page);await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await expect(page).toHaveURL(/create=1/);
 await e.getByLabel('Название товара *',{exact:true}).fill('Новый фикус');await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill('11.3');await e.getByLabel('Высота',{exact:true}).fill('40');await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1490.99');
 await page.reload();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Новый фикус');expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products')).toHaveLength(0);
 await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expectCreated(page,1001);await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();await expect(e.getByLabel('Диаметр горшка',{exact:true})).toHaveValue('11.3');expect(f.plans.get(1001).variants[0].saby.category.id).toBe('fixture-category');expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products')).toHaveLength(1);
});

test('@desktop @phone a completed creation starts a fresh draft and never overwrites the first product',async({page})=>{
 const f=await fixture(page);await open(page);const e=page.locator('.editor-page');
 for(const [index,name] of ['Первый новый товар','Второй новый товар'].entries()){
  await page.getByRole('button',{name:'Добавить товар',exact:true}).click();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('');
  await e.getByLabel('Название товара *',{exact:true}).fill(name);await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill(String(12+index));await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill(String(1500+index));
  await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expectCreated(page,1001+index*2);await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
  expect(await page.evaluate(()=>localStorage.getItem('ficusin:product-creation-draft:v1'))).toBeNull();
  expect(f.creations.size).toBe(index+1);
  await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();
 }
 const creates=f.mutations.filter(r=>r.path==='/api/v1/admin/products'&&r.method==='POST');expect(creates).toHaveLength(2);expect(creates[0].body.creationId).not.toBe(creates[1].body.creationId);expect(f.creations.size).toBe(2);
 expect(f.updates.filter(row=>row.id===1001).every(row=>row.body.name!=='Второй новый товар')).toBe(true);
 await page.getByRole('link',{name:'Первый новый товар',exact:true}).click();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Первый новый товар');await expect(e.getByLabel('Диаметр горшка',{exact:true})).toHaveValue('12');
});

test('@desktop @phone closing an unfinished creation keeps its draft for the next opening',async({page})=>{
 const f=await fixture(page);await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await e.getByLabel('Название товара *',{exact:true}).fill('Незавершённый товар');await chooseCategory(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill('14');
 await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();await page.getByRole('button',{name:'Добавить товар',exact:true}).click();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Незавершённый товар');await expect(e.getByLabel('Диаметр горшка',{exact:true})).toHaveValue('14');expect(f.creations.size).toBe(0);expect(f.updates).toHaveLength(0);
});

test('@desktop a lost creation response survives reload and retries the persisted creation identity',async({page})=>{
 const f=await fixture(page,{loseCreateResponse:true});await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await e.getByLabel('Название товара *',{exact:true}).fill('Один товар после потери ответа');await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill('12');await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1500');await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expect(e.getByRole('alert')).toContainText('Ответ создания потерян');expect(f.creations.size).toBe(1);
 const first=f.mutations.find(r=>r.path==='/api/v1/admin/products')!.body.creationId;expect(first).toMatch(/^[0-9a-f-]{36}$/);await page.reload();await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expectCreated(page,1001);expect(f.creations.size).toBe(1);expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products').map(r=>r.body.creationId)).toEqual([first,first]);expect(f.variants.get(1001)).toHaveLength(1);
});

test('@desktop closing route editor keeps the autosaved draft without a confirmation',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Несохранённый текст');let dialogs=0;page.on('dialog',d=>{dialogs++;void d.dismiss()});await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();await expect(e).toHaveCount(0);await edit(page);await expect(e.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Несохранённый текст');expect(dialogs).toBe(0);expect(f.updates).toHaveLength(0);
});

test('@desktop required site price prevents a server write',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('');await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e.getByRole('alert')).toContainText('Укажите цену на сайте');expect(f.updates).toHaveLength(0);expect(f.plans.size).toBe(0);
});

test('@desktop массовая публикация показывает конкретный пропуск',async({page})=>{await fixture(page);await open(page);await page.getByLabel('Выбрать товары на странице').check();await page.getByRole('button',{name:'Опубликовать',exact:true}).click();await page.getByRole('button',{name:'Подтвердить публикацию (2)',exact:true}).click();await expect(page.locator('.admin-bulk-result')).toContainText('Успешно: 1 · Пропущено: 1 · Ошибка: 0');await expect(page.locator('.admin-bulk-result')).toContainText('Нет активного размера')});

test('@phone editor fields and selected variant survive tab navigation without horizontal overflow',async({page})=>{
 await fixture(page);await open(page);expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);const e=await edit(page);await e.getByLabel('Диаметр горшка',{exact:true}).fill('14');await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();await e.getByRole('tab',{name:'Товар',exact:true}).click();await expect(e.getByLabel('Диаметр горшка',{exact:true})).toHaveValue('14');expect(await e.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true);expect((await e.locator('.editor-save-actions').boundingBox())!.height).toBeLessThan(155);
});

test('@desktop категории учитывают вложенные товары, код характеристики создаётся из названия',async({page})=>{await fixture(page);await page.goto('/admin?section=categories');const root=page.locator('tbody tr').filter({hasText:'Растения'});await expect(root).toContainText('2');await expect(root.getByRole('button',{name:'Удалить',exact:true})).toBeDisabled();await page.getByRole('button',{name:'Характеристики',exact:true}).click();await page.getByRole('button',{name:'Добавить характеристику'}).click();const d=page.locator('.admin-pim-editor');await d.getByLabel('Название',{exact:true}).fill('Вхождение в подборке');await d.getByText('Технический код',{exact:true}).click();await expect(d.getByLabel('Код характеристики')).toHaveValue('vhozhdenie_v_podborke')});

test('@desktop предпросмотр правил подборки показывает весь состав до сохранения',async({page})=>{const f=await fixture(page,{total:14});await page.goto('/admin?section=collections&collection=1');await expect(page.getByText('Подходит: 14 товаров',{exact:true})).toBeVisible();await expect(page.locator('.admin-collection-preview tbody tr')).toHaveCount(14);await expect(page.locator('.admin-collection-preview')).toContainText('1 · D11');await expect(page.locator('.admin-collection-preview')).toContainText('Освещение равно Рассеянный свет');expect(f.updates).toHaveLength(0)});

test('@desktop browser Back leaves the editor and reopening restores its local draft',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Сохранить черновик');await page.goBack();await expect(e).toHaveCount(0);await edit(page);await expect(e.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Сохранить черновик');expect(f.updates).toHaveLength(0);
});

test('@desktop care warning bullets and FAQ rows save and survive reload',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.locator('.editor-care-topic > summary').filter({hasText:'Важно перед началом'}).click();await e.getByLabel('Важно перед началом',{exact:true}).fill('Не ставить рядом с батареей.\nНе переливать.');
 await e.getByRole('tab',{name:'Вопросы и ответы',exact:true}).click();await e.getByRole('button',{name:'Добавить вопрос',exact:true}).click();await e.getByLabel('Вопрос',{exact:true}).fill('Как поливать?');await e.getByLabel('Ответ',{exact:true}).fill('После просыхания.');await saveEditor(e);
 expect(f.updates[0].body.importantWarnings).toEqual(['Не ставить рядом с батареей.','Не переливать.']);expect(f.updates[0].body.passport.faq).toEqual([{question:'Как поливать?',answer:'После просыхания.'}]);await page.reload();await expect(e.getByLabel('Вопрос',{exact:true})).toHaveValue('Как поливать?');await e.getByRole('tab',{name:'Товар',exact:true}).click();await e.locator('.editor-care-topic > summary').filter({hasText:'Важно перед началом'}).click();await expect(e.getByLabel('Важно перед началом',{exact:true})).toHaveValue('• Не ставить рядом с батареей.\n• Не переливать.');
});

for (const differentIdentity of [false, true]) {
 test(`@desktop согласование контента перед объединением ${differentIdentity ? 'блокирует разные виды' : 'сохраняет только различающиеся тексты'}`,async({page})=>{
  await fixture(page);
  const products=[1,2,3].map(id=>({...product(id),name:'Арека',latinName:differentIdentity&&id===2?'Chamaedorea elegans':'Chrysalidocarpus lutescens',description:'Одинаковое описание',status:'published',shortDescription:id===2?'Старый текст':'Основной текст',heightClass:id===2?'low':'high'}));
  const writes:any[]=[];let merges=0;
  await page.route('**/api/v1/admin/products',route=>route.fulfill({json:{products}}));
  await page.route('**/api/v1/admin/products/*',route=>{
   if(route.request().method()!=='PATCH')return route.fallback();
   const id=Number(new URL(route.request().url()).pathname.split('/').pop()),body=route.request().postDataJSON();writes.push({id,body});
   Object.assign(products.find(p=>p.id===id)!,body);return route.fulfill({json:{product:products.find(p=>p.id===id)}});
  });
  await page.route('**/api/v1/admin/products/merge-published',route=>{merges++;return route.fulfill({json:{}})});
  await open(page);await page.getByLabel('Выбрать товары на странице').check();await page.getByRole('button',{name:'Проверить объединение',exact:true}).click();
  const d=page.getByRole('dialog');await d.getByText('Прежнее краткое описание',{exact:true}).click();
  await expect(d.getByText('Основной текст',{exact:true})).toBeVisible();await expect(d.getByText('Старый текст',{exact:true})).toBeVisible();expect(writes).toHaveLength(0);
  const save=d.getByRole('button',{name:'Сохранить контент основной в исходных карточках'});
  if(differentIdentity){await expect(save).toBeDisabled();return;}
  await save.click();await expect(d.getByRole('status')).toContainText('Контент сохранён');
  expect(writes).toEqual([{id:2,body:{shortDescription:'Основной текст',heightClass:'high'}}]);
  expect(products[1].price).toBe(1490);expect(products[1].sku).toBe('2');expect(products[1].status).toBe('published');expect(merges).toBe(0);
 });
}

test('@desktop ссылки на витрину используют постоянный код, сохраняя прежний slug',async({page})=>{
 await fixture(page);
 const p={...product(1),status:'published',slug:'old-name-d12',productCode:'201'};
 await page.route('**/api/v1/admin/products',route=>route.fulfill({json:{products:[p]}}));
 await open(page);await expect(page.locator('table.products').getByRole('link',{name:'На сайте ↗'})).toHaveAttribute('href','/product/201');
 await edit(page);await expect(page).toHaveURL(/product=1/);
});

for (const published of [false, true]) {
 test(`@desktop @phone поиск основной карточки ${published ? 'опубликованных товаров' : 'черновиков'}`, async ({page}) => {
  const f = await fixture(page,{total:3});f.products[2].variantLabel='D30';
  if (published) await page.route('**/api/v1/admin/products', route => route.fulfill({json:{products:f.products.map(p=>({...p,status:'published'}))}}));
  let merges = 0;
  await page.route('**/api/v1/admin/products/merge*', route => { merges++; return route.fulfill({json:{}}); });
  await open(page);
  await page.getByRole('checkbox',{name:'Выбрать Аглаонема Мария',exact:true}).check();
  await page.getByRole('checkbox',{name:'Выбрать Хлорофитум',exact:true}).check();
  await page.getByRole('checkbox',{name:'Выбрать Растение 3',exact:true}).check();
  await page.getByRole('button',{name:published ? 'Проверить объединение' : 'Объединить размеры',exact:true}).click();
  const d = page.getByRole('dialog');
  const picker = d.getByRole('combobox',{name:'Основная карточка',exact:true});
  await picker.fill('  хЛОРО  2 ');
  await expect(d.getByRole('option')).toHaveCount(1);
  await expect(d.getByRole('option')).toContainText('Хлорофитум');
  await picker.press('ArrowDown');
  await picker.press('Enter');
  await expect(picker).toHaveValue(/Хлорофитум/);
  if (published) await expect(d.getByLabel('Подтверждённый вид или сорт')).toHaveValue('Хлорофитум');
  else await expect(d.getByText('Будет одна карточка: Хлорофитум')).toBeVisible();
  await picker.fill('нет-такого-товара');
  await expect(d.getByRole('status')).toContainText('Товар не найден');
  await picker.press('Escape');
  await expect(d).toBeVisible();
  await expect(picker).toHaveValue(/Хлорофитум/);
  await picker.fill('D11');
  await expect(d.getByRole('option')).toHaveCount(2);
  await picker.fill('Aglaonema plant-1');
  await expect(d.getByRole('option')).toHaveCount(1);
  await d.getByRole('option').click();
  await expect(picker).toHaveValue(/Аглаонема Мария/);
  expect(f.updates).toHaveLength(0);
  expect(merges).toBe(0);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
 });
}

test('@desktop @phone поиск товара в подборку по размеру и артикулу', async ({page})=>{
 const writes=await manualCollection(page);
 await page.route('**/api/v1/admin/products', route=>route.fulfill({json:{products:[{...product(1),sku:'FIC-D12',variantLabel:'D12'},{...product(2),sku:'MON-D17',variantLabel:'D17'}]}}));
 await page.goto('/admin?section=collections&collection=1');
 const e=page.locator('.collection-editor-v2');
 await e.getByLabel('Найти товар в подборку').fill('MON-D17');
 await expect(e.locator('.admin-collection-list label')).toHaveCount(1);
 await expect(e.locator('.admin-collection-list label')).toContainText('Хлорофитум');
 await e.getByLabel('Найти товар в подборку').fill('D12');
 await expect(e.locator('.admin-collection-list label')).toHaveCount(1);
 expect(writes).toHaveLength(0);
});


test('@desktop @phone unchanged inherited galleries stay shared across saves',async({page})=>{
 const f=await fixture(page,{sharedGalleryPhoto:true});await open(page);const e=await edit(page);
 await expect(e.locator('.editor-photo-item')).toHaveCount(1);await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1600');await saveEditor(e);
 expect(f.media.filter(row=>row.productId===1)).toHaveLength(2);expect(f.mutations.find(row=>row.path.endsWith('/editor-commit'))?.body.galleries).toEqual([]);
 await e.locator('.editor-variant-card').getByRole('button',{name:/^D17/}).click();await expect(e.locator('.editor-photo-item')).toHaveCount(1);
});

test('@desktop @phone seasonal packaging stays separate and survives reload',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);
 for(const [season,width] of [['летней упаковки','15'],['зимней коробки','20']]){await e.getByLabel(`Длина ${season}, см`,{exact:true}).fill('40');await e.getByLabel(`Ширина ${season}, см`,{exact:true}).fill(width);await e.getByLabel(`Высота ${season}, см`,{exact:true}).fill(width);}
 await saveEditor(e);expect(f.variants.get(1)?.[0].attributes).toMatchObject({package_length_cm:40,package_width_cm:15,package_height_cm:15,package_winter_length_cm:40,package_winter_width_cm:20,package_winter_height_cm:20});await page.reload();await expect(e.getByLabel('Ширина летней упаковки, см',{exact:true})).toHaveValue('15');await expect(e.getByLabel('Ширина зимней коробки, см',{exact:true})).toHaveValue('20');expect(await e.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true);
});

test('@desktop @phone Saby create/link controls preserve an existing code without sending it',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByRole('button',{name:'Уже создан в СБИС',exact:true}).click();await e.getByLabel('Код товара в СБИС',{exact:true}).fill('X-TEST-42');await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();await e.getByRole('tab',{name:'Товар',exact:true}).click();await expect(e.getByLabel('Код товара в СБИС',{exact:true})).toHaveValue('X-TEST-42');await e.getByRole('button',{name:'Создать в СБИС',exact:true}).click();await expect(e.getByRole('button',{name:'Создать в СБИС',exact:true})).toHaveAttribute('aria-pressed','true');await expect(e.getByLabel('Код товара в СБИС',{exact:true})).toHaveValue('');await e.getByRole('button',{name:'Уже создан в СБИС',exact:true}).click();await expect(e.getByLabel('Код товара в СБИС',{exact:true})).toHaveValue('X-TEST-42');expect(f.mutations).toHaveLength(0);
});

test('@desktop Saby edits stay local until unified Save',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await sabyFields(e);expect(f.plans.size).toBe(0);expect(f.mutations).toHaveLength(0);await page.reload();await expect(e.getByRole('combobox',{name:'Категория в СБИС',exact:true})).toHaveValue('Тестовая категория СБИС');await saveEditor(e);expect(f.plans.get(1).variants[0].saby.category.id).toBe('fixture-category');expect(f.mutations.map(({path,method})=>({path,method}))).toEqual([{path:'/api/v1/admin/products/1/editor-commit',method:'POST'}]);
});

test('@desktop @phone late catalog snapshot cannot discard a route editor draft',async({page})=>{
 const f=await fixture(page);let release!:()=>void;const held=new Promise<void>(resolve=>{release=resolve});await page.route('**/api/v1/admin/products',async route=>{if(route.request().method()!=='GET')return route.fallback();await held;await route.fulfill({json:{products:[product(1),product(2)]}})});
 await page.goto('/admin?section=products');await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await e.getByLabel('Название товара *',{exact:true}).fill('Новый фикус после задержки');release();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Новый фикус после задержки');await expect(page).toHaveURL(/create=1/);expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products')).toHaveLength(0);
});

test('@desktop @phone editor keeps photos, Saby and all prices on Product, with one panel per marketplace',async({page},info)=>{
 const f=await fixture(page);
 f.plans.set(1,{variants:[{variantId:10,flowwow:{mode:'link',enabled:true,article:'FW10',existingId:'702',category:{id:'14',name:'Комнатные растения'}}}]});
 await page.route('**/api/v1/admin/flowwow/price-quote?*',route=>{
   const url=new URL(route.request().url());
   expect(route.request().method()).toBe('GET');
   expect(url.searchParams.get('category')).toBe('14');
   const retailMinor=Number(url.searchParams.get('retailMinor'));
   return route.fulfill({json:{priceMinor:Math.ceil(retailMinor*1.2/100)*100}});
 });
 await open(page);
 const editor=await edit(page);
 const mobile=info.project.name!=='desktop';
 const box=async(locator:Locator)=>{
   await expect(locator).toBeVisible();
   return locator.evaluate(el=>{
     const r=el.getBoundingClientRect();
     return {x:r.x+window.scrollX,y:r.y+window.scrollY,width:r.width,height:r.height};
   });
 };
 const gallery=editor.locator('.editor-gallery');
 const galleryBox=await box(gallery);
 const nameBox=await box(editor.getByLabel('Название товара *',{exact:true}));
 const saby=editor.getByRole('region',{name:'СБИС',exact:true});
 const sabyBox=await box(saby);
 if(mobile){
   expect(galleryBox.y+galleryBox.height).toBeLessThanOrEqual(nameBox.y+1);
   expect(nameBox.y+nameBox.height).toBeLessThanOrEqual(sabyBox.y+1);
 }else{
   expect(galleryBox.x+galleryBox.width).toBeLessThanOrEqual(nameBox.x+1);
   expect(nameBox.x+nameBox.width).toBeLessThanOrEqual(sabyBox.x+1);
 }
 const prices=editor.getByRole('heading',{name:'Цены',exact:true}).locator('..');
 const channels=['Ozon','Wildberries','Flowwow'];
 await prices.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1000.01');
 await expect(prices.getByLabel('Цена Flowwow, ₽',{exact:true})).toHaveValue('1201');
 await expect(prices.getByLabel('Цена Flowwow, ₽',{exact:true})).not.toBeEditable();
 const retail=await box(prices.getByLabel('Цена на сайте, ₽ *',{exact:true}));
 const channelPrices=[];
 for(const name of channels)channelPrices.push(await box(prices.getByLabel('Цена '+name+', ₽',{exact:true})));
 expect(retail.y+retail.height).toBeLessThanOrEqual(channelPrices[0].y+1);
 expect(channelPrices[0].x+channelPrices[0].width).toBeLessThanOrEqual(channelPrices[1].x+1);
 if(!mobile)expect(channelPrices[1].x+channelPrices[1].width).toBeLessThanOrEqual(channelPrices[2].x+1);
 const minimum=editor.getByLabel('Оптовый минимум, шт.',{exact:true});
 await expect(minimum).toBeHidden();
 await editor.getByText('Настройки варианта',{exact:true}).click();
 await expect(minimum).toBeVisible();
 await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await expect(gallery).toHaveCount(0);
 await expect(saby).toHaveCount(0);
 const panels=[];
 for(const name of channels){
   const panel=editor.getByRole('region',{name,exact:true});
   const article=panel.getByLabel('Артикул '+name,{exact:true});
   await expect(article).toBeEditable();
   await expect(panel.getByRole('heading',{name,exact:true})).toBeVisible();
   await expect(panel.getByLabel(/^Цена /)).toHaveCount(0);
   panels.push(await box(panel));
 }
 for(let i=1;i<panels.length;i++){
   const prev=panels[i-1],next=panels[i];
   if(mobile)expect(prev.y+prev.height).toBeLessThanOrEqual(next.y+1);
   else {
     expect(Math.abs(next.y-prev.y)).toBeLessThanOrEqual(2);
     expect(prev.x+prev.width).toBeLessThanOrEqual(next.x+1);
   }
 }
 expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual((page.viewportSize()?.width||0)+1);
 await editor.getByRole('tab',{name:'Вопросы и ответы',exact:true}).click();
 await expect(gallery).toHaveCount(0);
});

test('@desktop tablet editor fields fit inside the information pane instead of being clipped',async({page})=>{
 await page.setViewportSize({width:768,height:1000});await fixture(page);
 await page.route('**/api/v1/admin/categories/2/attributes',route=>route.fulfill({json:{attributes:[...schema,...effective,
  {...schema[0],id:40,code:'watering',name:'Полив',options:['moderate'],optionLabels:{moderate:'Умеренный'}},
  ...[{code:'height_cm',name:'Высота'},{code:'pot_diameter_cm',name:'Диаметр горшка'}].map((f,i)=>({...schema[0],...f,id:41+i,dataType:'number',unit:'см',scope:'variant',options:[]})),
 ]}}));
 await open(page);const editor=await edit(page);await editor.getByRole('heading',{name:'Характеристики растения',exact:true}).click();
 const pane=editor.locator('.editor-information');expect(await pane.evaluate(el=>el.scrollWidth-el.clientWidth)).toBeLessThanOrEqual(1);
 const bounds=await pane.boundingBox();
 for(const label of ['Полив','Высота','Диаметр горшка']){
  const field=editor.getByLabel(label,{exact:true});const box=await field.boundingBox();expect(box!.x,label).toBeGreaterThanOrEqual(bounds!.x);expect(box!.x+box!.width,label).toBeLessThanOrEqual(bounds!.x+bounds!.width);
 }
});

for (const width of [768, 1024, 1280]) {
  test(`@desktop колонка товара читаема на ${width} px`, async ({page}) => {
    await page.setViewportSize({width,height:1024});
    await fixture(page); await open(page);
    const column=page.locator("table.products th").nth(2);
    expect((await column.boundingBox())!.width).toBeGreaterThanOrEqual(260);
    const row=page.locator("table.products tbody tr").first();
    expect((await row.boundingBox())!.height).toBeLessThan(250);
    expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
  });
}

for(const categoryId of ['14','431']) test(`@desktop @phone Flowwow channel saves site-authoritative publication settings for category ${categoryId}`,async({page})=>{
 const state=await fixture(page);
 state.variants.get(1)![0].price=999.99;
 const quoteGate=Promise.withResolvers<void>();
 const quotes:number[]=[];
 await page.route('**/api/v1/admin/flowwow/price-quote?*',async route=>{
   const query=new URL(route.request().url()).searchParams;
   // Reopening the saved card can request a regular price quote.
   if(!query.has('operation') && state.mutations.some(x=>x.path.endsWith('/editor-commit') && x.method==='POST')) return route.fulfill({json:{priceMinor:120100}});
   expect(query.get('category')).toBe(categoryId);
   expect(query.get('operation')).toBe('create');
   const retailMinor=Number(query.get('retailMinor'));
   quotes.push(retailMinor);
   if(categoryId==='431')return route.fulfill({json:{priceMinor:100*Math.ceil(retailMinor*1.2/100)}});
   if(retailMinor===100001) await quoteGate.promise;
   if(retailMinor===100002)return route.fulfill({status:503,json:{error:'Временно недоступно'}});
   return route.fulfill({json:{priceMinor:120100}});
 });
 const generationGate=Promise.withResolvers<void>();
 let reportCollision=categoryId==='14';
 let limitedOffer='';
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',async route=>{
   const query=new URL(route.request().url()).searchParams;
   const offerId=query.get('article')||'';
   if(reportCollision && query.get('channel')==='flowwow' && /^\d{12}$/.test(offerId)){
     reportCollision=false;
     return route.fulfill({json:{found:true,card:{externalIds:{offerId,productId:'702'},card:{channel:{category:{id:'14'}}}}}});
   }
   if(query.get('channel')==='flowwow' && /^\d{12}$/.test(offerId)) {
     if (!limitedOffer) {
       limitedOffer=offerId;
       return route.fulfill({status:429,headers:{'Retry-After':'1'},json:{error:'Слишком много запросов'}});
     }
     expect(offerId).toBe(limitedOffer);
     await generationGate.promise;
   }
   if(query.get('channel')==='flowwow' && (query.get('article')==='FW-SITE-10' || /^\d{12}$/.test(query.get('article')||'')))return route.fulfill({json:{found:false,card:null}});
   return route.fallback();
 });
 await page.route('**/api/v1/admin/flowwow/references?*',route=>{const q=new URL(route.request().url()).searchParams;return route.fulfill({json:q.get('kind')==='categories'?{data:[{name:'Растения',subCategories:[{subCategoryId:Number(categoryId),name:'Фикус'},{subCategoryId:999,name:'Орхидея'}]}]}:{data:[{field:'subCategoryId',name:'ID подкатегории',type:'decimal',required:true},{field:'manufacturer',name:'Изготовитель',type:'text',required:false},{field:'height',name:'Высота Flowwow',type:'measure',required:true,measure:[{id:6},{id:3}]},{field:'width',name:'Ширина Flowwow',type:'measure',required:true,measure:[{id:3}]}]}})});
 await open(page);const editor=await edit(page);await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 const channel=editor.getByRole('region',{name:'Flowwow',exact:true});
 await channel.getByLabel('Артикул Flowwow',{exact:true}).fill('FW-SITE-10');
 await expect(channel.getByText('Новая',{exact:true})).toBeVisible();
 const picker=channel.getByRole('combobox',{name:'Подкатегория Flowwow',exact:true});
 await picker.click();
 await expect(channel.getByRole('option',{name:'Растения / Орхидея',exact:true})).toBeVisible();
 await picker.fill('фИк');
 await expect(channel.getByRole('option',{name:'Растения / Орхидея',exact:true})).toHaveCount(0);
 await expect(channel.getByRole('option',{name:'Растения / Фикус',exact:true})).toBeVisible();
 if(categoryId==='431') await picker.press('Enter');
 else await channel.getByRole('option',{name:'Растения / Фикус',exact:true}).click();
 await expect(picker).toHaveValue('Растения / Фикус');
 await expect(channel.getByLabel('Высота Flowwow: значение',{exact:true})).toHaveValue('40');
 await expect(channel.getByLabel('Высота Flowwow: единица измерения',{exact:true})).toHaveValue('3');
 await expect(channel.getByLabel('Ширина Flowwow: значение',{exact:true})).toHaveValue('11');
 await channel.getByRole('spinbutton',{name:'Высота Flowwow: значение',exact:true}).fill('35');
 await channel.getByRole('button',{name:'Сгенерировать артикул'}).click();
 const articleInput=channel.getByLabel('Артикул Flowwow',{exact:true});
 if(categoryId==='14'){
   await expect(channel.getByText('Этот артикул занят. Сгенерируйте другой.')).toBeVisible();
   await expect(articleInput).toHaveValue('FW-SITE-10');
   await channel.getByRole('button',{name:'Сгенерировать артикул'}).click();
 }
 await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeDisabled();
 await editor.getByRole('tab',{name:'Товар',exact:true}).click();
 await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeDisabled();
 generationGate.resolve();
 await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
 await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await expect(articleInput).toHaveValue(/^\d{12}$/);
 const generatedArticle=await articleInput.inputValue();
 await expect(channel.getByRole('spinbutton',{name:'Высота Flowwow: значение',exact:true})).toHaveValue('35');
 await expect(channel.getByText('ID подкатегории',{exact:false})).toHaveCount(0);
 await expect(channel.getByText('Изготовитель',{exact:true})).toHaveCount(0);
 await editor.getByRole('tab',{name:'Товар',exact:true}).click();
 const retail=editor.getByLabel('Цена на сайте, ₽ *',{exact:true});
 const price=editor.getByLabel('Цена Flowwow, ₽',{exact:true});
 await retail.fill('1000.01');
 if(categoryId==='14'){
   await expect(price).toHaveValue('');
   await expect(price).toHaveAttribute('placeholder','Рассчитываем…');
   await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
   quoteGate.resolve();
   await expect(price).toHaveValue('1201');
   await retail.fill('1000.02');
   await expect(price).toHaveValue('');
   await expect(price).toHaveAttribute('placeholder','Расчёт недоступен');
   await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
   await retail.fill('1000.01');
   await expect(price).toHaveValue('1201');
   expect(quotes).toContain(100001);
 }else{
   await expect(price).toHaveValue('1201');
   expect(quotes).toContain(100001);
 }
 await expect(price).not.toBeEditable();
 await expect(editor.getByText('При создании карточки',{exact:true})).toBeVisible();
 await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await saveEditor(editor);
 const saved=state.mutations.filter(x=>x.path.endsWith('/editor-commit')&&x.method==='POST').at(-1)?.body;
 expect(saved.config.variants[0].flowwow.article).toBe(generatedArticle);
 expect(saved.saveId).toBeTruthy();expect(saved.config.variants[0].flowwow.enabled).toBe(true);expect(saved.config.variants[0].flowwow.category.id).toBe(categoryId);expect(saved.config.variants[0].flowwow.attributes.height).toEqual({val:35,measure:3});
});

for(const role of ['administrator','manager'] as const)test(`@desktop @phone ${role} has the full product editor`,async({page})=>{
 const f=await fixture(page,{role});await open(page);const e=await edit(page);
 await expect(e.getByLabel('Цена на сайте, ₽ *',{exact:true})).toBeEnabled();
 await e.getByText('Настройки варианта',{exact:true}).click();
 await expect(e.getByLabel('Оптовый минимум, шт.',{exact:true})).toBeEnabled();
 await expect(e.getByRole('button',{name:'Уже создан в СБИС',exact:true})).toBeEnabled();
 await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1990.50');
 const enable=e.getByRole('checkbox',{name:'Активировать вариант при сохранении'});
 await expect(enable).not.toBeChecked();
 await enable.check();
 await e.getByLabel('Оптовый минимум, шт.',{exact:true}).fill('3');
 await e.getByLabel('Высота',{exact:true}).fill('46');
 await expect(e.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('2490');
 await expect(e.getByLabel('Цена Ozon, ₽',{exact:true})).toHaveValue('2990');
 expect(f.calls).toContain('/api/v1/admin/catalog-editor/settings');expect(f.calls).toContain('/api/v1/admin/procurement/pricing/preview');expect(f.calls).not.toContain('/api/v1/admin/settings');
 await e.getByRole('button',{name:'Вручную',exact:true}).click();
 await e.getByLabel('Цена Wildberries, ₽',{exact:true}).fill('2700');await e.getByLabel('Цена Ozon, ₽',{exact:true}).fill('3150');
 await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 for(const channel of ['Ozon','Wildberries','Flowwow']) await expect(e.getByLabel('Артикул '+channel,{exact:true})).toBeEditable();
 await e.getByRole('tab',{name:'Товар',exact:true}).click();
 await e.getByRole('button',{name:'+ Добавить вариант',exact:true}).click();
 await e.getByLabel('Диаметр горшка',{exact:true}).fill('24');await sabyFields(e);
 await saveEditor(e);
 const changed=f.updates[0].body.variants.find((v:any)=>v.id===10);
 expect(changed.active).toBe(true);expect(f.variants.get(1)!.find(v=>v.id===11)?.active).toBe(false);
 expect(changed.priceMinor).toBe(199050);expect(changed.wholesaleMinQty).toBe(3);expect(changed.attributes.height_cm).toBe(46);
 expect(f.updates[0].body.variants.find((v:any)=>v.id<0).label).toBe('D24');
 expect(f.variants.get(1)!.filter(v=>!v.archived)).toHaveLength(3);
 expect(f.mutations.filter(x=>x.path.endsWith('/editor-commit')&&x.method==='POST')).toHaveLength(1);
 expect(f.mutations.filter(x=>x.path.endsWith('/editor-plan/sync-existing'))).toHaveLength(0);
 expect(f.plans.get(1).variants).toHaveLength(3);
 const plan=f.plans.get(1).variants.find((v:any)=>v.variantId===10);expect(plan.wbPrice).toBe('2700');expect(plan.ozonPrice).toBe('3150');
});

for (const role of ['administrator', 'manager'] as const) {
  test(`@desktop ${role} saves Saby, Ozon and Wildberries links in the card editor`, async ({page}) => {
    const f = await fixture(page, {role});
    await open(page);
    const editor = await edit(page);
    await editor.getByRole('button', {name: 'Уже создан в СБИС', exact: true}).click();
    await editor.getByLabel('Код товара в СБИС', {exact: true}).fill('X100');
    await editor.getByRole('tab', {name: 'Маркетплейсы', exact: true}).click();
    await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>{
      const q = new URL(route.request().url()).searchParams;
      const offerId = q.get('article'), channel=q.get('channel');
      if(!offerId) return route.fulfill({json:{cards:{},errors:{}}});
      expect(q.get('variantId')).toBe('10');
      return route.fulfill({json:{found:true,card:{externalIds:{offerId,productId:channel==='wb'?'510':'610'},card:{name:'Найден '+offerId,description:'Описание площадки',marketplace:{},channel:{category:{id:'10',name:'Растения'},attributes:{'888':'Прежнее значение'}}}}}});
    });
    await page.route('**/api/v1/admin/catalog-editor/references?*',route=>{
      const q = new URL(route.request().url()).searchParams;
      if(q.get('kind')!=='attributes') return route.fallback();
      const wb=q.get('channel')==='wb';
      const attr={id:71,charcID:71,name:'Комментарий '+(wb?'WB':'Ozon'),required:true,type:'String',maxCount:1,max_value_count:1};
      return route.fulfill({json:{data:wb?{data:[attr]}:{result:[attr]}}});
    });
    for (const [channel, article] of [['Ozon', 'ozon-card'], ['Wildberries', 'wb-card']]) {
      await editor.getByLabel(`Артикул ${channel}`, {exact: true}).fill(article);
      await expect(editor.getByRole('status',{name:`Карточка ${channel} найдена`})).toBeVisible();
      const title=editor.getByLabel('Название Ozon и Wildberries',{exact:true});
      if(channel==='Ozon') await expect(title).toHaveValue('Найден '+article);
      else await expect(title).toHaveAttribute('placeholder','На площадках разные названия');
      const required=editor.getByLabel('Комментарий '+(channel==='Ozon'?'Ozon':'WB')+' *',{exact:true});
      await expect(required).toBeEmpty();await required.fill('Дополнено');
    }
    await saveEditor(editor);
    const plan = f.plans.get(1).variants.find((variant: {variantId: number}) => variant.variantId === 10);
    expect(plan.saby).toMatchObject({mode: 'link', existingCode: 'X100'});
    for(const c of ['ozon','wb']) expect(plan.marketplace[c]).toMatchObject({updateLinkedContent:true,attributes:{'71':'Дополнено','888':'Прежнее значение'}});
    expect(plan.marketplace.ozon).toMatchObject({mode: 'link', existingId: 'id:610', article:'ozon-card'});
    expect(plan.marketplace.wb).toMatchObject({mode: 'link', existingId: '510', article:'wb-card'});
  });
}

test('@desktop @phone manager removes saved photos and archives a linked variant inside the editor',async({page})=>{
 const f=await fixture(page,{role:'manager',variantGalleryPhoto:true});await open(page);const e=await edit(page);
 const removePhoto=e.getByRole('button',{name:/^Удалить фото /}).last();await expect(removePhoto).toBeEnabled();await removePhoto.click();
 await e.getByRole('button',{name:'Удалить вариант D17',exact:true}).click();
 await saveEditor(e);
 const saved=f.mutations.find(x=>x.path.endsWith('/editor-commit'))!.body;
 expect(saved.galleries).toContainEqual({variantId:10,before:[100001],photos:[]});
 expect(f.mutations.find(x=>x.path.endsWith('/editor-commit'))?.body.remove).toEqual([11]);
 expect(f.variants.get(1)!.find(v=>v.id===11)!.archived).toBe(true);
 expect(savedMessages.get(e)).toContain('В архиве из-за связей: D17');
 expect(f.mutations.filter(x=>x.path.endsWith('/editor-commit')&&x.method==='POST')).toHaveLength(1);
});

test('@desktop administrator can open product creation through a direct URL',async({page})=>{
 await fixture(page,{role:'administrator'});await page.goto('/admin?section=products&create=1');
 await expect(page.locator('.editor-page').getByRole('button',{name:'Создать товар',exact:true})).toBeVisible();
});

for(const role of ['administrator','manager'] as const)test(`@desktop ${role} can remove one card without catalogue import or bulk actions`,async({page})=>{
 const f=await fixture(page,{role});await open(page);
 await expect(page.getByRole('button',{name:'Добавить товар',exact:true})).toBeEnabled();
 await expect(page.getByRole('button',{name:'Импорт из СБИС',exact:true})).toHaveCount(0);
 await page.getByRole('checkbox',{name:'Выбрать Аглаонема Мария',exact:true}).check();
 await page.getByRole('checkbox',{name:'Выбрать Хлорофитум',exact:true}).check();
 const selection=page.getByRole('region',{name:'Выбранные товары',exact:true});
 await expect(selection.locator('summary')).toContainText('Выбрано: 2');
 await expect(selection.getByRole('button',{name:'Опубликовать',exact:true})).toBeEnabled();
 await expect(selection.getByRole('button',{name:'Объединить размеры',exact:true})).toHaveCount(0);
 await expect(selection.getByRole('button',{name:'Проверить объединение',exact:true})).toHaveCount(0);
 await expect(selection.getByRole('button',{name:'Удалить черновики',exact:true})).toHaveCount(0);
 expect(f.mutations).toHaveLength(0);
 await page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true}).click();
 await page.getByRole('alertdialog').getByRole('button',{name:'Удалить карточку',exact:true}).click();
 await expect(page.getByRole('link',{name:'Аглаонема Мария',exact:true})).toHaveCount(0);
 await expect(page.getByRole('link',{name:'Хлорофитум',exact:true})).toBeVisible();
 expect(f.mutations).toEqual([{path:'/api/v1/admin/products/1',method:'DELETE',body:null}]);
});

test('@desktop @phone на вкладке площадок нет истории или отдельного подтверждения цен',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);
 await expect(e.getByLabel('Цена Wildberries, ₽',{exact:true})).toBeVisible();
 await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await expect(e.getByRole('region',{name:'Wildberries',exact:true})).toBeVisible();
 await expect(e.getByRole('heading',{name:'Цены площадок'})).toHaveCount(0);
 await expect(e.getByRole('button',{name:'Подтвердить цену'})).toHaveCount(0);
 expect(f.calls.filter(path=>path.includes('/editor-prices'))).toEqual([]);
});

test('@desktop editor price mode is explicit in saved plans and restored without losing local intent',async({page})=>{
 const f=await fixture(page);f.plans.set(1,{variants:[{variantId:10,priceMode:'manual'}]});await open(page);const e=await edit(page);const modes=e.getByRole('group',{name:'Режим цен маркетплейсов'});
 await expect(modes.getByRole('button',{name:'Вручную',exact:true})).toHaveAttribute('aria-pressed','true');
 await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10).priceMode).toBe('manual');
 await modes.getByRole('button',{name:'Авто',exact:true}).click();await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10).priceMode).toBe('auto');
 await page.reload();await expect(page.locator('.editor-page').getByRole('group',{name:'Режим цен маркетплейсов'}).getByRole('button',{name:'Авто',exact:true})).toHaveAttribute('aria-pressed','true');
});

for(const savedMode of ['manual',undefined] as const)test(`@desktop late saved ${savedMode || 'legacy'} price mode cannot overwrite an explicit auto draft choice`,async({page})=>{
 const f=await fixture(page);let release!:()=>void;const held=new Promise<void>(resolve=>{release=resolve});
 await page.route('**/api/v1/admin/products/1/editor-plan',async route=>{if(route.request().method()!=='GET')return route.fallback();await held;return route.fulfill({json:{config:{variants:[{variantId:10,priceMode:savedMode,ozonPrice:'4321.45',wbPrice:'3210.25'}]},publications:[],links:{},barcodes:{},publicationMode:'disabled'}})});
 await open(page);const e=await edit(page,"loading-plan");const auto=e.getByRole('group',{name:'Режим цен маркетплейсов'}).getByRole('button',{name:'Авто',exact:true});await auto.click();release();await expect(auto).toHaveAttribute('aria-pressed','true');await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10).priceMode).toBe('auto');
});


test('@desktop saved manual marketplace amounts survive a fresh browser draft and Save unchanged',async({page})=>{
 const f=await fixture(page);f.plans.set(1,{variants:[{variantId:10,priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'}]});
 await open(page);let e=await edit(page);
 for(const [label,value] of [['Цена Wildberries, ₽','3210.25'],['Цена Ozon, ₽','4321.45']])await expect(e.getByLabel(label,{exact:true})).toHaveValue(value);
 await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10)).toMatchObject({priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'});
 await page.evaluate(()=>localStorage.removeItem('ficusin:product-edit-draft:v2:1:1'));await page.reload();e=page.locator('.editor-page');
 await expect(e.getByRole('group',{name:'Режим цен маркетплейсов'}).getByRole('button',{name:'Вручную',exact:true})).toHaveAttribute('aria-pressed','true');
 for(const [label,value] of [['Цена Wildberries, ₽','3210.25'],['Цена Ozon, ₽','4321.45']])await expect(e.getByLabel(label,{exact:true})).toHaveValue(value);
 await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10)).toMatchObject({priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'});
});

test('@desktop a late saved plan preserves newer manual price edits including zero',async({page})=>{
 await fixture(page);let release!:()=>void;const held=new Promise<void>(resolve=>{release=resolve});
 await page.route('**/api/v1/admin/products/1/editor-plan',async route=>{if(route.request().method()!=='GET')return route.fallback();await held;return route.fulfill({json:{config:{variants:[{variantId:10,priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'}]},publications:[],links:{},barcodes:{},publicationMode:'disabled'}})});
 await open(page);const e=await edit(page,"loading-plan");const manual=e.getByRole('group',{name:'Режим цен маркетплейсов'}).getByRole('button',{name:'Вручную',exact:true});await manual.click();await e.getByLabel('Цена Wildberries, ₽',{exact:true}).fill('0');await e.getByLabel('Цена Ozon, ₽',{exact:true}).fill('5220.21');
 const response=page.waitForResponse(r=>r.url().endsWith('/editor-plan')&&r.request().method()==='GET');release();await response;
 await expect(manual).toHaveAttribute('aria-pressed','true');await expect(e.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('0');await expect(e.getByLabel('Цена Ozon, ₽',{exact:true})).toHaveValue('5220.21');
});


test('@desktop migrated saved prices retain manual intent until explicit Auto',async({page})=>{
 // The backend migration materializes missing modes before exposing saved plans.
 const f=await fixture(page);f.plans.set(1,{variants:[{variantId:10,priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'}]});await open(page);const e=await edit(page);const modes=e.getByRole('group',{name:'Режим цен маркетплейсов'});
 await expect(modes.getByRole('button',{name:'Вручную',exact:true})).toHaveAttribute('aria-pressed','true');await expect(e.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('3210.25');await expect(e.getByLabel('Цена Ozon, ₽',{exact:true})).toHaveValue('4321.45');expect(f.mutations).toHaveLength(0);
 await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10)).toMatchObject({priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'});
 await modes.getByRole('button',{name:'Авто',exact:true}).click();await expect(e.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('2490');await expect(e.getByLabel('Цена Ozon, ₽',{exact:true})).toHaveValue('2990');await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10)).toMatchObject({priceMode:'auto',ozonPrice:'2990',wbPrice:'2490'});
});

test('@desktop @phone marketplace dictionary pagination retains canonical IDs in the local draft',async({page})=>{
 const f=await fixture(page);
 f.plans.set(1,{variants:[{variantId:10,saby:{mode:'link',existingCode:'fixture-code',category:{id:'fixture-category',name:'Категория'},folder:{id:'fixture-folder',name:'Раздел'}},marketplace:{name:'',article:'10',description:'',brand:'',model:'',tnved:'',units:1,ozon:{enabled:true,article:'OZON-10',mode:'create',existingId:'',category:{id:'123',typeId:456,name:'Растения Ozon'}},wb:{enabled:false,mode:'create',existingId:'',category:{id:'',name:''}}}}]});
 const reads:URLSearchParams[]=[];
 await page.route('**/api/v1/admin/catalog-editor/references?*',route=>{
  const params=new URL(route.request().url()).searchParams;
  if(params.get('channel')!=='ozon')return route.fallback();
  if(params.get('kind')==='attributes')return route.fulfill({json:{data:{result:[{id:85,name:'Бренд',dictionary_id:2}]}}});
  reads.push(params);
  return route.fulfill({json:{data:params.get('cursor')?{result:[{id:901,value:'Первая марка'},{id:902,value:'Вторая марка'}]}:{result:[{id:901,value:'Первая марка'}],next:901}}});
 });
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 const brand=e.getByRole('combobox',{name:'Бренд *',exact:true});await brand.click();
 const list=e.getByRole('listbox',{name:'Бренд *',exact:true});await expect(list.getByRole('option')).toHaveCount(1);
 await list.getByRole('button',{name:'Показать ещё',exact:true}).click();await expect(list.getByRole('option')).toHaveCount(2);
 await list.getByRole('option',{name:'Вторая марка',exact:true}).click();await expect(brand).toHaveValue('Вторая марка');
 expect(reads.map(p=>({channel:p.get('channel'),kind:p.get('kind'),category:p.get('category'),typeId:p.get('typeId'),attribute:p.get('attribute'),cursor:p.get('cursor')}))).toEqual([{channel:'ozon',kind:'values',category:'123',typeId:'456',attribute:'85',cursor:''},{channel:'ozon',kind:'values',category:'123',typeId:'456',attribute:'85',cursor:'901'}]);
 await expect.poll(()=>page.evaluate(()=>JSON.parse(localStorage.getItem('ficusin:product-edit-draft:v2:1:1')||'{}').variants?.find((v:{serverId:number})=>v.serverId===10)?.marketplace?.brandId)).toBe(902);
 await page.reload();await expect(page.locator('.editor-page').getByRole('combobox',{name:'Бренд *',exact:true})).toHaveValue('Вторая марка');
});

test('@desktop справочники Wildberries сохраняют бренд и код отдельно от Ozon', async ({page}) => {
  const f = await fixture(page);
  const marketplace = {
    name: 'Ветка нобилиса', article: '10', description: '', model: 'Нобилис', units: 1,
    brand: 'Бренд Ozon', brandId: 99, tnved: '0602909900 - Описание Ozon', tnvedId: 100,
    ozon: {enabled: false, mode: 'create', category: {id: '700', name: 'Саженцы', typeId: 701}},
    wb: {enabled: true, mode: 'create', article: 'нобилис', category: {id: '7295', name: 'Ёлки живые'}},
  };
  f.plans.set(1, {variants: [{variantId: 10, marketplace}]});
  await page.route('**/api/v1/admin/catalog-editor/references?*', route => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get('channel') !== 'wb' || params.get('category') !== '7295') return route.fallback();
    if (params.get('kind') === 'brand') return route.fulfill({json: {data: {brands: [{id: 34503, name: 'Нет бренда'}]}}});
    if (params.get('kind') === 'tnved') return route.fulfill({json: {data: {data: [{tnved: '0604204000', description: 'Ветки хвойных деревьев свежие'}]}}});
    if (params.get('kind') === 'attributes') return route.fulfill({json: {data: {data: []}}});
    return route.fallback();
  });
  await open(page);
  const editor = await edit(page);
  await editor.getByRole('tab', {name: 'Маркетплейсы'}).click();
  const wb = editor.getByRole('region', {name: 'Wildberries', exact: true});
  const brand = wb.getByRole('combobox', {name: 'Бренд Wildberries', exact: true});
  await expect(brand).toHaveValue('');
  await brand.click();
  await wb.getByRole('option', {name: 'Без бренда', exact: true}).click();
  await wb.getByRole('combobox', {name: 'ТН ВЭД Wildberries', exact: true}).click();
  await wb.getByRole('option', {name: '0604204000', exact: true}).click();
  await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('ficusin:product-edit-draft:v2:1:1') || '{}').variants?.find((row: {serverId:number}) => row.serverId === 10)?.marketplace)).toMatchObject({
    brand: marketplace.brand, brandId: 99, tnved: marketplace.tnved, tnvedId: 100,
    wb: {brand: '', tnved: '0604204000'},
  });
  await page.reload();
  await expect(wb.getByRole('combobox', {name: 'ТН ВЭД Wildberries', exact: true})).toHaveValue('0604204000');
});

test('@desktop owner integration permission keeps catalogue import available',async({page})=>{
 await fixture(page,{role:'owner'});await open(page);
 await expect(page.getByRole('button',{name:'Импорт из СБИС',exact:true})).toBeEnabled();
 await expect(page.getByRole('button',{name:'Добавить товар',exact:true})).toBeEnabled();
});

function oldBrowserDraft() {
 return {version:1,baseRevision:0,name:'Сохранённая работа V1',categoryId:2,latinName:'Aglaonema',description:'Локальное описание',shortDescription:'',care:'',warnings:'',price:'1490',wholesaleMinQty:'1',active:true,attributes:{light:'diffused'},faq:[{id:'old-question',question:'Старый вопрос',answer:'Сохранённый ответ'}],media:[],remoteInitialized:true,creationId:'unchanged-creation-id',remoteCreatedProductId:1,selectedVariantId:'legacy-10',editorTab:'product',variants:[{id:'legacy-10',serverId:10,sku:'10',label:'D11',price:'1490',wholesaleMinQty:'1',active:false,archived:false,attributes:{pot_diameter_cm:11,height_cm:40},externalIds:[],media:[{id:'legacy-file',name:'Сохранённое фото.png',type:'image/png'}],mediaInitialized:true,mediaCustomized:true,ozon:{article:'',price:'0'},wb:{article:'WB-OLD',price:'3456.70'},sabyEditor:{mode:'create',existingCode:'',category:{id:'',name:''},folder:{id:'',name:''}},sabyEditorTouched:{mode:true,existingCode:true,category:true,folder:true}}]};
}

test('@desktop @phone V1 browser work and binary photographs migrate once and survive reload',async({page})=>{
 const f=await fixture(page);const raw=JSON.stringify(oldBrowserDraft());
 await page.addInitScript(({raw})=>{
  const key='ficusin:product-edit-draft:v2:1:1';if(localStorage.getItem(key)!==null)return;localStorage.setItem(key,raw);
  const req=indexedDB.open('ficusin-product-drafts',1);req.onupgradeneeded=()=>req.result.createObjectStore('media');req.onsuccess=()=>{const db=req.result,tx=db.transaction('media','readwrite');const bytes=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg=='),c=>c.charCodeAt(0));tx.objectStore('media').put({version:1,type:'image/png',bytes:bytes.buffer},'legacy-file');tx.oncomplete=()=>db.close();};
 },{raw});
 await page.goto('/admin?section=products&product=1');const e=page.locator('.editor-page');
 await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Сохранённая работа V1');
 await expect(e.locator('.editor-photo-thumb').getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();
 const check=()=>page.evaluate(()=>({backup:localStorage.getItem('ficusin:product-edit-draft:v2:1:1:migration-backup:v1'),draft:JSON.parse(localStorage.getItem('ficusin:product-edit-draft:v2:1:1')!)}));
 let value=await check();expect(value.backup).toBe(raw);expect(value.draft.version).toBe(2);expect(value.draft.creationId).toBe('unchanged-creation-id');expect(value.draft.remoteCreatedProductId).toBe(1);expect(value.draft.selectedVariantId).toBe('legacy-10');
 expect(value.draft.variants[0]).toMatchObject({marketplacePriceMode:'manual',marketplace:{ozon:{article:''},wb:{article:'WB-OLD'}},ozon:{price:'0'},sabyEditor:{mode:'create',existingCode:''},sabyEditorTouched:{mode:true,existingCode:true}});
 await page.reload();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Сохранённая работа V1');await expect(e.locator('.editor-photo-thumb').getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();value=await check();expect(value.backup).toBe(raw);expect(value.draft.variants[0].media[0].id).toBe('legacy-file');expect(f.mutations).toHaveLength(0);
});

for(const failure of ['malformed','quota'] as const)test(`@desktop @phone unsafe ${failure} V1 migration preserves its source and blocks editor writes`,async({page})=>{
 const f=await fixture(page),raw=failure==='malformed'?'{broken':JSON.stringify(oldBrowserDraft());
 await page.addInitScript(({raw,failure})=>{const key='ficusin:product-edit-draft:v2:1:1',set=Storage.prototype.setItem;if(localStorage.getItem(key)===null)set.call(localStorage,key,raw);if(failure==='quota')Storage.prototype.setItem=function(k,v){if(k.startsWith(key))throw new DOMException('Full','QuotaExceededError');return set.call(this,k,v);};},{raw,failure});
 await page.goto('/admin?section=products&product=1');const e=page.locator('.editor-page');await expect(e.getByRole('alert')).toContainText('Исходные данные не удалены');await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toHaveCount(0);await expect(e.getByLabel('Название товара *',{exact:true})).toHaveCount(0);
 await page.reload();await expect(e.getByRole('alert')).toContainText('Исходные данные не удалены');expect(await page.evaluate(()=>localStorage.getItem('ficusin:product-edit-draft:v2:1:1'))).toBe(raw);expect(f.mutations).toHaveLength(0);
});


test('@desktop legacy IndexedDB Blob is atomically backed up as exact binary bytes before replacement',async({page})=>{
 await fixture(page);await open(page);const raw=JSON.stringify(oldBrowserDraft());
 await page.evaluate(async raw=>{localStorage.setItem('ficusin:product-edit-draft:v2:1:1',raw);await new Promise<void>((resolve,reject)=>{const request=indexedDB.open('ficusin-product-drafts',1);request.onupgradeneeded=()=>request.result.createObjectStore('media');request.onsuccess=()=>{const db=request.result,tx=db.transaction('media','readwrite');const bytes=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg=='),c=>c.charCodeAt(0));tx.objectStore('media').put(new Blob([bytes],{type:'image/png'}),'legacy-file');tx.oncomplete=()=>{db.close();resolve();};tx.onerror=()=>reject(tx.error);};});},raw);
 await page.goto('/admin?section=products&product=1&editor=media');await expect(page.locator('.editor-photo-thumb').getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();
 const read=()=>page.evaluate(async()=>{const db=await new Promise<IDBDatabase>(resolve=>{const r=indexedDB.open('ficusin-product-drafts',1);r.onsuccess=()=>resolve(r.result);});try{return await Promise.all(['legacy-file','migration-backup:v1:legacy-file'].map(id=>new Promise<any>(resolve=>{const r=db.transaction('media').objectStore('media').get(id);r.onsuccess=()=>resolve({version:r.result.version,type:r.result.type,bytes:Array.from(new Uint8Array(r.result.bytes))});})));}finally{db.close();}});
 await expect.poll(async()=>(await read())[0].version).toBe(1);const [current,backup]=await read();expect(current).toEqual(backup);expect(current.type).toBe('image/png');expect(current.bytes.slice(0,8)).toEqual([137,80,78,71,13,10,26,10]);await page.reload();await expect(page.locator('.editor-photo-thumb').getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();expect(await read()).toEqual([current,backup]);

});

test('@desktop @phone card deletion is explicit and removes only the selected row',async({page})=>{
 const f=await fixture(page);await open(page);await page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true}).click();
 const confirm=page.getByRole('alertdialog',{name:'Удалить «Аглаонема Мария» из каталога?',exact:true});await expect(confirm).toBeVisible();expect(f.mutations).toHaveLength(0);
 const box=await confirm.boundingBox(),viewport=page.viewportSize()!;expect(box).not.toBeNull();expect(Math.abs(box!.x+box!.width/2-viewport.width/2)).toBeLessThan(2);expect(Math.abs(box!.y+box!.height/2-viewport.height/2)).toBeLessThan(2);expect(box!.width).toBeLessThanOrEqual(Math.min(470,viewport.width-32)+1);
 await expect(confirm).toHaveAttribute('aria-modal','true');await expect(confirm).toBeFocused();await confirm.getByRole('button',{name:'Удалить карточку',exact:true}).focus();await page.keyboard.press('Tab');await expect(confirm.getByRole('button',{name:'Закрыть',exact:true})).toBeFocused();await page.keyboard.press('Escape');await expect(confirm).toHaveCount(0);await expect(page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true})).toBeFocused();expect(f.mutations).toHaveLength(0);
 await page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true}).click();
 await confirm.getByRole('button',{name:'Отмена',exact:true}).click();await expect(confirm).toHaveCount(0);await expect(page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true})).toBeFocused();expect(f.mutations).toHaveLength(0);
 await page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true}).click();await confirm.getByRole('button',{name:'Удалить карточку',exact:true}).click();
 await expect(page.getByRole('link',{name:'Аглаонема Мария',exact:true})).toHaveCount(0);await expect(page.getByRole('link',{name:'Хлорофитум',exact:true})).toBeVisible();await expect(page.locator('.catalog-action-notice')).toContainText('удалена');
 expect(f.mutations).toEqual([{path:'/api/v1/admin/products/1',method:'DELETE',body:null}]);expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
});
test('@desktop @phone deletion modal stays open while the server confirms removal',async({page})=>{
 const f=await fixture(page);let release!:()=>void;const gate=new Promise<void>(resolve=>release=resolve);let started=false;
 await page.route('**/api/v1/admin/products/1',async route=>{if(route.request().method()==='DELETE'){started=true;await gate}await route.fallback()});await open(page);await page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true}).click();
 const confirm=page.getByRole('alertdialog',{name:'Удалить «Аглаонема Мария» из каталога?',exact:true});await confirm.getByRole('button',{name:'Удалить карточку',exact:true}).click();await expect.poll(()=>started).toBe(true);await expect(confirm.getByRole('button',{name:'Удаляем…',exact:true})).toBeDisabled();await expect(confirm.getByRole('button',{name:'Отмена',exact:true})).toBeDisabled();await expect(confirm.getByRole('button',{name:'Закрыть',exact:true})).toBeDisabled();await expect(page.getByRole('button',{name:'Закрыть подтверждение',exact:true})).toBeDisabled();await page.keyboard.press('Escape');await expect(confirm).toBeVisible();release();await expect(confirm).toHaveCount(0);expect(f.mutations).toEqual([{path:'/api/v1/admin/products/1',method:'DELETE',body:null}]);
});
test('@desktop referenced card leaves the active list and is available in Archive',async({page})=>{
 await fixture(page,{removeAction:'archived'});await open(page);await page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true}).click();await page.getByRole('alertdialog',{name:'Удалить «Аглаонема Мария» из каталога?',exact:true}).getByRole('button',{name:'Удалить карточку',exact:true}).click();
 await expect(page.getByRole('link',{name:'Аглаонема Мария',exact:true})).toHaveCount(0);await expect(page.locator('.catalog-action-notice')).toContainText('перенесена в архив');await page.getByRole('button',{name:/^Архив 1$/}).click();await expect(page.getByRole('link',{name:'Аглаонема Мария',exact:true})).toBeVisible();
});
test('@desktop failed deletion leaves the card and a retryable confirmation',async({page})=>{
 await fixture(page,{failRemove:true});await open(page);await page.getByRole('button',{name:'Удалить Аглаонема Мария',exact:true}).click();const confirm=page.getByRole('alertdialog',{name:'Удалить «Аглаонема Мария» из каталога?',exact:true});await confirm.getByRole('button',{name:'Удалить карточку',exact:true}).click();await expect(confirm.getByRole('alert')).toContainText('Удаление временно недоступно');await expect(page.getByRole('link',{name:'Аглаонема Мария',exact:true})).toBeVisible();await expect(confirm.getByRole('button',{name:'Удалить карточку',exact:true})).toBeEnabled();
});
test('@desktop successful Save waits for all steps and then closes; draft autosave stays open',async({page})=>{
 const f=await fixture(page);let release!:()=>void;const gate=new Promise<void>(resolve=>release=resolve);let started=false;
 await page.route('**/api/v1/admin/products/1/editor-commit',async route=>{if(route.request().method()==='POST'){started=true;await gate}await route.fallback()});await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Полное сохранение');await expect(e).toBeVisible();expect(f.updates).toHaveLength(0);await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect.poll(()=>started).toBe(true);await expect(e).toBeVisible();expect(f.updates).toHaveLength(0);release();await expect(e).toHaveCount(0);await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');await expect(page).not.toHaveURL(/product=|create=/);
});

test('@desktop stored marketplace publication warnings remain visible after successful editor close',async({page})=>{
 await fixture(page);await page.route('**/api/v1/admin/products/exchange-status',route=>route.fulfill({json:{products:[{productId:1,pending:false,errors:[{variantId:10,variant:'D11',channel:'wb',message:'Фото отклонено'}]}]}}));await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Сохранено вместе с предупреждением');await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e).toHaveCount(0);await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');await page.getByRole('button',{name:'Ошибка обмена: Аглаонема Мария'}).click();await expect(page.locator('.catalog-error-detail:visible')).toContainText('Фото отклонено');
});

test('@desktop @phone delayed PATCH locks text, custom controls and photo changes until completed Save',async({page})=>{
 const f=await fixture(page,{sharedGalleryPhoto:true});f.media.push({id:100002,productId:1,url:'https://gallery.example.test/assets/hero-monstera.webp?second-shared',primary:false,sortOrder:2});let release!:()=>void;const gate=new Promise<void>(resolve=>release=resolve);let started=false;
 await page.route('**/api/v1/admin/products/1/editor-commit',async route=>{if(route.request().method()==='POST'){started=true;await gate}await route.fallback()});
 await open(page);const e=await edit(page),description=e.getByRole('textbox',{name:'О растении',exact:true,includeHidden:true});await description.fill('Отправленное описание');
 const cover=e.locator('.editor-gallery-cover'),coverURL=await cover.locator('img').getAttribute('src');const photo=e.locator('.editor-photo-item').first(),photoID=await photo.getAttribute('data-photo-drop');const orderBefore=await e.locator('.editor-photo-item').evaluateAll(nodes=>nodes.map(node=>node.getAttribute('data-photo-drop')));
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect.poll(()=>started).toBe(true);
 await expect(e).toHaveAttribute('inert','');await expect(e).toHaveAttribute('aria-busy','true');await expect(description).toBeDisabled();
 await expect(description.fill('Новая потерянная правка',{timeout:300})).rejects.toThrow();await expect(description).toHaveValue('Отправленное описание');
 for(const control of await e.locator('.editor-add-variant').all())await expect(control).toBeDisabled();await expect(e.locator('.editor-photo-thumb').first()).toBeDisabled();await expect(e.locator('input[type="file"]')).toBeDisabled();await expect(cover).toHaveAttribute('draggable','false');
 const transfer=await page.evaluateHandle(id=>{const data=new DataTransfer();data.setData('application/x-ficusin-photo',id!);return data},photoID);
 await cover.dispatchEvent('drop',{dataTransfer:transfer});await e.locator('.editor-photo-thumb').first().dispatchEvent('keydown',{altKey:true,key:'ArrowRight'});await expect(cover.locator('img')).toHaveAttribute('src',coverURL!);expect(await e.locator('.editor-photo-item').evaluateAll(nodes=>nodes.map(node=>node.getAttribute('data-photo-drop')))).toEqual(orderBefore);
 await e.locator('.editor-tabs button').nth(1).click({force:true});await expect(e.locator('.editor-tabs button').first()).toHaveAttribute('aria-selected','true');
 release();await expect(e).toHaveCount(0,{timeout:15000});expect(f.updates).toHaveLength(1);expect(f.updates[0].body.description).toBe('Отправленное описание');
 await page.getByRole('link',{name:'Аглаонема Мария',exact:true}).click();await expect(description).toBeEnabled();await expect(description).toHaveValue('Отправленное описание');await expect(cover.locator('img')).toHaveAttribute('src',coverURL!);
});

test('@desktop failed delayed Save unlocks the editor and permits another autosaved edit',async({page})=>{
 await fixture(page,{failSave:true});let release!:()=>void;const gate=new Promise<void>(resolve=>release=resolve);let started=false;
 await page.route('**/api/v1/admin/products/1/editor-commit',async route=>{if(route.request().method()==='POST'){started=true;await gate}await route.fallback()});
 await open(page);const e=await edit(page),description=e.getByRole('textbox',{name:'О растении',exact:true,includeHidden:true});await description.fill('Первая правка');await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect.poll(()=>started).toBe(true);await expect(description).toBeDisabled();release();
 await expect(e.getByRole('alert')).toContainText('Ошибка сохранения');await expect(e).not.toHaveAttribute('inert','');await expect(description).toBeEnabled();await description.fill('После ошибки правка сохранена');await page.reload();await expect(description).toHaveValue('После ошибки правка сохранена');
});

test('@desktop @phone устаревший черновик при открытии и при сохранении',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);
 const description=e.getByRole('textbox',{name:'О растении',exact:true});
 await description.fill('Черновик первого менеджера');await page.reload();
 await expect(description).toHaveValue('Черновик первого менеджера');
 f.products[0].description='Правка второго менеджера';f.products[0].editorRevision++;
 await page.reload();await expect(description).toHaveValue('Правка второго менеджера');
 await description.fill('Правка в устаревшей вкладке');
 f.products[0].description='Последняя версия';f.products[0].editorRevision++;
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(page.getByRole('alert')).toContainText('Карточка уже изменилась');
 expect(f.updates).toHaveLength(0);
 await page.getByRole('button',{name:'Открыть актуальную'}).click();
 await expect(description).toHaveValue('Последняя версия');
});

for (const reopen of [true,false]) test(`@desktop @phone потеря ответа после сохранения recover ${reopen?'reopen':'retry'}`,async({page})=>{
 const f=await fixture(page,{loseCommitResponse:true});await open(page);const e=await edit(page);
 await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Сохранено один раз');
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e.getByRole('alert')).toContainText('Сервер не подтвердил');
 if(reopen) await page.reload();else await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 expect(f.updates).toHaveLength(1);expect(new Set(f.mutations.filter(x=>x.path.endsWith('/editor-commit')).map(x=>x.body.saveId)).size).toBe(1);
});

test('@desktop @phone общая обложка сохраняется отдельно для всех размеров',async({page})=>{
 const f=await fixture(page,{sharedGalleryPhoto:true,variantGalleryPhoto:true});
 await open(page);const e=await edit(page);const thumbs=e.locator('.editor-photo-thumb');
 const url=f.media.find(row=>row.variantId===10)!.url;
 await expect(thumbs).toHaveCount(1);await thumbs.first().press('Enter');
 await expect(e.locator('.editor-gallery-cover img')).toHaveAttribute('src',url);
 await expect(thumbs).toHaveCount(0);
 await e.locator('.editor-variant-card').getByRole('button',{name:/^D17/}).click();
 await expect(e.locator('.editor-gallery-cover img')).toHaveAttribute('src',url);
 await saveEditor(e);await page.reload();
 await expect(e.locator('.editor-gallery-cover img')).toHaveAttribute('src',url);
 expect(f.media.filter(row=>row.productId===1 && row.url===url).map(row=>row.variantId)).toEqual([undefined]);
});

test('@desktop @phone повтор сохранения после обрыва загружает только неподготовленные фото',async({page})=>{
 const f=await fixture(page);const uploads:string[]=[];let failSecond=true;
 await page.route('**/api/v1/admin/products/1/editor-uploads',async route=>{
   const name=route.request().postDataBuffer()?.toString('latin1').match(/filename="([^"]+)"/)?.[1] || '';
   uploads.push(name);
   if(name==='second.png'&&failSecond){failSecond=false;return route.abort('failed');}
   return route.fulfill({json:{token:name,url:'https://gallery.example.test/'+name}});
 });
 await open(page);const e=await edit(page);
 const png=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=','base64');
 await e.locator('input[type=file]').setInputFiles(['first.png','second.png'].map(name=>({name,mimeType:'image/png',buffer:png})));
 await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Текст и обе фотографии');
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect.poll(()=>uploads).toEqual(['first.png','second.png']);
 await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
 expect(f.updates).toHaveLength(0);expect(f.mutations.filter(x=>x.path.endsWith('/editor-commit'))).toHaveLength(0);
 await page.reload();await saveEditor(e);expect(uploads).toEqual(['first.png','second.png','second.png']);
 expect(f.updates[0].body.description).toBe('Текст и обе фотографии');expect(f.media.filter(row=>row.variantId===10).map(row=>row.url)).toEqual(['first.png','second.png']);
});

test('@desktop @phone после обрыва до записи сохранение повторяет тот же запрос из черновика',async({page})=>{
 const f=await fixture(page);const commands:string[]=[];let first=true;
 await page.route('**/api/v1/admin/products/1/editor-commit',async route=>{
   commands.push(route.request().postData()!);
   if(first){first=false;return route.abort('failed');}
   return route.fallback();
 });
 await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Первая попытка не дошла');
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e.getByRole('alert')).toContainText('Сервер не подтвердил');
 await expect(e.getByRole('button',{name:'Отменить изменения',exact:true})).toHaveCount(0);
 await page.reload();await expect(e.getByRole('alert')).toContainText('подтверждения');
 await expect(e.getByRole('button',{name:'Отменить изменения',exact:true})).toHaveCount(0);
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 expect(commands).toHaveLength(2);expect(commands[0]).toBe(commands[1]);expect(f.updates).toHaveLength(1);
});

test('@desktop редактор повторяет обмен на обычное сохранение без ожидания площадки',async({page})=>{
 const f=await fixture(page);
 let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve});
 let committed=false;
 await page.route('**/api/v1/admin/products/1/editor-commit',async route=>{committed=true;return route.fallback()});
 await page.route('**/api/v1/admin/products/exchange-status',async route=>{if(committed)await gate;return route.fulfill({json:{products:[{productId:1,pending:false,errors:[{variantId:10,variant:'D11',channel:'wb',message:'Фотография отклонена'}]}]}})});
 await open(page);const e=await edit(page);await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');expect(f.updates).toHaveLength(0);
 expect(f.mutations.filter(x=>x.path.endsWith('/editor-commit'))).toHaveLength(1);release();
 await page.getByRole('button',{name:'Ошибка обмена: Аглаонема Мария'}).click();await expect(page.locator('.catalog-error-detail:visible')).toContainText('Фотография отклонена');
});

test('@desktop @phone в каталоге обновляем сменяется ошибкой без изменения высоты строки',async({page},info)=>{
 const f=await fixture(page);
 let afterSave=false;
 let finished=false;
 const problems=[{variantId:10,variant:'D11',channel:'wb',message:'Фотография отклонена'},{variantId:11,variant:'D17',channel:'ozon',message:'Описание отклонено'}];
 await page.route('**/api/v1/admin/products/1/editor-commit',route=>{afterSave=true;return route.fallback()});
 await page.route('**/api/v1/admin/products/exchange-status',route=>route.fulfill({json:{products:afterSave?[{
   productId:1,pending:!finished,pendingChannels:finished?[]:['wb'],errors:finished?problems:[]
 }]:[]}}));
 await open(page);
 const editor=await edit(page);
 await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Фоновая отправка');
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 const row=page.locator('table.products tr').filter({has:page.getByRole('link',{name:f.products[0].name,exact:true})});
 const update=row.getByText('Обновляем',{exact:true});
 await expect(update).toBeVisible();
 await expect(row.getByRole('img',{name:'Wildberries обновляется'})).toBeVisible();
 finished=true;
 await expect(update).toHaveCount(0,{timeout:8000});
 const trigger=row.getByRole('button',{name:'Ошибка обмена: '+f.products[0].name});
 const details=row.locator('.catalog-error-detail');
 const height=()=>row.evaluate(node=>node.getBoundingClientRect().height);
 const before=await height();
 if(info.project.name==='desktop'){
   await trigger.hover();
   await expect(details).toBeVisible();
   await page.getByRole('heading',{name:'Список товаров',exact:true}).hover();
   await expect(details).toBeHidden();
   await trigger.focus();
   await expect(details).toBeVisible();
   await trigger.press('Escape');
   await expect(details).toBeHidden();
   await trigger.click();
 }else await trigger.tap();
 await expect(trigger).toHaveAttribute('aria-expanded','true');
 await expect(details).toContainText('Фотография отклонена');
 await expect(details).toContainText('Описание отклонено');
 expect(Math.abs(await height()-before)).toBeLessThan(1);
 const box=await details.boundingBox();
 expect(box!.x).toBeGreaterThanOrEqual(0);
 expect(box!.x+box!.width).toBeLessThanOrEqual(page.viewportSize()!.width);
 await page.getByRole('heading',{name:'Список товаров',exact:true}).click();
 await expect(details).toBeHidden();
 await expect(trigger).toHaveAttribute('aria-expanded','false');
});

test('@desktop @phone проверка заполненности и отказ WB показываются отдельно',async({page})=>{
 const f=await fixture(page);
 f.products[0].attributes.light='diffused';
 Object.assign(f.products[0],{connectedChannels:['flowwow','wb','wildberries']});
 await page.route('**/api/v1/admin/categories/2/attributes',route=>route.fulfill({json:{attributes:[{...schema[0],dataType:'multi_enum',required:true}]}}));
 await page.route('**/api/v1/admin/products/exchange-status',route=>route.fulfill({json:{products:[
   {productId:1,pending:false,errors:[{variantId:10,variant:'D11',channel:'wb',message:'Фотография отклонена'}]},
   {productId:2,pending:true,errors:[]},
 ]}}));
 await open(page);
 const row=page.locator('table.products tr').filter({has:page.getByRole('link',{name:'Аглаонема Мария',exact:true})});
 const error=row.getByRole('button',{name:'Ошибка обмена: Аглаонема Мария'});
 const details=row.locator('.catalog-error-detail');
 await expect(error).toHaveAttribute('aria-expanded','false');
 await expect(details).toBeHidden();
 const logo=row.getByRole('img',{name:'Flowwow'});
 await expect(logo).toBeVisible();
 await expect.poll(()=>logo.evaluate(el=>(el as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);
 await expect(row.getByRole('img',{name:'Wildberries'})).toHaveCount(1);
 await error.click();
 await expect(details).toBeVisible();
 await expect(details).toContainText('Wildberries · D11');
 await expect(details).toContainText('Фотография отклонена');
 await expect(row.getByRole('button',{name:'Рекомендации по заполнению'})).toHaveCount(0);
 const pending=page.locator('table.products tr').filter({has:page.getByRole('link',{name:'Хлорофитум',exact:true})});
 await expect(pending.getByRole('button',{name:/Ошибка обмена/})).toHaveCount(0);
 await expect(pending.getByRole('button',{name:'Рекомендации по заполнению'})).toHaveText('?');
 await expect(pending.getByRole('button',{name:'Добавьте описание'})).toHaveCount(0);
 await details.getByRole('button',{name:'Открыть обмен'}).click();
 const editor=page.locator('.editor-page');
 await expect(editor.getByRole('tab',{name:'Маркетплейсы'})).toHaveAttribute('aria-selected','true');
 const heading=editor.getByRole('heading',{name:'Flowwow',exact:true});
 await expect(heading).toBeVisible();
 await expect.poll(()=>heading.locator('img').evaluate(el=>(el as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);

});

for (const readOnly of [false, true]) {
 test(`@desktop @phone рекомендации по заполнению за знаком вопроса, ${readOnly ? 'только просмотр без Popover API' : 'переход к разделу'}`,async({page})=>{
  const f=await fixture(page);
  Object.assign(f.products[1],{image:'',careInstructions:''});
  if(readOnly){
   await page.addInitScript(()=>Object.defineProperty(HTMLElement.prototype,'showPopover',{value:undefined}));
   await page.route('**/api/v1/admin/dashboard',route=>route.fulfill({json:{user:owner.user,role:'manager',permissions:['dashboard.read','products.read'],dashboard:{products:2}}}));
  }
  await page.route('**/api/v1/admin/products/exchange-status',route=>route.fulfill({json:{products:[{productId:2,pending:false,errors:[{variantId:20,variant:'D11',channel:'wb',message:'Отказ WB'}]}]}}));
  await open(page);
  const row=page.locator('table.products tr').filter({has:page.getByText('Хлорофитум',{exact:true})});
  const help=row.getByRole('button',{name:'Рекомендации по заполнению'}), error=row.getByRole('button',{name:'Ошибка обмена: Хлорофитум'});
  const notice=row.locator('.catalog-notice-detail').filter({hasText:'Что заполнить'}), problem=row.locator('.catalog-error-detail');
  await expect(help).toHaveText('?');await expect(error).toHaveText('!');
  await expect(notice).toBeHidden();await expect(problem).toBeHidden();
  const height=await row.evaluate(el=>el.getBoundingClientRect().height);
  await error.click();await expect(problem).toBeVisible();await expect(problem).toContainText('Отказ WB');
  await help.click();await expect(problem).toBeHidden();await expect(notice).toBeVisible();
  expect(await row.evaluate(el=>el.getBoundingClientRect().height)).toBe(height);
  for(const name of ['Добавьте основное фото','Добавьте описание','Заполните рекомендации по уходу']){
    await expect(notice.getByText(name,{exact:true})).toBeVisible();
  }
  await help.press('Escape');await expect(notice).toBeHidden();
  await help.click();
  if(readOnly) {
    await expect(notice.getByRole('button')).toHaveCount(0);
    await page.getByRole('heading',{name:'Список товаров'}).click();await expect(notice).toBeHidden();
  } else {
    await notice.getByRole('button',{name:'Добавьте основное фото'}).click();
    await expect(page).toHaveURL(/[?&]product=2(?:&|$)/);
    await expect(page).toHaveURL(/[?&]tab=photos(?:&|$)/);
  }
 });
}

test('@desktop @phone D13 и D17 сохраняют собственные привязки и тексты площадок, пустой вариант остаётся пустым',async({page})=>{
 const f=await fixture(page);const sizes=f.variants.get(1)!;
 sizes[0].label='D13';sizes[0].attributes.pot_diameter_cm=13;
 sizes.push({...size(12,1,'D21'),externalIds:[],sabyId:''});
 const legacy=(name:string)=>({name:name+' D17',description:'Описание '+name+' D17'});
 const channel=(article:string, name:string)=>({enabled:true,mode:'link',article,existingId:article,category:{id:'101',name:'Растения'},...legacy(name)});
 f.plans.set(1,{variants:[{variantId:11,marketplace:{ozon:channel('oz-D17','Ozon'),wb:channel('wb-D17','WB')},flowwow:channel('flow-D17','Flowwow')}]});
 const links=Object.fromEntries(sizes.slice(0,2).map(row=>[row.id,{ozon:'oz-'+row.label,wb:'nm-'+row.id,flowwow:'flow-'+row.label}]));
 const articles=Object.fromEntries(sizes.slice(0,2).map(row=>[row.id,{ozon:'oz-'+row.label,wb:'wb-'+row.label}]));
 const sabyLinks=Object.fromEntries(sizes.slice(0,2).map(row=>[row.id,{id:row.sabyId,code:'X-'+row.label,name:'Самшит '+row.label,category:{id:'plants',name:'Растения'},folder:{id:row.label,name:'Горшки '+row.label}}]));
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{config:f.plans.get(1)||{variants:[]},links,articles,sabyLinks,publicationMode:'mock',publications:[],barcodes:{}}}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>{
   const q=new URL(route.request().url()).searchParams;
   if(q.get('channel')==='flowwow') return route.fulfill({json:{found:true,card:{externalIds:{offerId:q.get('article'),productId:'418'},card:{...(q.get('article')==='flow-D17'?legacy('Flowwow'):{}),channel:{category:{id:'101'}}}}}});
   return route.fulfill({json:{cards:{},errors:{}}});
 });
 await open(page);const e=await edit(page);const tab=(name:string)=>e.getByRole('tab',{name,exact:true}).click();
 await expect(e.getByLabel('Код товара в СБИС',{exact:true})).toHaveValue('X-D13');await tab('Маркетплейсы');
 for(const label of ['D13','D17']){
   await e.getByRole('button',{name:new RegExp('^'+label)}).click();
   await expect(e.getByLabel('Артикул Wildberries',{exact:true})).toHaveValue('wb-'+label);
   await expect(e.getByLabel('Артикул Ozon',{exact:true})).toHaveValue('oz-'+label);
   await expect(e.getByLabel('Артикул Flowwow',{exact:true})).toHaveValue('flow-'+label);
   await expect(e.getByRole('status',{name:'Карточка Flowwow найдена'})).toBeVisible();
   const title=e.getByLabel('Название Ozon и Wildberries',{exact:true}),description=e.getByLabel('Описание для маркетплейсов',{exact:true});
   if(label==='D13') {
     await title.fill('Общее название D13');
     await description.fill('Общее описание D13');
     await e.getByLabel('Название Flowwow',{exact:true}).fill('Фикус в подарок D13');
   } else {
     await expect(title).toHaveAttribute('placeholder','На площадках разные названия');
     await expect(description).toHaveAttribute('placeholder','На площадках разные описания');
   }
 }
 await tab('Товар');await expect(e.getByLabel('Код товара в СБИС',{exact:true})).toHaveValue('X-D17');
 await e.getByRole('button',{name:/^D21/}).click();await expect(e.getByText('Связь СБИС:',{exact:false})).toHaveCount(0);await tab('Маркетплейсы');
 for(const channel of ['Ozon','Wildberries','Flowwow'])await expect(e.getByLabel('Артикул '+channel,{exact:true})).toHaveValue('');
 await saveEditor(e);
 const commits=f.mutations.filter(row=>row.method==='POST' && row.path.endsWith('/editor-commit'));
 expect(commits).toHaveLength(1);
 const saved=commits[0].body.config.variants;
 for(const [id,label] of [[10,'D13'],[11,'D17']] as const){
   const variant=saved.find((row:any)=>row.variantId===id);
   expect(variant.saby.existingCode).toBe('X-'+label);
   for(const [key,name] of [['ozon','Ozon'],['wb','WB'],['flowwow','Flowwow']] as const){
     const ch=key==='flowwow'?variant.flowwow:variant.marketplace[key];
     const article=(key==='flowwow'?'flow':key==='ozon'?'oz':'wb')+'-'+label;
     const texts=label==='D17'?legacy(name):{name:key==='flowwow'?'Фикус в подарок D13':'Общее название D13',description:'Общее описание D13'};
     expect(ch).toMatchObject({article,...texts});
   }
 }
 await e.getByRole('button',{name:/^D13/}).click();
 await expect(e.getByLabel('Название Ozon и Wildberries',{exact:true})).toHaveValue('Общее название D13');
 expect(saved.find((row:any)=>row.variantId===12).marketplace.wb.enabled).toBe(false);expect(saved.find((row:any)=>row.variantId===12).saby.existingCode).toBe('');
});

test('@desktop @phone повтор обмена обновляет только выбранную связанную карточку СБИС', async ({page}) => {
 const f = await fixture(page);
 const writes: Array<{method: string; body: unknown}> = [];
 const planPath = '**/api/v1/admin/products/1/editor-plan';
 const retryPath = '**/api/v1/admin/products/1/editor-publications/saby/retry';
 const waiting = 'Подтверждение подготовленного сохранения СБИС не совпало. Запрос не отправлен.';
 const synced = 'СБИС подтвердил изменения карточки.';
 await page.route(planPath, route => route.fulfill({json: {
   config: {variants: []}, links: {}, articles: {}, barcodes: {}, publicationMode: 'live',
   sabyLinks: {10: {id: '4022', code: 'X-4022', name: 'Связанная карточка D11'}},
   publications: [
     {variantId: 10, channel: 'saby', externalIds: {productId: '4022'}, status: writes.length ? 'synced' : 'needs_attention', message: writes.length ? synced : waiting},
     {variantId: 10, channel: 'wb', status: 'needs_attention', message: 'Проверить цену Wildberries'},
   ],
 }}));
 await page.route(retryPath, route => {
   writes.push({method: route.request().method(), body: route.request().postDataJSON()});
   return route.fulfill({json: {ok: true}});
 });
 await open(page);
 const editor = await edit(page);
 await editor.getByRole('tab', {name: 'Маркетплейсы', exact: true}).click();
 const retry = editor.getByRole('button', {name: 'Повторить обмен с СБИС', exact: true});
 await expect(editor.getByText(waiting, {exact: false})).toBeVisible();
 await retry.click();
 await expect(editor.getByText(synced, {exact: false})).toBeVisible();
 await expect(retry).toHaveCount(0);
 await expect(editor.getByText('Проверить цену Wildberries', {exact: false})).toBeVisible();
 expect(writes).toEqual([{method: 'POST', body: {variantId: 10}}]);
 expect(f.mutations).toEqual([]);
});

async function linkedSabyPriceFixture(page: Page) {
 const f = await fixture(page);
 const proposal = {id: 22, variantId: 10, channel: 'saby', targetId: 'X-4022', priceMinor: 149000,
   expectedSitePriceMinor: 149000, status: 'draft', message: '', executionMode: 'live',
   fingerprint: 'price-22', canApprove: true, canRetry: false, blockReason: ''};
 await page.route('**/api/v1/admin/products/1/editor-plan', route => route.fulfill({json: {
   config: f.plans.get(1) || {variants: []}, links: {}, articles: {}, barcodes: {}, publicationMode: 'live', publications: [],
   sabyLinks: {10: {id: '4022', code: 'X-4022', name: 'D11'}, 11: {id: '4023', code: 'X-4023', name: 'D17'}},
 }}));
 return {f, proposal};
}

test('@desktop @phone сохранение цены на сайте запускает обмен с СБИС для выбранного размера', async ({page}) => {
 const {f, proposal} = await linkedSabyPriceFixture(page);
 let confirmed = false;
 await page.route('**/api/v1/admin/products/1/editor-prices', route => {
   const saved = f.mutations.some(row => row.path.endsWith('/editor-commit'));
   const current = saved ? {...proposal, priceMinor: 159050, expectedSitePriceMinor: 159050,
     status: confirmed ? 'synced' : 'queued', canApprove: false} : proposal;
   return route.fulfill({json: {prices: [current], publicationMode: 'live'}});
 });
 await page.goto('/admin?section=products&product=1');
 const editor = page.locator('.editor-page');
 const panel = editor.getByRole('region', {name: 'СБИС', exact: true});
 await expect(panel.getByText(/будет отправлена в СБИС при сохранении карточки/)).toBeVisible({timeout:15000});
 await expect(panel.getByRole('button', {name: /Отправить .* в СБИС/})).toHaveCount(0);
 await editor.getByLabel('Цена на сайте, ₽ *', {exact: true}).fill('1590.50');
 await editor.getByRole('button', {name:'Сохранить', exact:true}).click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте', {timeout:15000});
 await page.goto('/admin?section=products&product=1');
 await expect(panel.getByText(/1\s?590,50\s?₽ отправляется в СБИС/)).toBeVisible({timeout:15000});
 const commits = f.mutations.filter(row => row.path.endsWith('/editor-commit'));
 expect(commits).toHaveLength(1);
 expect(commits[0].body.product.variants).toEqual(expect.arrayContaining([expect.objectContaining({id: 10, priceMinor: 159050})]));
 expect(f.mutations.filter(row => row.path.includes('/editor-prices/'))).toEqual([]);
 confirmed = true;
 await expect(panel.getByText(/СБИС подтвердил цену 1\s?590,50\s?₽/)).toBeVisible({timeout: 10000});
 await editor.getByRole('button', {name: /^D17/}).click();
 await expect(panel.getByText(/СБИС подтвердил цену/)).toHaveCount(0);
});

test('@desktop ошибка цены СБИС показывает причину и действие для повторной сверки', async ({page}) => {
 const {f, proposal} = await linkedSabyPriceFixture(page);
 const attention = {...proposal, status: 'needs_attention', message: 'СБИС не подтвердил цену',
   canApprove: false, canRetry: true};
 let retried = false;
 await page.route('**/api/v1/admin/products/1/editor-prices', route =>
   route.fulfill({json: {prices: [retried ? {...attention, status: 'synced', canRetry: false} : attention]}}));
 const writes: unknown[] = [];
 await page.route('**/api/v1/admin/products/1/editor-prices/22/retry', route => {
   retried = true;
   writes.push({method: route.request().method(), body: route.request().postDataJSON()});
   return route.fulfill({json: {...attention, status: 'queued', canRetry: false, message: ''}});
 });
 await page.goto('/admin?section=products&product=1');
 const editor = page.locator('.editor-page');
 const panel = editor.getByRole('region', {name:'СБИС', exact:true});
 await expect(panel.getByText('СБИС не подтвердил цену')).toBeVisible({timeout:15000});
 await panel.getByRole('button', {name: 'Проверить цену в СБИС'}).click();
 await expect(panel.getByText(/СБИС подтвердил цену/)).toBeVisible();
 expect(writes).toEqual([{method:'POST', body:{fingerprint:'price-22'}}]);
 expect(f.mutations).toEqual([]);
});

test('@desktop @phone точный код СБИС подставляет данные только своего варианта',async({page})=>{
 const f=await fixture(page);const rows=f.variants.get(1)!;rows[0].label='D13';rows[0].attributes.pot_diameter_cm=13;
 rows.forEach(v=>{v.sabyId='';v.externalIds=[]});let release!:()=>void;const held=new Promise<void>(resolve=>{release=resolve});let first=true,started=false;
 const candidate=(code:string)=>({id:'saby-'+code,code,name:'Самшит '+code,missing:false,category:{id:'cat-'+code,name:'Категория '+code},folder:{id:'folder-'+code,name:'Раздел '+code}});
 await page.route('**/api/v1/admin/saby/link-candidates?*',async route=>{
   const code=new URL(route.request().url()).searchParams.get('q')!;
   if(code==='X13'&&first){first=false;started=true;await held}
   return route.fulfill({json:{candidates:code==='X404'?[]:[candidate(code)]}});
 });
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>{
   const config=f.plans.get(1)||{variants:[]};
   return route.fulfill({json:{config,links:{},articles:{},sabyLinks:Object.fromEntries(config.variants.filter((r:any)=>r.saby.existingCode).map((r:any)=>[r.variantId,candidate(r.saby.existingCode)])),publicationMode:'mock',publications:[],barcodes:{}}});});
 await open(page);const e=await edit(page);const code=e.getByLabel('Код товара в СБИС',{exact:true});const mode=e.getByRole('button',{name:'Уже создан в СБИС',exact:true});const category=e.getByLabel('Категория в СБИС',{exact:true});const folder=e.getByLabel('Раздел в СБИС',{exact:true});
 await mode.click();await code.fill('Х13');await expect.poll(()=>started).toBe(true);
 await e.getByRole('button',{name:/^D17/}).click();await mode.click();await code.fill('X404');await expect(e.getByRole('status').filter({hasText:'Код не найден'})).toBeVisible();
 await expect(category).toHaveValue('');await expect(folder).toHaveValue('');
 await code.fill('X17');await expect(e.getByText('Самшит X17 · Связь применится при сохранении.')).toBeVisible();
 await expect(category).toHaveValue('Категория X17');await expect(folder).toHaveValue('Раздел X17');release();
 await expect(code).toHaveValue('X17');await expect(category).toHaveValue('Категория X17');
 await e.getByRole('button',{name:/^D13/}).click();await expect(code).toHaveValue('X13');await expect(category).toHaveValue('Категория X13');await expect(folder).toHaveValue('Раздел X13');
 await saveEditor(e);await expect(e.getByText('Самшит X13',{exact:true})).toBeVisible();await expect(folder).toHaveValue('Раздел X13');
 await e.getByRole('button',{name:/^D17/}).click();await expect(e.getByText('Самшит X17',{exact:true})).toBeVisible();await expect(code).toHaveValue('X17');
});

test('@desktop @phone медленная загрузка настроек и одно сохранение после ошибки',async({page})=>{
 const f=await fixture(page);
 let release!:()=>void;
 const loading=new Promise<void>(resolve=>{release=resolve});
 let reads=0;
 await page.route('**/api/v1/admin/products/1/editor-plan',async route=>{
   if (++reads===1) {await loading;return route.fulfill({status:400,json:{error:'Ошибка загрузки'}});}
   return route.fallback();
 });
 await open(page);
 await page.getByRole('link',{name:'Аглаонема Мария',exact:true}).click();
 const editor=page.locator('.editor-page');
 const save=editor.getByRole('button',{name:'Сохранить',exact:true});
 await expect.poll(()=>reads).toBe(1);
 await editor.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1200.01');
 await expect(save).toBeDisabled();
 release();
 await expect(editor.getByRole('alert')).toContainText('Не удалось загрузить настройки площадок');
 await save.click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 expect(f.calls.filter(path=>path.endsWith('/editor-price-preview'))).toHaveLength(1);
 expect(f.mutations.filter(row=>row.path.endsWith('/editor-commit'))).toHaveLength(1);
});

test('@desktop @phone одно сохранение проверяет цену и отправляет выбранный вариант',async({page})=>{
 const f=await fixture(page);const previews:any[]=[];
 await page.route('**/api/v1/admin/products/1/editor-price-preview',route=>{
   previews.push(route.request().postDataJSON());
   return route.fulfill({json:{prices:[{variantId:11,channel:'wb',previousMinor:234000,nextMinor:241000},{variantId:11,channel:'ozon',previousMinor:169000,nextMinor:175000}],warnings:['Flowwow: тариф не задан, цена останется прежней.'],fingerprint:'approval-11'}});
 });
 await open(page);const e=await edit(page);await e.getByRole('button',{name:/^D17/}).click();
 const price=e.getByLabel('Цена на сайте, ₽ *',{exact:true});await price.fill('1750');await e.getByLabel('Длина летней упаковки, см',{exact:true}).fill('30');
 const save=e.getByRole('button',{name:'Сохранить',exact:true});await save.click();
 const d=page.getByRole('dialog',{name:'Изменение цен продавца'});
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 await edit(page);
 await expect.poll(()=>f.mutations.filter(x=>x.path.endsWith('/editor-commit')).length).toBe(1);const command=f.mutations.find(x=>x.path.endsWith('/editor-commit'))?.body;
 expect(command.priceApproval).toBe('approval-11');expect(previews).toEqual(Array(1).fill({variants:[{variantId:11,sitePriceMinor:175000,excludedChannels:[],attributes:{package_length_cm:30}}]}));
 await saveEditor(e);expect(previews).toHaveLength(1);await expect(d).toHaveCount(0);
});

test('@desktop @phone скидка WB сохраняется при включённых автоценах Ozon и Flowwow',async({page})=>{
 const f=await fixture(page);
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{config:{variants:[]},links:{11:{wb:'123456'}},articles:{11:{wb:'товар-D17'}},publications:[],publicationMode:'mock',barcodes:{}}}));
 await open(page);const editor=await edit(page);await editor.getByRole('button',{name:/^D17/}).click();
 const channels=editor.getByRole('group',{name:'Автоматически обновлять цену'});
 await channels.getByLabel('Wildberries',{exact:true}).uncheck();
 await expect(channels.getByLabel('Ozon',{exact:true})).toBeChecked();
 await expect(channels.getByLabel('Flowwow',{exact:true})).toBeChecked();
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 expect(f.calls.filter(path=>path.endsWith('/editor-price-preview'))).toHaveLength(0);
 expect(f.mutations.find(row=>row.path.endsWith('/editor-commit'))?.body.config.variants.find((v:{variantId:number})=>v.variantId===11).priceSyncExcluded).toEqual(['wb']);
});

for (const scenario of ['выше расчёта', 'ниже ручной цены', 'не установлена', 'совпадает', 'временно недоступна'] as const) {
 test(`@desktop @phone сохранение описания, когда цена Wildberries ${scenario}`, async ({page}) => {
  const f = await fixture(page);
  await page.route('**/api/v1/admin/products/1/editor-plan', route => route.fulfill({json:{
    config:{variants:[]},links:{11:{wb:'123456'}},articles:{11:{wb:'товар-D17'}},
    publications:[],publicationMode:'mock',barcodes:{},
  }}));
  const requests: unknown[] = [];
  const previous = scenario === 'не установлена' ? 0 : scenario === 'выше расчёта' ? 350000 : 200000;
  const next = 250000;
  const different = scenario === 'выше расчёта' || scenario === 'ниже ручной цены' || scenario === 'не установлена';
  const unavailable = scenario === 'временно недоступна';
  await page.route('**/api/v1/admin/products/1/editor-price-preview', route => {
   requests.push(route.request().postDataJSON());
   return route.fulfill({json:{
    prices:different ? [{variantId:11,channel:'wb',previousMinor:previous,nextMinor:next}] : [],
    fingerprint:different ? 'approved-D17' : '',
    warnings:unavailable ? ['Wildberries: цену продавца проверить не удалось. Цена не отправлена.'] : [],
   }});
  });
  await open(page);
  const editor = await edit(page);
  await editor.getByRole('button',{name:/^D17/}).click();
  const manual = scenario === 'ниже ручной цены';
  if (manual) {
    await editor.getByRole('group',{name:'Автоматически обновлять цену'}).getByLabel('Wildberries',{exact:true}).uncheck();
    await editor.getByRole('button',{name:'Вручную',exact:true}).click();
    await editor.getByLabel('Цена Wildberries, ₽',{exact:true}).fill('2500');
    await editor.getByRole('button',{name:'Вручную',exact:true}).click();
  }
  const description = editor.getByRole('textbox',{name:'О растении',exact:true});
  await description.fill('Исправленное описание');
  const save = editor.getByRole('button',{name:'Сохранить',exact:true});
  await save.click();
  const dialog = page.getByRole('dialog',{name:'Изменение цен продавца'});
  await expect(dialog).toHaveCount(0);
  const notice = page.locator('.catalog-action-notice');
  await expect(notice).toContainText('Сохранено на сайте');
  if (unavailable) await expect(notice).toContainText('цену продавца проверить не удалось');
  expect(requests).toEqual(Array(1).fill({variants:[{
    variantId:11,sitePriceMinor:149000,excludedChannels:manual ? ["ozon","flowwow"] : [],checkWBPrice:true,...(manual && {wbPriceMinor:250000}),
  }]}));
  const commits = f.mutations.filter(row => row.path.endsWith('/editor-commit'));
  expect(commits).toHaveLength(1);
  expect(commits[0].body.priceApproval).toBe(different ? 'approved-D17' : undefined);
  expect(commits[0].body.product.description).toBe('Исправленное описание');
  expect(commits[0].body.product.variants?.some((v:{priceMinor?:number})=>v.priceMinor !== undefined) ?? false).toBe(false);
  if (manual) expect(commits[0].body.config.variants.find((v:{variantId:number})=>v.variantId===11)).toMatchObject({wbPrice:'2500',priceMode:'manual'});
 });
}

test('@desktop @phone объединение карточек с разными видами сохраняет поля размеров и отделяет архив',async({page})=>{
 const f=await fixture(page,{total:3,role:'manager'});const target=f.products[0],source=f.products[1];f.products[2].status='archived';
 const rows=f.variants.get(1)!;rows.splice(1);const others=f.variants.get(2)!;
 others[0].label='D17';others[0].attributes.pot_diameter_cm=17;others[1].archived=true;source.description='Описание D17';let confirmed:any;
 await page.route('**/api/v1/admin/products/merge-published/preview',async route=>{
   expect(route.request().postDataJSON()).toMatchObject({mergeCards:true,targetProductId:1,sourceProductIds:[2],expectedSkus:['10','20']});
   return route.fulfill({json:{ready:true,blockers:[],identityWarning:'Виды растений различаются',targetRevision:'a',sourceRevision:'b'}});
 });
 await page.route('**/api/v1/admin/products/merge-published',async route=>{
   confirmed=route.request().postDataJSON();
   rows.push({...others[0],productId:1,contentOverrides:{name:source.name,description:source.description,passport:{watering:'Уход D17'}}} as any);
   others.shift();source.status='archived';target.editorRevision++;return route.fulfill({json:{ok:true}});
 });
 await open(page);const e=await edit(page);await e.getByRole('button',{name:'Объединить с карточкой'}).click();
 const d=page.getByRole('dialog',{name:'Объединить карточки'});const search=d.getByRole('combobox',{name:'Какую карточку добавить'});
 await search.fill('Растение 3');await expect(d.getByRole('option')).toHaveCount(0);await search.fill('Хлорофитум');await d.getByRole('option',{name:/Хлорофитум/}).click();
 await expect(d.getByText('Перейдут в основную карточку · D17')).toBeVisible();const go=d.getByRole('button',{name:'Объединить',exact:true});await expect(go).toBeDisabled();await d.getByRole('checkbox').check();await go.click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Карточки объединены');await expect(page.getByRole('link',{name:'Хлорофитум',exact:true})).toHaveCount(0);
 expect(confirmed).toMatchObject({identityConfirmation:'Виды растений различаются',targetRevision:'a',sourceRevision:'b'});
 await edit(page);const name=e.getByLabel('Название товара *',{exact:true});const desc=e.getByRole('textbox',{name:'О растении',exact:true});
 await e.getByRole('button',{name:/^D17/}).click();await expect(name).toHaveValue(source.name);await expect(desc).toHaveValue('Описание D17');await desc.fill('Правка D17');
 await e.getByRole('button',{name:/^D11/}).click();await expect(name).toHaveValue(target.name);await expect(desc).toHaveValue('Описание растения');await saveEditor(e);await e.getByRole('button',{name:/^D17/}).click();await expect(desc).toHaveValue('Правка D17');expect(target.description).toBe('Описание растения');
});

test('@desktop две выделенные карточки позволяют поменять основную и исходную без перезаписи контента',async({page})=>{
 const f=await fixture(page,{role:'manager'});const previews:number[]=[];
 await page.route('**/api/v1/admin/products/merge-published/preview',route=>{
   previews.push(route.request().postDataJSON().targetProductId);
   return route.fulfill({json:{ready:true,blockers:[],targetRevision:'a',sourceRevision:'b'}});
 });
 await open(page);await page.getByLabel('Выбрать товары на странице').check();await page.getByRole('button',{name:'Объединить карточки'}).click();
 const d=page.getByRole('dialog',{name:'Объединить карточки'});await expect(d.getByRole('button',{name:'Объединить',exact:true})).toBeEnabled();
 const first=previews[0];await d.getByRole('button',{name:'Поменять местами'}).click();await expect(d.getByRole('button',{name:'Объединить',exact:true})).toBeEnabled();
 expect(previews).toEqual([first,first===1?2:1]);
 await d.getByRole('button',{name:'Отмена'}).click();expect(f.mutations).toHaveLength(0);
});

test('@desktop article lookup separates missing, refused and incomplete remote results',async({page})=>{
 const f=await fixture(page);await open(page);const editor=await edit(page);
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>{
   const q=new URL(route.request().url()).searchParams;
   if(!q.has('article'))return route.fulfill({json:{cards:{},errors:{}}});
   expect(q.get('variantId')).toBe('10');
   if(q.get('article')==='missing')return route.fulfill({json:{found:false,card:null}});
   if(q.get('article')==='broken')return route.fulfill({json:{found:true,card:{}}});
   return route.fulfill({status:502,json:{error:'Неоднозначная связь'}});
 });
 await editor.getByRole('tab',{name:'Маркетплейсы'}).click();
 const fw=editor.getByLabel('Артикул Flowwow',{exact:true});
 await expect(editor.getByText('Подкатегория Flowwow',{exact:true})).toBeHidden();
 await fw.fill('missing');
 await expect(editor.getByText('Новая',{exact:true})).toBeVisible();
 await expect(editor.getByLabel('Подкатегория Flowwow',{exact:true})).toBeVisible();
 await fw.fill('ambiguous');
 await expect(editor.getByText('Неоднозначная связь',{exact:false})).toBeVisible();
 await expect(editor.getByText('Новая',{exact:true})).toBeHidden();
 await fw.fill('broken');
 await expect(editor.getByText(/Площадка вернула неполную карточку/)).toBeVisible();
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 expect(f.mutations.filter(m=>m.path.endsWith('/editor-commit'))).toHaveLength(0);
 await fw.fill('');
 await expect(editor.getByLabel('Подкатегория Flowwow',{exact:true})).toBeHidden();
 await saveEditor(editor);
});

test('@desktop @phone архивный размер со старой ценой и черновиком не участвует в сохранении',async({page})=>{
 const f=await fixture(page);
 const archived=f.variants.get(1)![1];
 archived.archived=true;
 const archiveURL='https://gallery.example.test/assets/hero-monstera.webp?archive-only';
 f.media.push({id:9901,productId:1,variantId:archived.id,primary:true,sortOrder:0,url:archiveURL});
 // Current API explicitly distinguishes the shared (null) and variant owners.
 await page.route('**/api/v1/admin/products/1/media',route=>route.fulfill({json:{media:f.media.filter(x=>x.productId===1).map(x=>({...x,variantId:x.variantId??null}))}}));
 await open(page);
 const editor=await edit(page);
 await expect(editor.getByText('Архив размеров',{exact:true})).toHaveCount(0);
 await expect(editor.getByRole('button',{name:/^D17/})).toHaveCount(0);
 await expect(editor.locator('img[src*="archive-only"]')).toHaveCount(0);
 expect(f.calls).not.toContain('/api/v1/admin/variants/'+archived.id+'/media');
 await page.evaluate(id=>{
   const key='ficusin:product-edit-draft:v2:1:1';
   const draft=JSON.parse(localStorage.getItem(key)!);
   const item=draft.variants.find((row:{serverId:number})=>row.serverId===id);
   Object.assign(item,{price:'',label:'Архив из старого черновика',removePending:true});
   localStorage.setItem(key,JSON.stringify(draft));
 },archived.id);
 await page.reload();
 const save=editor.getByRole('button',{name:'Сохранить',exact:true});
 await expect(save).toBeEnabled();
 await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Только рабочая карточка');
 await save.click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 const command=f.mutations.find(row=>row.path.endsWith('/editor-commit'))?.body;
 expect(command.product.description).toBe('Только рабочая карточка');
 expect(command.remove).not.toContain(archived.id);
 for(const row of command.product.variants||[]) expect(row.id).not.toBe(archived.id);
 for(const row of [...command.galleries,...command.config.variants]) expect(row.variantId).not.toBe(archived.id);
 expect(f.calls.filter(path=>path.endsWith('/editor-price-preview'))).toHaveLength(0);
});

test('@desktop cleared linked articles stay empty after saving and reopening',async({page})=>{
 const f=await fixture(page);
 const links={10:{ozon:'oz-old',wb:'903',flowwow:'704'}};
 const articles={10:{ozon:'oz-old',wb:'wb-old'}};
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{config:f.plans.get(1)||{variants:[]},links,articles,publicationMode:'mock',publications:[],barcodes:{}}}));
 await open(page);let editor=await edit(page);
 await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 for(const [name,value] of [['Ozon','oz-old'],['Wildberries','wb-old'],['Flowwow','704']]){
   const field=editor.getByLabel('Артикул '+name,{exact:true});
   await expect(field).toHaveValue(value);await field.fill('');
 }
 await saveEditor(editor);
 const v=f.plans.get(1).variants.find((x:any)=>x.variantId===10);
 for(const ch of [v.marketplace.ozon,v.marketplace.wb,v.flowwow]) expect(ch).toMatchObject({publicationPaused:true,enabled:false,article:''});
 await open(page);editor=await edit(page);await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 for(const name of ['Ozon','Wildberries','Flowwow']) await expect(editor.getByLabel('Артикул '+name,{exact:true})).toHaveValue('');
});

test('@desktop @phone менеджер видит оба артикула D17 и сам выбирает проверенную карточку Ozon',async({page})=>{
 test.setTimeout(60_000);
 const f=await fixture(page,{role:'manager'});
 const rows=f.variants.get(1)!;
 rows[0].label='D17';rows[0].attributes.pot_diameter_cm=17;rows[1].label='D13';rows[1].attributes.pot_diameter_cm=13;
 const links:Record<string,{ozon:string}>={[rows[0].id]:{ozon:'!ambiguous'},[rows[1].id]:{ozon:'самшит 25'}};
 const offers=['самшит','Самшит Харланда'];
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{config:f.plans.get(1)||{variants:[]},links,articleCandidates:{[rows[0].id]:{ozon:offers}},publications:[],barcodes:{},publicationMode:'mock'}}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>{
   const q=new URL(route.request().url()).searchParams;
   if(!q.has('article'))return route.fulfill({json:{cards:{},errors:{}}});
   expect(q.get('variantId')).toBe(String(rows[0].id));
   const offerId=q.get('article');
   return route.fulfill({json:offerId===offers[1]?{found:true,card:{externalIds:{productId:'851',offerId},card:{name:'Самшит',description:'D17',marketplace:{},channel:{category:{id:'10',name:'Растения'},attributes:{}}}}}:{found:false,card:null}});
 });
 await open(page);const e=await edit(page);
 await e.getByRole('tab',{name:'Маркетплейсы'}).click();
 const input=e.getByLabel('Артикул Ozon',{exact:true});
 await expect(input).toHaveValue('');
 for(const offer of offers)await expect(e.getByRole('button',{name:offer,exact:true})).toBeVisible();
 await e.getByRole('button',{name:/^D13/}).click();await expect(input).toHaveValue('самшит 25');
 await expect(e.getByRole('button',{name:offers[1],exact:true})).toHaveCount(0);
 await e.getByRole('button',{name:/^D17/}).click();
 await input.fill('Неизвестный');await expect(e.getByText('Не найден',{exact:true})).toBeVisible();
 const create=e.getByRole('button',{name:'Создать по этому артикулу'});
 await expect(create).toBeVisible();
 await create.click();await expect(e.getByText('Новая',{exact:true})).toBeVisible();await expect(create).toHaveCount(0);
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(e.getByText(/Категория Ozon/).last()).toBeVisible();
 expect(f.mutations.filter(m=>m.path.endsWith('/editor-commit'))).toHaveLength(0);
 await e.getByRole('button',{name:offers[1],exact:true}).click();
 await expect(e.getByRole('status',{name:'Карточка Ozon найдена'})).toBeVisible();
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(e).toHaveCount(0,{timeout:15000});
 const saved=f.plans.get(1).variants;
 expect(saved.find((v:any)=>v.variantId===rows[0].id).articleSelections).toEqual({ozon:'id:851'});
 expect(saved.find((v:any)=>v.variantId===rows[0].id).marketplace.ozon).toMatchObject({article:offers[1],existingId:'id:851',mode:'link',replaceLink:true});
 expect(saved.find((v:any)=>v.variantId===rows[1].id).marketplace.ozon.article).toBe('самшит 25');
});

for(const source of ['план','черновик'] as const) test('@desktop старый '+source+' D17 не выбирает артикул при сохранении сайта',async({page})=>{
 const f=await fixture(page,{role:'manager'}), id=f.variants.get(1)![0].id;
 const offers=['самшит','Самшит Харланда'];
 const stale={mode:'link',enabled:true,article:offers[0],linkedArticle:offers[0],existingId:'id:850',replaceLink:true,articleCheck:'found',updateLinkedContent:true};
 let savedMarketplace:any;
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
   config:{variants:savedMarketplace?[{variantId:id,marketplace:savedMarketplace}]:[]},links:{[id]:{ozon:'!ambiguous',wb:'100'}},
   articleCandidates:{[id]:{ozon:offers}},publications:[],barcodes:{},publicationMode:'mock'}}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>route.fulfill({json:{
   cards:{},errors:{ozon:'Найдено несколько связей. Уточните соответствие карточки.',wb:'Сервис временно недоступен'}}}));
 await open(page);const e=await edit(page);
 const stored=await page.evaluate(({id,stale,source})=>{
   const key='ficusin:product-edit-draft:v2:1:1';
   const draft=JSON.parse(localStorage.getItem(key)!);
   const row=draft.variants.find((v:{serverId:number})=>v.serverId===id);
   Object.assign(row.marketplace.ozon,stale);
   row.marketplaceInitialized=true;
   if(source==='черновик')localStorage.setItem(key,JSON.stringify(draft));else localStorage.removeItem(key);
   return row.marketplace;
 },{id,stale,source});
 if(source==='план')savedMarketplace=stored;
 await page.reload();await e.getByRole('tab',{name:'Маркетплейсы'}).click();
 const input=e.getByLabel('Артикул Ozon',{exact:true});
 await expect(input).toBeEnabled();await expect(input).toHaveValue('');
 for(const offer of offers)await expect(e.getByRole('button',{name:offer,exact:true})).toBeVisible();
 await expect(e.getByText(/Wildberries: Сервис временно недоступен/)).toBeVisible();
 await expect(e.getByText(/Уточните соответствие карточки/)).toHaveCount(0);
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(e).toHaveCount(0,{timeout:15000});
 const v=f.plans.get(1).variants.find((v:any)=>v.variantId===id);
 expect(v.articleSelections).toEqual({});
 expect(v.marketplace.ozon).toMatchObject({article:'',existingId:'',enabled:false,replaceLink:false});
});

test('@desktop карточка только с архивными размерами позволяет начать новый размер без цен и фото архива',async({page})=>{
 const f=await fixture(page);
 for(const row of f.variants.get(1)!)row.archived=true;
 f.media.push({id:9902,productId:1,variantId:11,primary:true,sortOrder:0,url:'https://gallery.example.test/assets/hero-monstera.webp?archive-only'});
 // The previous API returned an aggregate gallery without ownership metadata.
 await page.route('**/api/v1/admin/products/1/media',route=>route.fulfill({json:{media:f.media.filter(x=>x.productId===1).map(({variantId,...photo})=>photo)}}));
 await open(page);
 await page.getByRole('link',{name:'Аглаонема Мария',exact:true}).click();
 const editor=page.locator('.editor-page');
 await expect(editor.getByText('У товара нет рабочих вариантов.')).toBeVisible();
 await expect(editor.getByText('Архив размеров')).toHaveCount(0);
 await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toHaveCount(0);
 expect(f.calls).not.toContain('/api/v1/admin/procurement/pricing/preview');
 expect(f.calls).not.toContain('/api/v1/admin/products/1/marketplace-cards');
 // Reading the old ownership endpoint is required to exclude its photos.
 expect(f.calls).toContain('/api/v1/admin/variants/11/media');
 await editor.getByRole('button',{name:'Добавить вариант',exact:true}).click();
 await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
 await expect(editor.getByRole('button',{name:/^D17/})).toHaveCount(0);
 await expect(editor.locator('img[src*="archive-only"]')).toHaveCount(0);
 expect(f.mutations).toHaveLength(0);
});

for (const fresh of [false,true]) test(`@desktop обязательные поля Flowwow до сохранения ${fresh?'нового товара':'изменений'}`,async({page})=>{
  const f=await fixture(page);
  await page.route(/\/(marketplace-cards|catalog-editor\/article)\?/,route=>route.fulfill({json:new URL(route.request().url()).searchParams.has('article')?{found:false,card:null}:{cards:{},errors:{}}}));
  await page.route('**/flowwow/references?*',route=>route.fulfill({json:new URL(route.request().url()).searchParams.get('kind')==='categories'
    ?{data:[{name:'Растения',subCategories:[{subCategoryId:14,name:'Фикус'}]}]}
    :{data:[{field:'origin',name:'Происхождение',type:'text',required:true},{field:'stock',name:'Остаток',type:'decimal',required:true}]}}));
  await page.route('**/flowwow/price-quote?*',route=>route.fulfill({json:{priceMinor:180000}}));
  await open(page);
  let editor=page.locator('.editor-page');
  if(fresh){
    await page.getByRole('button',{name:'Добавить товар',exact:true}).click();
    await editor.getByLabel('Название товара *',{exact:true}).fill('Новый фикус');
    await chooseCategory(editor);await sabyFields(editor);
    await editor.getByLabel('Диаметр горшка',{exact:true}).fill('12');
    await editor.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1500');
  } else editor=await edit(page);
  await editor.getByRole('tab',{name:'Маркетплейсы'}).click();
  const fw=editor.getByRole('region',{name:'Flowwow',exact:true});
  await fw.getByLabel('Артикул Flowwow',{exact:true}).fill('881100002222');
  await fw.getByRole('combobox',{name:'Подкатегория Flowwow',exact:true}).fill('Фикус');
  await fw.getByRole('option',{name:'Растения / Фикус',exact:true}).click();
  await editor.getByRole('tab',{name:'Товар',exact:true}).click();
  const save=editor.getByRole('button',{name:fresh?'Создать товар':'Сохранить',exact:true});
  await save.click();
  await expect(editor.getByRole('alert').filter({hasText:'Происхождение'})).toContainText('Flowwow');
  expect(f.mutations.filter(m=>m.path.endsWith('/editor-commit')||m.path==='/api/v1/admin/products')).toHaveLength(0);
  await editor.getByRole('tab',{name:'Маркетплейсы'}).click();
  await fw.getByLabel('Происхождение *',{exact:true}).fill('Россия');
  if(fresh){
    await save.click();
    await expect(editor.getByRole('alert').filter({hasText:'Фотография'})).toBeVisible();
    expect(f.creations.size).toBe(0);
    await editor.getByRole('tab',{name:'Товар',exact:true}).click();
    await editor.locator('input[type=file]').setInputFiles({name:'plant.png',mimeType:'image/png',buffer:Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=','base64')});
    await save.click();await expectCreated(page,1001);
  } else await saveEditor(editor);
  expect(f.mutations.find(m=>m.path.endsWith('/editor-commit'))?.body.config.variants[0].flowwow.attributes.origin).toBe('Россия');
});

test('@desktop found Flowwow article restores its texts and category fields',async({page})=>{
 const f=await fixture(page);
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>{
   const q=new URL(route.request().url()).searchParams;
   if(q.get('channel')!=='flowwow') return route.fallback();
   return route.fulfill({json:{found:true,card:{externalIds:{offerId:'fw-linked',productId:'702'},card:{name:'Самшит для Flowwow',description:'Собственное описание',channel:{category:{id:'101',name:''},attributes:{extra:{id:99},height:{val:91,measure:3},width:{val:75,measure:3}}}}}}});
 });
 await page.route('**/api/v1/admin/flowwow/references?*',route=>route.fulfill({json:new URL(route.request().url()).searchParams.get('kind')==='categories'?{data:[{name:'Растения',subCategories:[{subCategoryId:101,name:'Горшечные'}]}]}:{data:[{field:'height',name:'Высота',type:'measure',required:true,measure:[{id:3}]},{field:'width',name:'Ширина',type:'measure',required:true,measure:[{id:3}]}]}}));
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы'}).click();
 const fw=e.getByRole('region',{name:'Flowwow',exact:true});await fw.getByLabel('Артикул Flowwow',{exact:true}).fill('fw-linked');
 await expect(fw.getByLabel('Название Flowwow',{exact:true})).toHaveValue('Самшит для Flowwow');
 await expect(e.getByLabel('Описание для маркетплейсов',{exact:true})).toHaveValue('Собственное описание');
 const height=fw.getByLabel('Высота: значение',{exact:true}), width=fw.getByLabel('Ширина: значение',{exact:true});
 await expect(height).toHaveValue('40');
 await expect(width).toHaveValue('11');
 await height.fill('45');
 await e.getByRole('tab',{name:'Товар',exact:true}).click();
 await e.getByLabel('Высота',{exact:true}).fill('50');
 await e.getByLabel('Диаметр горшка',{exact:true}).fill('14');
 await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await expect(height).toHaveValue('45');
 await expect(width).toHaveValue('14');
 await fw.getByRole('button',{name:'Взять из размера: Высота',exact:true}).click();
 await expect(height).toHaveValue('50');
 await height.fill('45');
 await saveEditor(e);const v=f.plans.get(1).variants.find((x:any)=>x.variantId===10);
 expect(v.flowwow).not.toHaveProperty('remoteDimensions');
 expect(v.flowwow.attributes).not.toHaveProperty('width');
 expect(v.flowwow).toMatchObject({name:'Самшит для Flowwow',description:'Собственное описание',existingId:'702',attributes:{height:{val:45,measure:3},extra:{id:99}}});
});

test('@desktop Flowwow показывает сохранённый размер площадки, пока общая характеристика пустая',async({page})=>{
 const f=await fixture(page);
 const first=f.variants.get(1)![0];Object.assign(first.attributes,{height_cm:null});
 const offerId='8900301',card={externalIds:{offerId,productId:'702'},card:{name:'Самшит',description:'',channel:{category:{id:'101',name:'Растения'},attributes:{height:{val:91,measure:3},width:{val:75,measure:3}}}}};
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{config:{variants:[]},links:{10:{flowwow:offerId}},barcodes:{},publications:[],publicationMode:'mock'}}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>route.fulfill({json:new URL(route.request().url()).searchParams.get('channel')==='flowwow'?{found:true,card}:{cards:{},errors:{}}}));
 await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',route=>route.fulfill({json:{cards:{},errors:{}}}));
 await page.route('**/api/v1/admin/flowwow/references?*',route=>route.fulfill({json:new URL(route.request().url()).searchParams.get('kind')==='categories'?{data:[{name:'Растения',subCategories:[{subCategoryId:101,name:'Растения'}]}]}:{data:[{field:'height',name:'Высота',type:'measure',required:false,measure:[{id:3}]},{field:'width',name:'Ширина',type:'measure',required:false,measure:[{id:3}]}]}}));
 await open(page);const e=await edit(page);
 await e.getByRole('tab',{name:'Маркетплейсы'}).click();
 const fw=e.getByRole('region',{name:'Flowwow',exact:true});const height=fw.getByLabel('Высота: значение',{exact:true});
 await expect(height).toHaveValue('91');
 await expect(fw.getByLabel('Ширина: значение',{exact:true})).toHaveValue('11');
 await e.getByRole('tab',{name:'Товар',exact:true}).click();
 await e.getByLabel('Высота',{exact:true}).fill('52');
 await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await expect(height).toHaveValue('52');
 await expect(fw.getByRole('button',{name:'Взять из размера: Высота'})).toHaveCount(0);
});

test('@desktop @phone ранний ввод цены после открытия по ссылке сохраняет цену загруженного размера',async({page})=>{
 const f=await fixture(page,{role:'manager'});
 await open(page);
 const first=await edit(page);
 await first.getByRole('button',{name:/^D11/}).click();
 await first.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 const cached=await page.evaluate(()=>JSON.parse(localStorage.getItem('ficusin:product-edit-draft:v2:1:1')!));
 expect(cached).toMatchObject({remoteInitialized:false,variants:[{serverId:10}]});
 f.mutations.length=0;
 const previews:unknown[]=[];
 await page.route('**/api/v1/admin/products/1/editor-price-preview',async route=>{previews.push(route.request().postDataJSON());await route.fallback()});
 const media=Promise.withResolvers<void>(),plan=Promise.withResolvers<void>();
 await page.route('**/api/v1/admin/variants/10/media',async route=>{await media.promise;await route.fallback()});
 await page.route('**/api/v1/admin/products/1/editor-plan',async route=>{await plan.promise;await route.fallback()});
 await page.goto('/admin?section=products&product=1&editor=product');
 const editor=page.locator('.editor-page');
 const price=editor.getByLabel('Цена на сайте, ₽ *',{exact:true});
 const save=editor.getByRole('button',{name:'Сохранить',exact:true});
 await expect(price).toBeDisabled();
 await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Описание во время загрузки размера');
 await editor.getByRole('tab',{name:'Маркетплейсы'}).click();
 const article=editor.getByLabel('Артикул Ozon',{exact:true});
 await expect(article).toBeDisabled();
 media.resolve();
 await expect(editor.getByRole('button',{name:/^D11/})).toBeEnabled();
 await expect(article).toBeDisabled();
 await editor.getByRole('tab',{name:'Товар',exact:true}).click();
 await price.fill('1000.01');
 await expect(save).toBeDisabled();
 plan.resolve();
 await save.click();
 await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
 expect(previews).toEqual([{variants:[{variantId:10,sitePriceMinor:100001,excludedChannels:[]}]}]);
 const commits=f.mutations.filter(row=>row.path.endsWith('/editor-commit'));
 expect(commits).toHaveLength(1);
 expect(commits[0].body.product).toMatchObject({description:'Описание во время загрузки размера',variants:[{id:10,priceMinor:100001}]});
 expect(f.variants.get(1)![0].price).toBe(1000.01);
});

test('@desktop linked D17 only shows a check after the marketplace confirms that variant and article',async({page})=>{
 const f=await fixture(page);const sizes=f.variants.get(1)!;
 sizes[0].label='D17';sizes[0].attributes.pot_diameter_cm=17;sizes[1].label='D13';sizes[1].attributes.pot_diameter_cm=13;
 await page.route('**/api/v1/admin/flowwow/references?*',route=>route.fulfill({json:{data:[]}}));
 const links={10:{wb:'389678151',flowwow:'flow-D17'},11:{wb:'900701130'}};
 const articles={10:{wb:'самшит'},11:{wb:'самшит 25'}};
 let resolve!:()=>void;
 const wait=new Promise<void>(r=>{resolve=r});let wbReads=0;
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{config:{variants:[]},links,articles,publicationMode:'live',publications:[],barcodes:{}}}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',async route=>{
   const q=new URL(route.request().url()).searchParams;
   if(q.get('channel')==='flowwow') return route.fulfill({json:{found:false,card:null}});
   if(q.get('variantId')==='11') return route.fulfill({json:{cards:{},errors:{wb:'Ошибка второго размера'}}});
   wbReads++;if(wbReads===1){await wait;return route.fulfill({json:{cards:{},errors:{wb:'связанная карточка не найдена на площадке'}}});}
   const offerId=wbReads===2?'другой артикул':'самшит';
   return route.fulfill({json:{cards:{wb:{externalIds:{offerId,productId:'389678151'},card:{marketplace:{},channel:{category:{id:'101'},attributes:{}}}}},errors:{}}});
 });
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы'}).click();
 const badge=e.getByRole('status',{name:'Карточка Wildberries найдена'});
 await expect(e.getByLabel('Артикул Wildberries',{exact:true})).toHaveValue('самшит');
 await expect(e.getByText('Загружаем данные карточек площадок…')).toBeVisible();
 await expect(badge).toHaveCount(0);resolve();
 await expect(e.getByText(/Wildberries: связанная карточка не найдена на площадке/)).toBeVisible();await expect(badge).toHaveCount(0);
 await expect(e.getByText(/Связанная карточка Flowwow не найдена/)).toBeVisible();
 await expect(e.getByRole('status',{name:'Карточка Flowwow найдена'})).toHaveCount(0);
 await e.getByRole('alert').filter({hasText:'Wildberries:'}).getByRole('button',{name:'Повторить загрузку',exact:true}).click();
 await expect(e.getByText(/Ответ площадки не соответствует/)).toBeVisible();await expect(badge).toHaveCount(0);
 await e.getByRole('alert').filter({hasText:'Wildberries:'}).getByRole('button',{name:'Повторить загрузку',exact:true}).click();await expect(badge).toBeVisible();
 await e.getByRole('button',{name:/^D13/}).click();await expect(e.getByLabel('Артикул Wildberries',{exact:true})).toHaveValue('самшит 25');await expect(badge).toHaveCount(0);
});

for (const state of ['missing','replaced','replaced-same-price','network-error'] as const) {
 test(`@desktop @phone устаревшая связь WB размера D17 — ${state}`,async({page})=>{
  const f=await fixture(page);
  const oldId='10001', newId='20002', article='Самшит D17';
  const replaced=state==='replaced' || state==='replaced-same-price';
  const channel={mode:'create',enabled:false,existingId:'',category:{id:'10',name:'Растения'},attributes:{}};
  const marketplace={name:'',article:'',description:'',brand:'Фикусин',model:'',tnved:'12345',units:1,ozon:{...channel},wb:{...channel}};
  await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
   links:{11:{wb:oldId}},articles:{11:{wb:article}},publications:[{variantId:11,channel:'wb',status:'error',message:'связанная карточка не найдена на площадке'}],publicationMode:'mock',barcodes:{},
   config:{variants:[{variantId:11,marketplace}]},
  }}));
  const previews:unknown[]=[];
  await page.route('**/api/v1/admin/products/1/editor-price-preview',route=>{
   previews.push(route.request().postDataJSON());
   return route.fulfill({json:state==='network-error' ? {prices:[],fingerprint:'',warnings:['WB временно недоступен']} : state==='replaced-same-price' ? {prices:[],fingerprint:'wb-recovery-D17'} : {
    prices:[{variantId:11,channel:'wb',previousMinor:state==='missing'?0:215000,nextMinor:251000}],fingerprint:'wb-recovery-D17',
   }});
  });
  let reads=0;
  await page.route('**/api/v1/admin/products/1/marketplace-cards?variantId=11',route=>{
   reads++;
   if(state==='network-error')return route.fulfill({json:{errors:{wb:'WB временно недоступен'},cards:{}}});
   const card={externalIds:{productId:newId,offerId:article},card:{name:'Самшит',description:'На WB',marketplace,channel}};
   return route.fulfill({json:{errors:{},cards:replaced?{wb:card}:{},staleLinks:{wb:{status:replaced?'replaced':state,previousId:oldId,article}}}});
  });
  await open(page);const e=await edit(page);
  await e.getByRole('button',{name:/^D17/}).click();
  await e.getByRole('tab',{name:'Маркетплейсы'}).click();
  const wb=e.getByRole('region',{name:'Wildberries',exact:true});
  await expect(wb.getByLabel('Артикул Wildberries')).toHaveValue(article);
  if(state==='missing'){
   await expect(wb.getByText('Новая',{exact:true})).toBeVisible();
   await expect(wb.getByText('Карточка будет создана после сохранения.')).toBeVisible();
   await page.route('**/api/v1/admin/products/1/marketplace-cards?variantId=11&channel=wb&article=*', route =>
     route.fulfill({json:{found:false,card:null,staleLinks:{wb:{status:'missing',previousId:oldId,article}}}}));
   const input=wb.getByLabel('Артикул Wildberries');
   await input.fill(article+'0');
   await input.fill(article);
   await expect(wb.getByText('Карточка будет создана после сохранения.')).toBeVisible();
  } else if(replaced){
   await expect(wb.getByRole('status',{name:'Карточка Wildberries найдена'})).toBeVisible();
  } else {
   await expect(e.getByRole('alert').filter({hasText:'WB временно недоступен'})).toBeVisible();
   await expect(wb.getByText('Новая',{exact:true})).toHaveCount(0);
  }
  await expect(e.getByText('Wildberries: связанная карточка не найдена на площадке',{exact:true})).toHaveCount(state==='network-error'?1:0);
  expect(reads).toBe(1);expect(f.mutations).toHaveLength(0);
  await e.getByRole('button',{name:'Сохранить',exact:true}).click();
  if(state==='missing' || state==='replaced'){
   const dialog=page.getByRole('dialog',{name:'Изменение цен продавца'});
   const cells=dialog.getByRole('row').nth(1).getByRole('cell');
   await expect(cells.nth(1)).toHaveText('Wildberries');
   await expect(cells.nth(2)).toHaveText(state==='missing'?'Цена не установлена':/2\s150,00/);
   await expect(cells.nth(3)).toHaveText(/2\s510,00/);
   expect(f.mutations).toHaveLength(0);
   await dialog.getByRole('button',{name:'Сохранить и отправить'}).click();
  }
  await expect.poll(()=>previews).toEqual([{variants:[{variantId:11,sitePriceMinor:149000,excludedChannels:state==='network-error'?[]:['wb'],checkWBPrice:true,
    ...(state!=='network-error' && {wbRecovery:{previousId:oldId,article,...(replaced && {targetId:newId})}}),
  }]}]);
  await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');
  const commits=f.mutations.filter(row=>row.path.endsWith('/editor-commit'));
  expect(commits).toHaveLength(1);
  expect(commits[0].body.priceApproval).toBe(state==='network-error'?undefined:'wb-recovery-D17');
  const saved=commits[0].body.config.variants.find((v:{variantId:number})=>v.variantId===11).marketplace.wb;
  if(state==='network-error'){
   expect(saved.staleLinkId).toBeUndefined();expect(saved.replaceLink).toBeFalsy();
  }else expect(saved).toMatchObject({article,staleLinkId:oldId,replaceLink:true,enabled:true,mode:replaced?'link':'create',existingId:replaced?newId:''});
  expect(commits[0].body.config.variants.find((v:{variantId:number})=>v.variantId===10).marketplace.wb.staleLinkId).toBeUndefined();
 });
}

test('@desktop @phone восстановление чтения использует выбранный канал и вариант без пересохранения', async ({page}) => {
 const f=await fixture(page);
 const calls: Array<{channel:string,body:unknown,method:string}>=[];
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
   config:{variants:[]},links:{10:{wb:'943',flowwow:'silver'}},articles:{},barcodes:{},publicationMode:'live',
   publications:['wb','flowwow','ozon'].map(channel=>({
     variantId:10,channel,externalIds:{productId:'943',offerId:'silver'},
     canRetryRead:channel!=='ozon' && !calls.some(item=>item.channel===channel),
     status:calls.some(item=>item.channel===channel)?'synced':channel==='flowwow'?'failed':'needs_attention',
     message:calls.some(item=>item.channel===channel)?'Проверка завершена':channel==='flowwow'?'Flowwow: API вернул HTTP 423 (products)':'Фотография пока не подтверждена',
   })),
 }}));
 await page.route('**/api/v1/admin/products/1/editor-publications/*/retry',route=>{
   calls.push({channel:route.request().url().split('/').at(-2)!,body:route.request().postDataJSON(),method:route.request().method()});
   return route.fulfill({json:{queued:true}});
 });
 await page.goto('/admin?section=products&product=1');
 const editor=page.locator('.editor-page');
 await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 for(const [channel,name] of [['wb','Wildberries'],['flowwow','Flowwow']]){
   const line=editor.getByRole('status').filter({hasText:name+':'});
   await line.getByRole('button',{name:'Повторить проверку'}).click();
   await expect(line).toContainText('Проверка завершена');
   await expect(line.getByRole('button')).toHaveCount(0);
   expect(calls.at(-1)).toEqual({channel,body:{variantId:10},method:'POST'});
 }
 await expect(editor.getByRole('status').filter({hasText:'Ozon:'}).getByRole('button')).toHaveCount(0);
 expect(calls).toHaveLength(2);
 expect(f.mutations).toEqual([]);
});

test('@desktop @phone ручное восстановление порядка фотографий отправляет только выбранную карточку Flowwow', async ({page}) => {
 const f=await fixture(page);
 const calls: unknown[]=[];
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
   config:{variants:[]},links:{10:{flowwow:'silver'}},articles:{},barcodes:{},publicationMode:'live',
   publications:[{variantId:10,channel:'flowwow',externalIds:{productId:'11',offerId:'silver'},canRestorePhotoOrder:calls.length===0,status:calls.length?'queued':'needs_attention',message:calls.length?'Проверяем порядок фото':'В карточке Flowwow пока отличается фото №1'}],
 }}));
 await page.route('**/api/v1/admin/products/1/editor-publications/flowwow/retry',route=>{
   calls.push({body:route.request().postDataJSON(),method:route.request().method()});
   return route.fulfill({json:{queued:true}});
 });
 await page.goto('/admin?section=products&product=1');const editor=page.locator('.editor-page');
 await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 const button=editor.getByRole('button',{name:'Восстановить порядок фото Flowwow'});
 await expect(button).toBeVisible();expect(calls).toEqual([]);
 await button.click();await expect(button).toHaveCount(0);await expect(editor.getByText('Flowwow: Проверяем порядок фото',{exact:false})).toBeVisible();
 expect(calls).toEqual([{body:{variantId:10,action:'restore-photo-order'},method:'POST'}]);expect(f.mutations).toEqual([]);
});

test('@desktop @phone единая галерея размера собирает фото трёх площадок и сохраняет обложку, область видимости и порядок', async ({page},testInfo) => {
  const desktop=testInfo.project.name==='desktop';
  if(desktop) await page.setViewportSize({width:1400,height:1200});
  const state = await fixture(page, {variantGalleryPhoto:true});
  const channels = ['ozon','wb','flowwow'] as const;
  const photos = Array.from({length:8},(_,i)=>'https://gallery.example.test/photo-'+(i+1)+'.png');
  const coverCopy = 'https://gallery.example.test/cover-copy.png';
  const site = state.media.find(row=>row.variantId===10)!;
  site.url = photos[0];
  state.media.find(row=>!row.variantId && row.productId===1)!.url=photos[0];
  const cards = {
    ozon:{productId:'715',offerId:'891-D11',photos:[coverCopy,photos[1],photos[2]]},
    wb:{productId:'716',offerId:'891-D11',photos:['https://wb.example/slot1','https://wb.example/slot2','https://wb.example/slot3'],photoSources:[photos[3],photos[4],photos[0]]},
    flowwow:{productId:'717',offerId:'891011111111',photos:[photos[5],photos[6],photos[7]]},
  };
  await page.route('https://gallery.example.test/**',r=>r.fulfill({contentType:'image/svg+xml',body:'<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"/>'}));
  const links={10:{ozon:cards.ozon.offerId,wb:cards.wb.productId,flowwow:cards.flowwow.offerId}};
  const articles={10:{ozon:cards.ozon.offerId,wb:cards.wb.offerId,flowwow:cards.flowwow.offerId}};
  await page.route('**/api/v1/admin/products/1/editor-plan',r=>r.fulfill({json:{config:state.plans.get(1)||{variants:[]},links,articles,barcodes:{},publications:[],publicationMode:'mock'}}));
  let importError=desktop;
  await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',r=>{
    const params=new URL(r.request().url()).searchParams;
    if(params.get('variantId')!=='10')return r.fulfill({json:{cards:{}}});
    expect(params.get('importWBPhotos')).toBe('1');
    return r.fulfill({json:importError?{cards:{ozon:cards.ozon},errors:{wb:'Не удалось сохранить копию фотографии'}}:{cards,groups:[[photos[0],coverCopy]],errors:{},warnings:[]}});
  });
  await page.route('**/api/v1/admin/products/1/marketplace-cards?*',r=>{
    const params=new URL(r.request().url()).searchParams;
    const remote=Object.fromEntries(channels.map(ch=>[ch,{externalIds:{offerId:cards[ch].offerId,productId:cards[ch].productId},gallery:cards[ch].photos,card:{name:'Растение',description:'',marketplace:{},channel:{category:{id:'14',name:'Растения'},attributes:{}}}}]));
    const channel=params.get('channel');
    return r.fulfill({json:channel?{found:true,card:remote[channel]}:{cards:remote}});
  });
  await open(page);
  const editor=await edit(page), gallery=editor.locator('#product-media');
  const rows=gallery.locator('.editor-photo-item');
  if(desktop){
    await expect(gallery.getByRole('status').filter({hasText:'Не удалось сохранить копию фотографии'})).toBeVisible();
    await expect(gallery.getByRole('button',{name:'Применить общий список'})).toHaveCount(0);
    importError=false;
    await gallery.getByRole('button',{name:'Перечитать фото площадок'}).click();
  }
  await expect(rows).toHaveCount(7);
  const imgUrls=()=>rows.locator('.editor-photo-thumb img').evaluateAll(nodes=>nodes.map(node=>node.getAttribute('src')!));
  const order=await imgUrls();
  expect(order).not.toContain(photos[0]);
  expect(order).toContain(photos[3]);
  expect(order).not.toContain(cards.wb.photos[0]);
  expect(order).not.toContain(coverCopy);
  const thumbnails=rows.locator('.editor-photo-thumb');
  const flags=gallery.getByRole('button',{name:/^Только для МП: фото /});
  await expect(flags).toHaveCount(7);
  await expect(gallery.getByRole('button',{name:/^Только для МП: фото /,pressed:true})).toHaveCount(7);
  await expect(gallery.getByRole('checkbox')).toHaveCount(0);
  await expect(gallery.getByRole('button',{name:/^(Сделать фото \d+ обложкой|Переместить фото \d+ (раньше|позже))$/})).toHaveCount(0);
  const imported=order[1], newCover=order.at(-1)!;
  await flags.nth(1).click();
  await gallery.getByRole('button',{name:'Обложка Flowwow',exact:true}).click();
  await expect(gallery.getByRole('button',{name:'Обложка Flowwow: фото 1',exact:true})).toBeDisabled();
  await gallery.getByRole('button',{name:'Обложка Flowwow: фото 2',exact:true}).click();
  await expect(flags.nth(1)).toHaveAttribute('aria-pressed','false');
  if(desktop){
    await thumbnails.first().dragTo(thumbnails.last());
    await expect.poll(imgUrls).toEqual([...order.slice(1),order[0]]);
    await thumbnails.last().dragTo(thumbnails.first());
    await expect.poll(imgUrls).toEqual(order);
    await thumbnails.last().dragTo(thumbnails.first());
  } else {
    await thumbnails.first().press('Alt+ArrowRight');
    await expect.poll(imgUrls).toEqual([order[1],order[0],...order.slice(2)]);
    await thumbnails.nth(1).press('Alt+ArrowLeft');
    await expect.poll(imgUrls).toEqual(order);
    for(let i=order.length-1;i>0;i--) await thumbnails.nth(i).press('Alt+ArrowLeft');
  }
  await expect.poll(imgUrls).toEqual([newCover,...order.slice(0,-1)]);
  const removed=order[2];
  const removeIndex=(await imgUrls()).indexOf(removed)+1;
  await gallery.getByRole('button',{name:new RegExp('^Удалить фото '+removeIndex+':')}).click();
  const final=await imgUrls();
  expect(final).not.toContain(removed);
  expect(final[0]).toBe(newCover);
  await saveEditor(editor);
  const body=state.mutations.find(x=>x.path.endsWith('/editor-commit'))!.body;
  const variant=body.config.variants.find((x:any)=>x.variantId===10);
  expect(variant.photoOrder).toEqual(final.map(url=>({url,marketplaceOnly:url!==photos[0]&&url!==imported})));
  const visible=body.galleries.find((g:any)=>g.variantId===10);
  expect(visible.photos).toHaveLength(1);
  expect(visible.photos.some((p:any)=>p.externalUrl===imported)).toBe(true);
  const siteCover=photos[0];
  expect(variant.photoCovers.flowwow).toBe(imported);
  const flowwowGallery=[imported];
  for(const ch of channels){
    const channel=ch==='flowwow'?variant.flowwow:variant.marketplace[ch];
    expect(channel.gallery).toEqual(ch==='flowwow'?flowwowGallery:final.filter(url=>url!==siteCover));
    expect(channel.galleryBase).toEqual(cards[ch]);
  }
  await expect(rows).toHaveCount(6);
  expect(await imgUrls()).toEqual(final);
  await expect(flags.nth(final.indexOf(imported))).toHaveAttribute('aria-pressed','false');
  await expect(gallery.locator('.editor-gallery-cover img')).toHaveAttribute('src',siteCover);
});

test('@desktop общий список из 18 фото даёт сократить выбор для Ozon и защищает внешние изменения', async({page})=>{
  const state=await fixture(page);
  const photos=Array.from({length:18},(_,i)=>'https://gallery.example.test/assets/hero-monstera.webp?id='+i);
  state.media[0].url=photos[0];
  const base={productId:'778',offerId:'891-D11',photos};
  await page.route('**/api/v1/admin/products/1/editor-plan',r=>r.fulfill({json:{config:state.plans.get(1)||{variants:[]},links:{10:{ozon:base.offerId}},articles:{10:{ozon:base.offerId}},barcodes:{},publications:[],publicationMode:'mock'}}));
  await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',r=>r.fulfill({json:{cards:{ozon:base},errors:{},warnings:[],groups:[]}}));
  await open(page);
  const editor=await edit(page), gallery=editor.locator('#product-media'), rows=gallery.locator('.editor-photo-item');
  await expect(rows).toHaveCount(17);
  await gallery.getByRole('button',{name:'Применить общий список',exact:true}).click();
  const save=editor.getByRole('button',{name:'Сохранить',exact:true});
  await save.click();
  await expect(editor.getByRole('alert')).toContainText('15');
  expect(state.mutations.filter(m=>m.path.endsWith('/editor-commit'))).toHaveLength(0);
  for(let i=17;i>15;i--)await gallery.getByRole('button',{name:new RegExp('^Удалить фото '+i+':')}).click();
  base.photos=[...photos.slice(0,17),photos[17]+'&updated=1'];
  await save.click();
  await expect(editor.getByRole('alert').first()).toContainText(/изменил|изменен|перечит/i);
  expect(state.mutations.filter(m=>m.path.endsWith('/editor-commit'))).toHaveLength(0);
});

test('@desktop Flowwow linked editor follows required fields, alternatives and document limits',async({page})=>{
 const f=await fixture(page);
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>{
   if(new URL(route.request().url()).searchParams.get('channel')!=='flowwow') return route.fallback();
   return route.fulfill({json:{found:true,card:{externalIds:{offerId:'80',productId:'702'},card:{name:'Самшит',description:'Описание',channel:{category:{id:'101',name:''},attributes:{manufacturer:'Сохранено в Flowwow',variety:'Прежний сорт'}}}}}});
 });
 const fields=[
  {field:'manufacturer',name:'Изготовитель',type:'text',required:false},
  {field:'description',name:'Описание',type:'text',required:false},
  {field:'additionalImages',name:'Дополнительные фотографии',type:'image',required:true},
  {field:'complianceDocuments',name:'Документы соответствия',type:'compliance_documents',required:true,values:[{id:4,name:'Сертификат'}],maxItems:1},
  {field:'variety',name:'Сорт',type:'text',required:true,dependsOn:['alternativeName']},
  {field:'alternativeName',name:'Альтернативное название сорта',type:'text',required:false}
 ];
 await page.route('**/api/v1/admin/flowwow/references?*',route=>route.fulfill({json:new URL(route.request().url()).searchParams.get('kind')==='categories'?{data:[{name:'Растения',subCategories:[{subCategoryId:101,name:'Горшечные'}]}]}:{data:fields}}));
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы'}).click();
 const fw=e.getByRole('region',{name:'Flowwow',exact:true});await fw.getByLabel('Артикул Flowwow',{exact:true}).fill('80');
 const extraPhotos=fw.getByRole('textbox',{name:/Дополнительные фотографии/});
 await expect(extraPhotos).toHaveAttribute('aria-required','true');
 await expect(fw.getByText('Изготовитель',{exact:true})).toHaveCount(0);
 await expect(e.getByLabel('Описание для маркетплейсов',{exact:true})).not.toHaveAttribute('aria-required','true');
 await expect(fw.getByLabel('Название Flowwow',{exact:true})).toHaveAttribute('aria-required','true');
 await fw.getByLabel('Альтернативное название сорта',{exact:true}).fill('Ficus pumila');
 await expect(fw.getByRole('textbox',{name:/^Сорт/})).toHaveValue('');
 await extraPhotos.fill('https://photo.example/one.jpg\nhttps://photo.example/two.jpg');
 await fw.getByRole('button',{name:'Добавить документ'}).click();
 await fw.getByLabel('Документ 1: тип',{exact:true}).selectOption('4');
 await fw.getByLabel('Документ 1: ссылка',{exact:true}).fill('https://docs.example/certificate');
 await expect(fw.getByRole('button',{name:'Добавить документ'})).toHaveCount(0);
 await saveEditor(e);const v=f.plans.get(1).variants.find((x:any)=>x.variantId===10);
 expect(v.flowwow.attributes).toMatchObject({variety:null,alternativeName:'Ficus pumila',additionalImages:['https://photo.example/one.jpg','https://photo.example/two.jpg'],complianceDocuments:[{type:4,link:'https://docs.example/certificate'}]});
});

test('@desktop @phone Flowwow links a size whose list thumbnail differs from its stored photo',async({page})=>{
  const f=await fixture(page,{variantGalleryPhoto:true});
  f.media.splice(f.media.findIndex(row=>row.productId===1&&!row.variantId),1);
  const own=f.media.find(row=>row.variantId===10)!;
  const order=[{url:own.url,marketplaceOnly:false}];
  f.plans.set(1,{variants:[{variantId:10,photoOrder:order}]});
  const base={productId:'8000000010',offerId:'STG-PRICE-10',photos:[]};
  await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>route.fulfill({json:{found:true,card:{externalIds:{productId:base.productId,offerId:base.offerId},gallery:[],card:{name:'Самшит',description:'',channel:{category:{id:'14',name:'Фикус'},attributes:{}}}}}}));
  await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',route=>route.fulfill({json:{cards:{flowwow:base}}}));
  await page.route('**/api/v1/admin/flowwow/references?*',route=>route.fulfill({json:{data:[]}}));
  await open(page);
  const editor=await edit(page);
  await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
  await editor.getByLabel('Артикул Flowwow',{exact:true}).fill(base.offerId);
  await expect(editor.getByRole('status',{name:'Карточка Flowwow найдена'})).toBeVisible();
  await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
  await expect(editor).toHaveCount(0);
  const cmd=f.mutations.find(x=>x.path.endsWith('/editor-commit'))!.body;
  expect(cmd.galleries).toEqual([]);
  expect(cmd.config.variants.find((v:{variantId:number})=>v.variantId===10).flowwow).toMatchObject({gallery:[own.url],galleryBase:base});
});

for (const scenario of [
  {remoteFlag: undefined, change: true},
  {remoteFlag: false, change: true},
  {remoteFlag: true, change: true},
  {remoteFlag: undefined, change: false},
  {remoteFlag: false, change: false},
]) {
  const {remoteFlag, change} = scenario;
  const existing = remoteFlag !== undefined;
  const title = existing ? 'existing card with flag ' + remoteFlag : 'new card';
  test((change ? '@desktop @phone' : '@desktop') + ' WB document exemption on ' + title + (change ? ' when toggled' : ' when untouched'), async ({page}) => {
    const state = await fixture(page);
    const label = 'Документы, подтверждающие безопасность, не требуются';
    await page.route('**/api/v1/admin/products/1/marketplace-cards?*', route => {
      const q = new URL(route.request().url()).searchParams;
      const offerId = q.get('article');
      if (!offerId) return route.fulfill({json: {cards: {}, errors: {}}});
      const wb = q.get('channel') === 'wb';
      if (wb && !existing) return route.fulfill({json: {found: false, card: null}});
      return route.fulfill({json: {found: true, card: {
        externalIds: {offerId, productId: wb ? '510' : '610'},
        card: {name: 'Фикус Пумила', description: '', marketplace: {brand: 'Фикусин', tnved: '060290'}, channel: {
          category: {id: '6627', name: 'Комнатные растения'}, attributes: {}, ...(wb ? {excludeDocuments: remoteFlag} : {}),
        }},
      }}});
    });
    await page.route('**/api/v1/admin/catalog-editor/references?*', route => {
      const q = new URL(route.request().url()).searchParams;
      if (q.get('channel') === 'wb' && q.get('kind') === 'categories')
        return route.fulfill({json: {data: {data: [{subjectID: 6627, subjectName: 'Комнатные растения'}]}}});
      if (q.get('kind') === 'attributes')
        return route.fulfill({json: {data: q.get('channel') === 'wb' ? {data: []} : {result: []}}});
      return route.fallback();
    });
    await open(page);
    const editor = await edit(page);
    await editor.getByRole('tab', {name: 'Маркетплейсы'}).click();
    const ozon = editor.getByRole('region', {name: 'Ozon', exact: true});
    await ozon.getByLabel('Артикул Ozon', {exact: true}).fill('OZ-D9');
    await expect(editor.getByLabel('Название Ozon и Wildberries', {exact: true})).toHaveValue('Фикус Пумила');
    await expect(ozon.getByRole('checkbox', {name: label})).toHaveCount(0);

    const wb = editor.getByRole('region', {name: 'Wildberries', exact: true});
    await wb.getByLabel('Артикул Wildberries', {exact: true}).fill('WB-D9');
    const exemption = wb.getByRole('checkbox', {name: label, exact: true});
    await expect(exemption).toBeVisible();
    const initial = remoteFlag ?? true;
    await expect(exemption).toBeChecked({checked: initial});
    if (!existing) {
      await wb.getByRole('combobox', {name: 'Категория Wildberries *'}).click();
      await wb.getByRole('button', {name: 'Комнатные растения'}).click();
    }
    if (change) await exemption.setChecked(!initial);
    else await editor.getByLabel('Название Ozon и Wildberries', {exact: true}).fill('Фикус Пумила D9');
    await saveEditor(editor);

    const {marketplace} = state.plans.get(1).variants.find((v: {variantId: number}) => v.variantId === 10);
    expect(marketplace.wb.mode).toBe(existing ? 'link' : 'create');
    if (change) expect(marketplace.wb.excludeDocuments).toBe(!initial);
    else expect(marketplace.wb).not.toHaveProperty('excludeDocuments');
    if (existing) expect(marketplace.wb.updateLinkedContent).toBe(true);
    expect(marketplace.wb).not.toHaveProperty('remoteExcludeDocuments');
    expect(marketplace.ozon).not.toHaveProperty('excludeDocuments');
    if (!existing) {
      await editor.getByRole('tab', {name: 'Маркетплейсы'}).click();
      await expect(exemption).toBeChecked({checked: change ? !initial : initial});
    }
  });
}

test('@desktop @phone Ozon предлагает модели из каталога продавца и принимает новое название', async ({page}) => {
  await fixture(page);
  await page.route('**/api/v1/admin/products/1/marketplace-cards?*', route => {
    const article = new URL(route.request().url()).searchParams.get('article');
    return route.fulfill({json: article ? {found:false,card:null} : {cards:{},errors:{}}});
  });
  await page.route('**/api/v1/admin/catalog-editor/references?*', route => {
    const params = new URL(route.request().url()).searchParams;
    if (params.get('kind') !== 'models') return route.fallback();
    return route.fulfill({json: {data: params.get('cursor') === 'more'
      ? {models:['Модель Б','Модель А'], cursor:''}
      : {models:['Модель А'], cursor:'more'}}});
  });
  await open(page);
  const editor = await edit(page);
  await editor.getByRole('tab',{name:'Маркетплейсы'}).click();
  const ozon = editor.getByRole('region',{name:'Ozon',exact:true});
  await ozon.getByLabel('Артикул Ozon',{exact:true}).fill('new-ozon-model');
  const input = ozon.getByLabel('Название модели *',{exact:true});
  await input.focus();
  await expect(ozon.getByRole('option',{name:'Модель А'})).toHaveCount(1);
  await expect(ozon.getByRole('option',{name:'Модель Б'})).toBeVisible();
  await input.fill('б');
  await expect(ozon.getByRole('option')).toHaveCount(1);
  await input.press('ArrowDown'); await input.press('Enter');
  await expect(input).toHaveValue('Модель Б');
  await input.click();
  await ozon.getByRole('option',{name:'Модель А'}).click();
  await expect(input).toHaveValue('Модель А');
  await input.fill('Новое название модели');
  await input.press('Escape');
  await expect(input).toHaveValue('Новое название модели');
  await expect(ozon.getByRole('listbox')).toHaveCount(0);
});

for(const reorder of [true,false]) test(`@desktop @phone обложки WB и Ozon сохраняются ${reorder?'при перестановке общей галереи':'без изменения общей галереи'}`,async({page})=>{
  const state=await fixture(page,{variantGalleryPhoto:true});
  const first=state.media.find(photo=>photo.variantId===10)!;
  const photos=[first.url,...['second','third','fourth'].map(name=>first.url+'&frame='+name)];
  photos.slice(1).forEach((url,i)=>state.media.push({...first,id:101000+i,url,primary:false,sortOrder:i+1}));
  const cards={
    wb:{productId:'9001',offerId:'WB-D11',photos:[photos[0],photos[1]],photoSources:[photos[0],photos[1]]},
    ozon:{productId:'9002',offerId:'OZ-D11',photos:[photos[0],photos[2]]},
  };
  await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
    config:state.plans.get(1)||{variants:[]},links:{10:{wb:cards.wb.productId,ozon:cards.ozon.offerId}},
    articles:{10:{wb:cards.wb.offerId,ozon:cards.ozon.offerId}},barcodes:{},publications:[],publicationMode:'mock',
  }}));
  await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',route=>route.fulfill({json:{
    cards:new URL(route.request().url()).searchParams.get('variantId')==='10'?cards:{},groups:[],errors:{},
  }}));
  await open(page);
  const editor=await edit(page),gallery=editor.locator('#product-media');
  const cover=(name:string)=>gallery.getByRole('button',{name:'Обложка '+name,exact:true});
  const chooseCover=async(name:string,index:number)=>{await cover(name).click();await gallery.getByRole('button',{name:'Обложка '+name+': фото '+index,exact:true}).click();};
  const rows=gallery.locator('.editor-photo-item');
  await expect(rows).toHaveCount(4);
  const uploadURL='https://gallery.example.test/upload.png';
  if(reorder){
    await gallery.locator('input[type=file]').setInputFiles({name:'Инфографика WB.png',mimeType:'image/png',buffer:Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=','base64')});
    await expect(rows).toHaveCount(5);
    await chooseCover('Wildberries',5);
    await chooseCover('Ozon',3);
    for(let i=3;i>0;i--) await rows.nth(i).locator('.editor-photo-thumb').press('Alt+ArrowLeft');
    await expect(rows.first().locator('img')).toHaveAttribute('src',photos[3]);
  } else await chooseCover('Wildberries',2);
  const scopeFlag=(n:number)=>gallery.getByRole('button',{name:'Только для МП: фото '+n,exact:true});
  await expect(scopeFlag(reorder?5:2)).toHaveAttribute('aria-pressed','true');
  await expect(scopeFlag(reorder?5:2)).toBeDisabled();
  if(reorder) await expect(scopeFlag(4)).toHaveAttribute('aria-pressed','true');
  await saveEditor(editor);
  const commit=state.mutations.find(row=>row.path.endsWith('/editor-commit'))!.body;
  const variant=commit.config.variants.find((row:{variantId:number})=>row.variantId===10);
  expect(variant.photoCovers).toEqual(reorder?{wb:uploadURL,ozon:photos[2]}:{wb:photos[1]});
  expect(variant.marketplace.wb.galleryBase).toEqual(cards.wb);
  const siteURLs=state.media.filter(row=>row.variantId===10).sort((a,b)=>a.sortOrder-b.sortOrder).map(row=>row.url);
  expect(siteURLs).toEqual(reorder?[photos[3],photos[0],photos[1]]:[photos[0],photos[2],photos[3]]);
  await expect(cover('Wildberries')).toBeEnabled();
  if(reorder){
    const common=[photos[3],photos[0],photos[1],photos[2],uploadURL];
    expect(variant.photoOrder.filter((p:{marketplaceOnly:boolean})=>p.marketplaceOnly).map((p:{url:string})=>p.url)).toEqual([photos[2],uploadURL]);
    expect(variant.photoOrder.map((p:{url:string})=>p.url)).toEqual(common);
    expect(variant.marketplace.wb.gallery).toEqual([uploadURL,photos[3],photos[0],photos[1],photos[2]]);
    expect(variant.marketplace.ozon.gallery).toEqual([photos[2],photos[3],photos[0],photos[1],uploadURL]);
    expect(variant.marketplace.ozon.galleryBase).toEqual(cards.ozon);
    await expect(cover('Ozon')).toContainText('Фото 4');
    await expect(cover('Wildberries')).toContainText('Фото 5');
  } else {
    expect(variant.photoOrder).toBeUndefined();
    expect(variant.marketplace.wb.gallery).toEqual([photos[1],photos[0]]);
    expect(variant.marketplace.ozon.gallery).toBeUndefined();
    expect(variant.flowwow.gallery).toBeUndefined();
    const wbIndex=(await rows.locator('.editor-photo-thumb img').evaluateAll(nodes=>nodes.map(node=>node.getAttribute('src')))).indexOf(photos[1])+1;
    expect(wbIndex).toBeGreaterThan(0);
    await expect(scopeFlag(wbIndex)).toHaveAttribute('aria-pressed','true');
    await expect(scopeFlag(wbIndex)).toBeDisabled();
    await expect(cover('Wildberries')).toContainText('Фото '+wbIndex);
    await cover('Wildberries').click();
    await gallery.getByRole('button',{name:'Как в общей галерее',exact:true}).click();
    await saveEditor(editor);
    const reset=state.mutations.filter(row=>row.path.endsWith('/editor-commit')).at(-1)!.body.config.variants.find((row:{variantId:number})=>row.variantId===10);
    expect(reset.photoCovers).toEqual({});
    expect(reset.marketplace.wb.gallery).toEqual([photos[0],photos[1]]);
    expect(reset.photoOrder).toBeUndefined();
    const restoredIndex=(await rows.locator('.editor-photo-thumb img').evaluateAll(nodes=>nodes.map(node=>node.getAttribute('src')))).indexOf(photos[1])+1;
    await expect(scopeFlag(restoredIndex)).toBeEnabled();
    await expect(scopeFlag(restoredIndex)).toHaveAttribute('aria-pressed','true');
    expect(state.media.some(row=>row.variantId===10&&row.url===photos[1])).toBe(false);
  }
});


test('@desktop ранее сохранённая обложка WB скрывается при открытии и обычном сохранении товара',async({page})=>{
  const state=await fixture(page,{variantGalleryPhoto:true});
  const old=state.media.find(item=>item.variantId===10)!;
  const site={...old,id:102003,primary:false,sortOrder:1,url:old.url+'&site=1'};
  state.media.push(site);
  state.plans.set(1,{variants:[{variantId:10,photoCovers:{wb:old.url},photoOrder:[old,site].map(({url})=>({url,marketplaceOnly:false}))}]});
  await open(page);
  const editor=await edit(page),gallery=editor.locator('#product-media');
  await expect(gallery.getByRole('button',{name:'Только для МП: фото 1',exact:true})).toHaveAttribute('aria-pressed','true');
  await expect(gallery.locator('.editor-gallery-cover img')).toHaveAttribute('src',state.media.find(item=>item.productId===1&&!item.variantId)!.url);
  await editor.getByLabel('Название товара *',{exact:true}).fill('Аглаонема Мария D11');
  await saveEditor(editor);
  const command=state.mutations.find(row=>row.path.endsWith('/editor-commit'))!.body;
  expect(command.config.variants.find((v:any)=>v.variantId===10).photoOrder).toEqual([
    {url:old.url,marketplaceOnly:true},{url:site.url,marketplaceOnly:false},
  ]);
  expect(state.media.filter(row=>row.variantId===10).map(row=>row.url)).toEqual([site.url]);
  await expect(gallery.getByRole('button',{name:'Обложка Wildberries',exact:true})).toContainText('Фото 1');
});

test('@desktop @phone общая обложка сайта исключена из выбора обложек МП',async({page})=>{
  const state=await fixture(page);
  const photo=state.media.find(item=>item.productId===1)!.url;
  const cards={ozon:{productId:'9002',offerId:'OZ-D11',photos:[photo]}};
  await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
    config:state.plans.get(1)||{variants:[]},links:{10:{ozon:'OZ-D11'}},articles:{10:{ozon:'OZ-D11'}},barcodes:{},publications:[],publicationMode:'mock',
  }}));
  await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',route=>route.fulfill({json:{
    cards:new URL(route.request().url()).searchParams.get('variantId')==='10'?cards:{},groups:[],errors:{},
  }}));
  await open(page);
  const editor=await edit(page),gallery=editor.locator('#product-media');
  await expect(gallery.locator('.editor-gallery-cover img')).toHaveAttribute('src',photo);
  await expect(gallery.locator('.editor-photo-thumb')).toHaveCount(0);
  await expect(gallery.getByRole('button',{name:'Обложка Ozon',exact:true})).toHaveCount(0);
  await saveEditor(editor);
  const command=state.mutations.find(row=>row.path.endsWith('/editor-commit'))!.body;
  expect(command.galleries).toEqual([]);
});


for (const existing of [true, false]) test(`@desktop @phone отмена изменений восстанавливает ${existing ? 'актуальную карточку' : 'пустую форму создания'}`,async({page})=>{
  const f=await fixture(page,{variantGalleryPhoto:existing});
  const basePhoto=f.media.find(row=>row.variantId===10);
  const removedURL=basePhoto?.url+'&discard=second';
  if(basePhoto) f.media.push({...basePhoto,id:102003,url:removedURL,primary:false,sortOrder:1});
  await open(page);
  if(existing) await edit(page);
  else await page.getByRole('button',{name:'Добавить товар',exact:true}).click();
  const editor=page.locator('.editor-page'),name=editor.getByLabel('Название товара *',{exact:true}),discard=editor.getByRole('button',{name:'Отменить изменения',exact:true});
  const photos=editor.locator('.editor-photo-item .editor-photo-thumb img');
  if(existing) {
    await expect(photos).toHaveCount(2);
    await expect(photos.nth(1)).toHaveAttribute('src',removedURL);
    await editor.getByRole('button',{name:/^Удалить фото 2:/}).click();
    await expect(photos).toHaveCount(1);
    await editor.getByRole('button',{name:'Закрыть редактор',exact:true}).click();
    await edit(page);
    await expect(photos).toHaveCount(1);
    await expect(photos.first()).toHaveAttribute('src',basePhoto!.url);
  }
  await name.fill('Несохранённое название');
  await editor.getByRole('button',{name:'+ Добавить вариант',exact:true}).click();
  page.once('dialog',dialog=>dialog.dismiss());
  await discard.click();
  await expect(editor.locator('.editor-variant-card')).toHaveCount(existing?3:2);
  if(existing) Object.assign(f.products[0],{name:'Изменено на сервере',editorRevision:7});
  page.once('dialog',dialog=>dialog.accept());
  await discard.click();
  await expect(name).toHaveValue(existing?'Изменено на сервере':'');
  await expect(editor.locator('.editor-variant-card')).toHaveCount(existing?2:1);
  if(existing) {
    await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
    await expect(photos).toHaveCount(2);
    await expect(photos.nth(0)).toHaveAttribute('src',basePhoto!.url);
    await expect(photos.nth(1)).toHaveAttribute('src',removedURL);
  }
  await page.reload();
  await expect(name).toHaveValue(existing?'Изменено на сервере':'');
  if(existing) await expect(photos.nth(1)).toHaveAttribute('src',removedURL);
  expect(f.mutations).toEqual([]);
});

test('@desktop @phone восстановление галереи WB перечитывает слоты перед подтверждением сохранённых фото', async ({page}) => {
  const state = await fixture(page);
  const desired = state.media[0].url+"?wb-copy=1";
  const slot = 'https://basket-01.wbbasket.ru/big/1.webp';
  const base = {productId:'716',offerId:'891-D11',photos:[slot],photoSources:[desired+'?original']};
  const blank={enabled:false,mode:'create',existingId:'',category:{id:'',name:''}};
  const wb = {...blank,category:{id:'6627',name:'Комнатные растения'},article:base.offerId, existingId:base.productId, gallery:[desired],galleryBase:base, mode:'link'};
  const plan = {variants:[{variantId:10,photoOrder:[{url:desired,marketplaceOnly:true}],marketplace:{article:"",name:"",description:"",brand:"",model:"",tnved:"",units:1,ozon:blank,wb}}]};
  let current = desired+'?refresh1';
  await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
    config:plan,links:{10:{wb:base.productId}},articles:{10:{wb:base.offerId}},barcodes:{},publicationMode:'live',
    publications:[{variantId:10,channel:'wb',status:'needs_attention',stage:'gallery-conflict',externalIds:{productId:base.productId,offerId:base.offerId},message:'Галерея Wildberries изменилась'}],
  }}));
  await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',route=>
    route.fulfill({json:{cards:{wb:{...base,photoSources:[current]}},groups:[[desired,current]]}}));
  await open(page);
  let editor=await edit(page);
  const allCommits=()=>state.mutations.filter(m=>m.path.endsWith('/editor-commit'));
  await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Сохранено без изменения галереи');
  await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
  await expect(editor).toHaveCount(0);
  expect(allCommits()).toHaveLength(1);
  expect(allCommits()[0].body.config.variants[0].marketplace.wb.galleryBase).toEqual(base);
  editor=await edit(page);
  await editor.getByRole('tab',{name:'Маркетплейсы'}).click();
  const inspect=editor.getByRole('button',{name:'Проверить фото Wildberries'});
  await inspect.evaluate(button=>button.scrollIntoView({block:'center'}));
  await inspect.click();
  const recovery=editor.getByRole('region',{name:'Восстановление галереи Wildberries'});
  await expect(recovery.getByRole('group',{name:'Сохранённые фото для отправки'}).getByRole('img')).toHaveAttribute('src',desired);
  await expect(recovery.getByRole('group',{name:'Сейчас на Wildberries'}).getByRole('img')).toHaveAttribute('src',current);
  const choose=recovery.getByRole('button',{name:'Заменить фото Wildberries сохранённым списком'});
  const save=editor.getByRole('button',{name:'Сохранить',exact:true});
  await choose.click();
  const commits=()=>allCommits().slice(1);
  expect(commits()).toHaveLength(0);
  current=desired+'?refresh2';
  await save.click();
  await expect(editor.getByRole('alert').first()).toContainText('изменились');
  expect(commits()).toHaveLength(0);
  await choose.click();
  await save.click();
  await expect.poll(()=>commits().length).toBe(1);
  const saved=commits()[0].body.config.variants.find((row:{variantId:number})=>row.variantId===10);
  expect(saved.marketplace.wb.gallery).toEqual([desired]);
  expect(saved.marketplace.wb.galleryBase.photoSources).toEqual([current]);
  expect(saved.marketplace.ozon.gallery).toBeUndefined();
  expect(saved.flowwow.gallery).toBeUndefined();
});

test('@desktop @phone bundle switch, rounded price and component removal', async ({page}) => {
  await fixture(page);
  await page.route('**/api/v1/admin/bundle-options',route=>route.fulfill({json:{items:[
    {sku:'91',name:'Арека (дипсис желтеющий) · 40 см · D10',priceMinor:112400,cost:560.98},
    {sku:'229',name:'Хамедорея изящная — Элеганс · D12',priceMinor:120000,cost:500}
  ]}}));
  await open(page);
  const editor=await edit(page);
  const toggle=editor.getByRole('switch',{name:'Это комплект'});
  await toggle.click();
  await expect(toggle).toBeChecked();
  const search=editor.getByRole('combobox',{name:'Добавить товар в комплект'});
  for(const sku of ['91','229']){
    await search.fill(sku);
    await editor.getByRole('listbox',{name:'Найденные товары'}).getByRole('option').first().click();
  }
  await editor.getByLabel('Скидка комплекта, %').fill('10');
  await expect(editor.getByLabel('Цена на сайте, ₽ *',{exact:true})).toHaveValue('2092');
  await expect(editor.locator('.bundle-panel')).toContainText(/2\s092\s₽/);
  expect(await editor.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true);
  await editor.getByRole('button',{name:'Убрать артикул 91 из комплекта'}).click();
  await expect(editor.locator('.bundle-part')).toHaveCount(1);
  await expect(editor.getByLabel('Цена на сайте, ₽ *',{exact:true})).toHaveValue('1080');
  await toggle.click();
  await expect(toggle).not.toBeChecked();
  await expect(search).toHaveCount(0);
});

test('@desktop @phone ошибка обмена открывает нужный размер, обновление статуса не отправляет товар',async({page})=>{
 const f=await fixture(page);
 const error={variantId:11,variant:'D17',channel:'wb',message:'В карточке 8 фото, ожидалось 10.'};
 await page.route('**/api/v1/admin/products/exchange-status',r=>r.fulfill({json:{products:[{productId:1,pending:true,errors:[error]}]}}));
 await page.route('**/api/v1/admin/products/1/editor-plan',r=>r.fulfill({json:{config:{variants:[]},links:{11:{wb:'943'}},articles:{},barcodes:{},publicationMode:'live',publications:[{...error,status:'needs_attention',canRetryRead:true,externalIds:{productId:'943'}}]}}));
 let retries=0;
 await page.route('**/api/v1/admin/products/1/editor-publications/wb/retry',r=>{retries++;return r.fulfill({status:400,json:{error:'Не удалось выполнить операцию'}})});
 await open(page);
 await page.getByRole('button',{name:'Ошибка обмена: '+f.products[0].name}).click();
 await page.locator('.catalog-error-detail:visible').getByRole('button',{name:'Открыть обмен'}).click();
 const e=page.locator('.editor-page');
 await expect(e.getByRole('button',{name:/^D17/})).toHaveAttribute('aria-pressed','true');
 const region=e.getByRole('region',{name:'Обмен по площадкам'});
 await expect(region).toContainText('обложку');
 await region.getByRole('button',{name:'Повторить проверку'}).click();
 await expect(region.getByRole('alert')).toContainText('привязку');
 await region.getByRole('button',{name:'Обновить статус'}).click();
 await expect(region.getByRole('alert')).toHaveCount(0);
 expect(retries).toBe(1);
 expect(f.mutations).toHaveLength(0);
});

test('@desktop @phone правка описания не зависит от доступности галереи связанной WB',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true});
 const media=f.media.find(row=>row.variantId===10)!;
 const blank={enabled:false,mode:'create',existingId:'',category:{id:'',name:''}};
 const wb={...blank,mode:'link',existingId:'716',article:'891-D11',category:{id:'6627',name:'Комнатные растения'}};
 const plan={variants:[{variantId:10,photoOrder:[{url:media.url,marketplaceOnly:false}],marketplace:{article:"",name:"",description:"",brand:"",model:"",tnved:"",units:1,ozon:blank,wb}}]};
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{config:plan,links:{10:{wb:'716'}},articles:{10:{wb:wb.article}},barcodes:{},publicationMode:'live',publications:[]}}));
 await page.route('**/api/v1/admin/products/1/marketplace-gallery?*',route=>route.fulfill({json:{cards:{},errors:{wb:'Фото временно недоступны'}}}));
 await open(page);
 const e=await edit(page);
 await expect(e.locator('#product-media')).toContainText('Фото временно недоступны');
 await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Новый текст без замены фотографий');
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(e).toHaveCount(0);
 const commits=f.mutations.filter(m=>m.path.endsWith('/editor-commit'));
 expect(commits).toHaveLength(1);
 expect(commits[0].body.config.variants.find((v:any)=>v.variantId===10).preserveGalleries).toContain('wb');
});

test('@desktop @phone отделение варианта открывает новую карточку после подтверждения',async({page})=>{
 const f=await fixture(page);
 const requests:unknown[]=[];
 await page.route('**/api/v1/admin/products/detach-variant',async route=>{
   requests.push(route.request().postDataJSON());
   const [moved]=f.variants.get(1)!.splice(1,1);
   f.products.push(product(3));
   f.variants.set(3,[{...moved,productId:3}]);
   f.products[0].editorRevision++;
   await route.fulfill({status:201,json:{productId:3,variantId:moved.id}});
 });
 await open(page);
 const e=await edit(page);
 await e.locator('.editor-variant-card').getByRole('button',{name:/^D17/}).click();
 const detach=e.getByRole('button',{name:'Отделить вариант',exact:true});
 await detach.click();
 const dialog=page.getByRole('alertdialog');
 await expect(dialog).toContainText('Артикул 11');
 await dialog.getByRole('button',{name:'Отмена'}).click();
 expect(requests).toHaveLength(0);
 await detach.click();
 await dialog.getByRole('button',{name:'Отделить вариант',exact:true}).click();
 await expect(page).toHaveURL(/product=3\b/);
 await expect(e.locator('.editor-variant-card')).toHaveCount(1);
 await expect(e.locator('.editor-variant-card')).toContainText('D17');
 await expect(detach).toHaveCount(0);
 expect(requests).toEqual([{productId:1,variantId:11,revision:0}]);
});
