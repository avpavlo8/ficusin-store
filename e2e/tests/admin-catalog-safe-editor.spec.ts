import {expect,test,type Page} from '@playwright/test';
import {owner} from './helpers';
const categories=[{id:1,parentId:null,name:'Растения',slug:'plants',sortOrder:1,productsCount:0},{id:2,parentId:1,name:'Аглаонемы',slug:'aglaonema',sortOrder:2,productsCount:2}];
const passport={origin:'',lighting:'Рассеянный свет',watering:'Умеренный',humidity:'',temperature:'',soil:'',fertilizer:'',repotting:'',careDifficulty:'',growthRate:'',matureSize:'',toxicity:'',problems:'',pests:'',faq:[]};
const product=(id:number)=>({id,sabyCode:'',slug:`plant-${id}`,name:id===1?'Аглаонема Мария':id===2?'Хлорофитум':`Растение ${id}`,latinName:'Aglaonema',shortDescription:'Старое краткое описание',description:id===2?'':'Описание растения',careInstructions:'Уход',status:'draft',featured:false,image:'/assets/hero-monstera.webp',price:1490,stock:0,sku:String(id),variantLabel:'D11',wholesaleMinQty:1,passport,importantWarnings:[],externalIds:[],attributes:{light:'diffused'},categoryId:2,catalogSection:'plants',variantCount:2,updatedAt:'2026-10-15T12:00:00Z'});
const schema=[{id:1,code:'light',name:'Освещение',dataType:'enum',unit:'',options:['diffused'],optionLabels:{diffused:'Рассеянный свет'},audience:'customer',scope:'product',required:false,filterable:true,showOnPdp:true,keyCharacteristic:true,badge:false,sortOrder:1}];
const effective=['length_cm','width_cm','height_cm','weight_grams'].map((code,i)=>({id:i+2,code:`package_${code}`,name:['Длина упаковки','Ширина упаковки','Высота упаковки','Вес упаковки'][i],unit:i===3?'г':'см',dataType:'number',scope:'variant',audience:'technical',active:true,excluded:false,required:false,options:[],global:true}));
effective.push(...['length_cm','width_cm','height_cm'].map((code,i)=>({id:20+i,code:`package_winter_${code}`,name:['Длина зимней упаковки','Ширина зимней упаковки','Высота зимней упаковки'][i],unit:'см',dataType:'number',scope:'variant',audience:'technical',active:true,excluded:false,required:false,options:[],global:false})));
const size=(id:number,pid:number,label:string)=>({id,productId:pid,sku:String(id),label,price:1490,stock:0,wholesaleMinQty:1,active:false,archived:false,sabyId:`fixture-saby-${id}`,attributes:{pot_diameter_cm:Number(label.slice(1)),height_cm:40,package_length_cm:20,package_width_cm:20,package_height_cm:50,package_weight_grams:1000},externalIds:[{provider:'saby',type:'id',externalId:`fixture-saby-${id}`}],images:[],stockSource:'saby'});
async function fixture(page:Page,{total=2,failSave=false,loseCreateResponse=false,sharedGalleryPhoto=false,variantGalleryPhoto=false,loseProductCopyResponse=false,variantTasks=[] as string[],role='owner' as 'owner'|'administrator'|'manager',removeAction='deleted' as 'deleted'|'archived',failRemove=false}={}){
 let products=Array.from({length:total},(_,i)=>product(i+1));if(variantTasks.length)Object.assign(products[0],{variantTasks});const variants=new Map(products.map(p=>[p.id,[size(p.id*10,p.id,'D11'),size(p.id*10+1,p.id,'D17')]]));const updates:Array<Record<string,any>>=[],calls:string[]=[],plans=new Map<number,any>(),creations=new Map<string,any>(),mutations:Array<{path:string;method:string;body:any}>=[];let nextId=1000;
 let nextMediaId=100000;
 const media:Array<{id:number;productId:number;variantId?:number;url:string;primary:boolean;sortOrder:number}>=products.map(p=>({id:p.id*100,productId:p.id,url:p.image,primary:true,sortOrder:0}));
 if(sharedGalleryPhoto)media.push({id:++nextMediaId,productId:1,url:'/assets/hero-monstera.webp?photo=own',primary:false,sortOrder:1});
 if(variantGalleryPhoto)media.push({id:++nextMediaId,productId:1,variantId:10,url:'/assets/hero-monstera.webp?photo=variant',primary:true,sortOrder:0});
 await page.route('**/api/v1/**',async route=>{const req=route.request(),path=new URL(req.url()).pathname,method=req.method();calls.push(path);if(path.endsWith('/editor-uploads'))return route.fulfill({status:201,json:{token:'fixture-upload'}});if(!['GET','HEAD'].includes(method)&&!path.endsWith('/pricing/preview'))mutations.push({path,method,body:req.postDataJSON()});const send=(body:unknown,status=200)=>route.fulfill({status,json:body});
 if(path==='/api/v1/auth/me')return send({user:{...owner.user,adminRole:role}});
 if(path==='/api/v1/admin/dashboard')return send({user:{fullName:'Владелец'},role,permissions:['dashboard.read','products.read','products.edit','products.manage','products.variants.attach',...(role==='owner'?['integrations.edit','catalog.delete']:[])],dashboard:{products:products.length,variants:products.length*2,orders:0,customers:0,wholesalePending:0,lastSync:null,recentOrders:[]}});
 if(path==='/api/v1/admin/products'&&method==='GET')return send({products});
 const currentProduct=path.match(/\/admin\/products\/(\d+)$/);
 if(currentProduct&&method==='GET')return send({product:products.find(p=>p.id===Number(currentProduct[1]))});
 const atomic=path.match(/\/admin\/products\/(\d+)\/editor-commit$/);
 if(atomic && method==='POST'){
  const id=Number(atomic[1]), command=req.postDataJSON();
  const p=products.find(row=>row.id===id)!;
  if((p as any).editorSaveId===command.saveId)return send({product:p,archived:[]});
  if(command.baseSaveId!==((p as any).editorSaveId||''))return send({error:'Карточка изменилась'},409);
  if(failSave)return send({error:'Ошибка сохранения'},500);
  if(loseProductCopyResponse){loseProductCopyResponse=false;return send({error:'Ответ сохранения потерян'},500);}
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
   const own=media.filter(row=>row.productId===id&&row.variantId===variantId);
   const wanted=g.photos.map((ref:{mediaId:number;upload?:string},i:number)=>{
    let row=own.find(item=>item.id===ref.mediaId);
    if(!row){const src=media.find(item=>item.id===ref.mediaId);row={id:++nextMediaId,productId:id,variantId,url:src?.url||String(ref.upload),primary:false,sortOrder:0};media.push(row);}
    row.primary=i===0;row.sortOrder=i;return row.id;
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
  Object.assign(p,{editorSaveId:command.saveId,editorSavedAt:new Date().toISOString()});return send({product:p,archived,variantIds:Object.fromEntries(ids)});
 }
 if(path==='/api/v1/admin/products'&&method==='POST'){const body=req.postDataJSON();if(body.creationId&&creations.has(body.creationId))return send({product:creations.get(body.creationId)});const p={...product(++nextId),...body,image:'',price:body.priceMinor/100,status:'draft'};products.push(p);variants.set(p.id,[{...size(++nextId,p.id,'Основной'),externalIds:[],price:p.price,attributes:body.variantAttributes}]);if(body.creationId)creations.set(body.creationId,p);if(loseCreateResponse){loseCreateResponse=false;return send({error:'Ответ создания потерян'},503)}return send({product:p});}
 if(path==='/api/v1/admin/catalog-editor/references'&&new URL(req.url()).searchParams.get('kind')==='existing'){
  const q=new URL(req.url()).searchParams,channel=q.get('channel'),offerId=q.get('q'),productId=channel==='ozon'?'221':'331';
  const ids={productId,offerId};const reference={id:'12',name:'Горшечные',typeId:channel==='ozon'?34:0};
  return send({data:{card:ids,editor:{externalIds:ids,card:{name:`Товар ${channel}`,description:`Описание ${channel}`,marketplace:{name:'',description:'',brand:'Фикусин',tnved:'',model:'',units:1},channel:{category:reference,attributes:{}}}}}});
 }
 if(path==='/api/v1/admin/catalog-editor/references'&&new URL(req.url()).searchParams.get('channel')!=='saby')return send({data:{result:[],data:[]}});
 if(path==='/api/v1/admin/catalog-editor/references')return send({categories:[{id:'fixture-category',name:'Тестовая категория СБИС'}],folders:[{id:'fixture-folder',name:'Тестовый раздел СБИС'}]});
 if(path==='/api/v1/admin/flowwow/references')return send({data:[]});
 if(path==='/api/v1/admin/products/editor-sync')return send({products:[]});
 if(path.endsWith('/editor-plan/sync-existing')&&method==='POST')return send({queued:0});
 const planMatch=path.match(/\/products\/(\d+)\/editor-plan$/);if(planMatch){const id=Number(planMatch[1]);if(method==='PUT'){plans.set(id,req.postDataJSON().config)};return send({config:plans.get(id)||{variants:[]},publications:[],links:{},barcodes:{},publicationMode:'disabled'});}
 if(path==='/api/v1/admin/catalog-editor/settings')return send({values:{'cdek.packaging_season':'summer'}});
 if(path==='/api/v1/admin/settings')return role==='owner'?send({values:{'cdek.packaging_season':'summer'}}):send({error:'Недостаточно прав'},403);
 if(path==='/api/v1/admin/procurement/pricing/preview')return send({quotes:{wb:{priceRub:2490,missing:[]},ozon:{priceRub:2990,missing:[]}}});
 if(path==='/api/v1/admin/categories')return send({categories});
 if(/\/categories\/\d+\/attributes$/.test(path))return send({attributes:[...schema,...effective,...[{code:'pot_diameter_cm',name:'Диаметр горшка'},{code:'height_cm',name:'Высота'}].map((f,i)=>({...schema[0],...f,id:40+i,dataType:'number',unit:'см',scope:'variant',options:[]}))]});
 if(/\/categories\/\d+\/effective-attributes$/.test(path))return send({attributes:effective});
 const rows=path.match(/\/products\/(\d+)\/variants$/);if(rows)return send({variants:variants.get(Number(rows[1]))||[]});
 const mediaRoute=path.match(/\/(products|variants)\/(\d+)\/media(?:\/(copy|order|\d+)(?:\/(primary))?)?$/);
 if(mediaRoute){const [,kind,rawId,action,primary]=mediaRoute;const id=Number(rawId);const belongs=(row:typeof media[number])=>kind==='products'?row.productId===id:row.variantId===id;
  if(method==='GET')return send({media:media.filter(belongs).sort((a,b)=>Number(b.primary)-Number(a.primary)||a.sortOrder-b.sortOrder)});
  if(action==='order'&&method==='PUT'){const {mediaIds,primaryId}=req.postDataJSON(); for(const row of media.filter(belongs).filter(row=>kind==='variants'||row.variantId===undefined)){row.sortOrder=mediaIds.indexOf(row.id);row.primary=row.id===primaryId;}return route.fulfill({status:204});}
  if(action==='copy'&&method==='POST'){const source=media.find(row=>row.id===req.postDataJSON().mediaId);const productId=kind==='products'?id:[...variants.values()].flat().find(row=>row.id===id)?.productId;if(!source||source.productId!==productId)return send({error:'Фотография этого товара не найдена'},404);const owned=media.filter(row=>belongs(row)&&(kind==='variants'||row.variantId===undefined));const copy={...source,id:++nextMediaId,variantId:kind==='variants'?id:undefined,primary:owned.length===0,sortOrder:owned.length};media.push(copy);if(kind==='products'&&loseProductCopyResponse){loseProductCopyResponse=false;return send({error:'Ответ копирования потерян'},500);}return send({media:copy},201);}
  if(primary){for(const row of media.filter(belongs))row.primary=row.id===Number(action);return send({ok:true});}
  if(method==='DELETE'){const index=media.findIndex(row=>belongs(row)&&row.id===Number(action));if(index>=0)media.splice(index,1);return send({ok:true});}
  return send({error:'Unmocked media mutation'},400);
 }
 if(path==='/api/v1/admin/collection-definitions')return send({collections:[{id:1,title:'Для тёмной комнаты',slug:'shade',active:true,mode:'dynamic',rules:[{attribute:'light',operator:'eq',value:'diffused'}],products:[1],coverImage:'/assets/hero-monstera.webp',sortOrder:1}]});
 if(path.endsWith('/collection-definitions/preview'))return send({products:products.map(p=>p.id)});
 if(path==='/api/v1/admin/attributes')return send({attributes:schema.map(a=>({...a,active:true,options:[{code:'diffused',label:'Рассеянный свет',active:true}]}))});
 if(path==='/api/v1/admin/catalog-filters')return send({filters:[]});if(path.endsWith('/reviews'))return send({reviews:[]});
 if(path.endsWith('/products/publish'))return send({published:[1],blocked:[{productId:2,name:'Хлорофитум',reason:'Нет активного размера'}]});
 const update=path.match(/\/products\/(\d+)$/);if(update&&method==='DELETE'){const id=Number(update[1]);if(failRemove)return send({error:'Удаление временно недоступно'},503);if(removeAction==='deleted')products=products.filter(p=>p.id!==id);else products=products.map(p=>p.id===id?{...p,status:'archived'}:p);return send({productId:id,action:removeAction})}if(update&&method==='PATCH'){const id=Number(update[1]),body=req.postDataJSON();updates.push({id,body});if(failSave)return send({error:'Ошибка сохранения'},500);for(const v of body.variants||[]){const current=variants.get(id)||[];const old=current.find(x=>x.id===v.id);if(v.remove){if(old?.sabyId||old?.externalIds?.length){Object.assign(old,{active:false,archived:true})}else if(old){current.splice(current.indexOf(old),1);for(const photo of media.filter(row=>row.variantId===v.id)){if(photo.primary&&!media.some(row=>row.productId===id&&!row.variantId&&row.url===photo.url)){photo.variantId=undefined;photo.primary=!media.some(row=>row!==photo&&row.productId===id&&!row.variantId&&row.primary);}else media.splice(media.indexOf(photo),1);}}continue;}if(old)Object.assign(old,v,{price:typeof v.priceMinor==='number'?v.priceMinor/100:old.price,attributes:{...old.attributes,...v.attributes}});else current.push({...size(++nextId,id,v.label),...v,id:nextId,price:v.priceMinor/100});variants.set(id,current)}const i=products.findIndex(p=>p.id===id);const {variants:_,...patch}=body;products[i]={...products[i],...patch};return send({product:products[i]})}
 return send({});});return{updates,calls,variants,plans,mutations,creations,media,products};
}
async function open(page:Page){await page.goto('/admin?section=products');await expect(page.locator('table.products tbody tr').first()).toBeVisible()}
async function edit(page:Page){await page.getByRole('link',{name:'Аглаонема Мария',exact:true}).click();const editor=page.locator('.editor-page');await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();return editor}

async function sabyFields(editor:ReturnType<Page['locator']>){
 for(const [label,name] of [['Категория в СБИС','Тестовая категория СБИС'],['Раздел в СБИС','Тестовый раздел СБИС']]){
  await editor.getByRole('combobox',{name:label,exact:true}).click();await editor.locator('.editor-reference-options').getByRole('button',{name,exact:true}).click();
  await expect(editor.getByRole('combobox',{name:label,exact:true})).toHaveValue(name);
 }
}
async function fillPackaging(editor:ReturnType<Page['locator']>){
 for(const season of ['летней упаковки','зимней коробки']){
  for(const dimension of ['Длина','Ширина','Высота'])await editor.getByLabel(`${dimension} ${season}, см`,{exact:true}).fill('30');
 }
 await editor.getByLabel('Вес, кг',{exact:true}).fill('1');
}
async function nextCreationStep(editor:ReturnType<Page['locator']>){
 await editor.getByRole('button',{name:'Далее',exact:true}).click();
 await expect(editor.getByRole('navigation',{name:'Шаги создания товара'}).locator('[aria-current="step"]')).toHaveText('Маркетплейсы');
}
async function chooseCategory(editor:ReturnType<Page['locator']>){await editor.getByRole('combobox',{name:'Найти категорию'}).fill('Аглаонемы');await editor.locator('.category-picker-list').getByRole('button',{name:'Растения / Аглаонемы',exact:true}).click();}
const savedMessages=new WeakMap<object,string>();
async function saveEditor(editor:ReturnType<Page['locator']>){
 const page=editor.page(),url=page.url();await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 const siteOnly=page.getByRole('button',{name:'Сохранить на сайте',exact:true}),notice=page.locator('.catalog-action-notice');
 await expect(siteOnly.or(notice)).toBeVisible({timeout:15000});
 if(await siteOnly.isVisible())await siteOnly.click();
 await expect(editor).toHaveCount(0,{timeout:15000});await expect(notice).toContainText('Изменения товара сохранены');savedMessages.set(editor,await notice.innerText());
 // Subsequent assertions explicitly reopen the card; Save itself returns to the list.
 await page.goto(url);await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
}
async function expectCreated(page:Page,id:number){await expect(page.locator('.editor-page')).toHaveCount(0,{timeout:15000});await expect(page.locator('.catalog-action-notice')).toContainText('Изменения товара сохранены');await page.goto(`/admin?section=products&product=${id}`);await expect(page.locator('.editor-page').getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();}


async function manualCollection(page:Page,fail=false){
 await fixture(page);
 let collection={id:1,title:'Ручная подборка',slug:'manual',note:'',coverUrl:'/assets/hero-monstera.webp',active:false,mode:'manual',rules:[],products:[1],sortOrder:1};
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
 await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await e.getByLabel('Название товара *',{exact:true}).fill('Черновик с поздними категориями');await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill('11.3');await e.getByLabel('Высота',{exact:true}).fill('40');await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1490.99');await fillPackaging(e);
 hold=true;await page.reload();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Черновик с поздними категориями');await expect.poll(()=>categoryRequests).toBeGreaterThan(0);await expect.poll(()=>schemaRequests).toBeGreaterThan(0);const create=e.getByRole('button',{name:'Далее',exact:true});await expect(create).toBeDisabled();expect(f.creations.size).toBe(0);
 releaseCategories();await expect(e.getByRole('combobox',{name:'Найти категорию'})).toHaveValue('Растения / Аглаонемы');await expect(create).toBeDisabled();expect(f.creations.size).toBe(0);releaseSchema();hold=false;await expect(create).toBeEnabled();await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();await page.getByRole('button',{name:'Добавить товар',exact:true}).click();await expect(create).toBeEnabled();await nextCreationStep(e);await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expectCreated(page,1001);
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

test('@desktop @phone creation destinations use article first and keep gallery on the product step',async({page},testInfo)=>{
 await fixture(page);await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');
 await expect(e.getByRole('button',{name:'Далее',exact:true})).toBeDisabled();
 await e.getByLabel('Название товара *',{exact:true}).fill('Тест шагов');
 await chooseCategory(e);await sabyFields(e);await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1250');await fillPackaging(e);
 await e.getByLabel('Название товара *',{exact:true}).scrollIntoViewIfNeeded();
 await page.screenshot({path:testInfo.outputPath('compact-product.png')});
 await nextCreationStep(e);
 for (const title of ['Ozon','Wildberries','Flowwow']) {
  const region=e.getByRole('region',{name:title,exact:true});
  await expect(region.getByRole('textbox',{name:`Артикул ${title}`,exact:true})).toHaveValue('');
  await expect(region.getByRole('button',{name:`Создать на ${title}`,exact:true})).toBeDisabled();
 }
 await expect(e.getByRole('button',{name:'Проверить товар',exact:true})).toHaveCount(0);
 await expect(e.getByText('Обложка',{exact:true})).toHaveCount(0);
 await page.screenshot({path:testInfo.outputPath('compact-marketplaces.png')});
 await expect(e.locator('.editor-save-actions').getByRole('button',{name:'Создать товар',exact:true})).toBeEnabled();
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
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
 await e.getByLabel('Название товара *',{exact:true}).fill('Новый фикус');await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill('11.3');await e.getByLabel('Высота',{exact:true}).fill('40');await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1490.99');await fillPackaging(e);
 await page.reload();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Новый фикус');expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products')).toHaveLength(0);
 await nextCreationStep(e);await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expectCreated(page,1001);await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();await expect(e.getByLabel('Диаметр горшка',{exact:true})).toHaveValue('11.3');expect(f.plans.get(1001).variants[0].saby.category.id).toBe('fixture-category');expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products')).toHaveLength(1);
});

test('@desktop @phone a completed creation starts a fresh draft and never overwrites the first product',async({page})=>{
 const f=await fixture(page);await open(page);const e=page.locator('.editor-page');
 for(const [index,name] of ['Первый новый товар','Второй новый товар'].entries()){
  await page.getByRole('button',{name:'Добавить товар',exact:true}).click();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('');
  await e.getByLabel('Название товара *',{exact:true}).fill(name);await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill(String(12+index));await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill(String(1500+index));
  await fillPackaging(e);await nextCreationStep(e);await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expectCreated(page,1001+index*2);await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
  expect(await page.evaluate(()=>localStorage.getItem('ficusin:product-creation-draft:v1'))).toBeNull();
  expect(await page.evaluate(id=>JSON.parse(localStorage.getItem(`ficusin:product-edit-draft:v1:${id}`)!).name,1001+index*2)).toBe(name);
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
 const f=await fixture(page,{loseCreateResponse:true});await open(page);await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await e.getByLabel('Название товара *',{exact:true}).fill('Один товар после потери ответа');await chooseCategory(e);await sabyFields(e);await e.getByLabel('Диаметр горшка',{exact:true}).fill('12');await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1500');await fillPackaging(e);await nextCreationStep(e);await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expect(e.getByRole('alert').filter({hasText:'Ответ создания потерян'})).toBeVisible();expect(f.creations.size).toBe(1);
 const first=f.mutations.find(r=>r.path==='/api/v1/admin/products')!.body.creationId;expect(first).toMatch(/^[0-9a-f-]{36}$/);await page.reload();await nextCreationStep(e);await e.getByRole('button',{name:'Создать товар',exact:true}).click();await expectCreated(page,1001);expect(f.creations.size).toBe(1);expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products').map(r=>r.body.creationId)).toEqual([first,first]);expect(f.variants.get(1001)).toHaveLength(1);
});

test('@desktop closing route editor keeps the autosaved draft without a confirmation',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Несохранённый текст');let dialogs=0;page.on('dialog',d=>{dialogs++;void d.dismiss()});await e.getByRole('button',{name:'Закрыть редактор',exact:true}).click();await expect(e).toHaveCount(0);await edit(page);await expect(e.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Несохранённый текст');expect(dialogs).toBe(0);expect(f.updates).toHaveLength(0);
});

test('@desktop required site price prevents a server write',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('');await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeDisabled();await expect(e.locator('#editor-required-summary')).toContainText('Цена на сайте');expect(f.updates).toHaveLength(0);expect(f.plans.size).toBe(0);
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
  const products=[1,2].map(id=>({...product(id),name:'Арека',latinName:differentIdentity&&id===2?'Chamaedorea elegans':'Chrysalidocarpus lutescens',description:'Одинаковое описание',status:'published',shortDescription:id===1?'Основной текст':'Старый текст',heightClass:id===1?'high':'low'}));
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
  const f = await fixture(page);
  if (published) await page.route('**/api/v1/admin/products', route => route.fulfill({json:{products:[1,2].map(id=>({...product(id),status:'published'}))}}));
  let merges = 0;
  await page.route('**/api/v1/admin/products/merge*', route => { merges++; return route.fulfill({json:{}}); });
  await open(page);
  await page.getByRole('checkbox',{name:'Выбрать Аглаонема Мария',exact:true}).check();
  await page.getByRole('checkbox',{name:'Выбрать Хлорофитум',exact:true}).check();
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


test('@desktop @phone Save persists the common cover once and copies only the inherited variant photograph',async({page})=>{
 const f=await fixture(page,{sharedGalleryPhoto:true});await open(page);const e=await edit(page);await expect(e.locator('.editor-gallery img')).toHaveCount(2);await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1600');await saveEditor(e);
 const copies=f.mutations.find(r=>r.path.endsWith('/editor-commit'))!.body.galleries;expect(copies.map((g:any)=>g.photos)).toEqual([[{mediaId:100001}],[{mediaId:100001}]]);expect(f.media.filter(row=>row.productId===1&&row.url==='/assets/hero-monstera.webp')).toHaveLength(1);
 for(const variantId of [10,11]){const own=f.media.filter(row=>row.variantId===variantId);expect(own).toHaveLength(1);expect(own[0].url).toBe('/assets/hero-monstera.webp?photo=own');}
 const ids=f.media.map(row=>row.id);await saveEditor(e);expect(f.media.map(row=>row.id)).toEqual(ids);expect(f.mutations.filter(r=>r.path.endsWith('/editor-commit')).at(-1)?.body.galleries).toEqual([]);
 await page.reload();await expect(e.locator('.editor-gallery img')).toHaveCount(2);await e.locator('.editor-variant-card').getByRole('button',{name:/^D17/}).click();await expect(e.locator('.editor-gallery img')).toHaveCount(2);expect(f.media.filter(row=>row.variantId===10)).toHaveLength(1);
});

test('@desktop copies pictures before removing their source rows',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true});
 await open(page);const e=await edit(page);
 await page.evaluate(()=>{
  const key='ficusin:product-edit-draft:v1:1';
  const draft=JSON.parse(localStorage.getItem(key)!);
  const oldCover=draft.media[0];
  draft.cover=draft.variants[0].media[0];
  draft.media=[draft.cover];
  draft.variants[0].media=[oldCover];
  draft.variants[0].mediaCustomized=true;
  localStorage.setItem(key,JSON.stringify(draft));
 });
 await page.reload();
 await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(e).toHaveCount(0);
 const shared=f.media.filter(row=>row.productId===1&&!row.variantId);
 expect(shared.map(row=>row.url)).toEqual(['/assets/hero-monstera.webp?photo=variant']);
 expect(f.media.filter(row=>row.variantId===10).map(row=>row.url)).toEqual(['/assets/hero-monstera.webp']);
 expect(f.mutations.filter(r=>r.path.endsWith('/editor-commit'))).toHaveLength(1);
});

test('@desktop recovers a draft cover whose saved photo now has a different row ID',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true});
 await open(page);const e=await edit(page);
 await e.getByRole('button',{name:'Удалить обложку',exact:true}).click();
 await expect(e.locator('.editor-gallery-cover img')).toHaveAttribute('src',/photo=variant/);
 f.media.find(row=>row.variantId===10)!.id=900001;
 await page.reload();
 await expect(e.locator('.editor-gallery-cover img')).toHaveAttribute('src',/photo=variant/);
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(e).toHaveCount(0);
 expect(f.mutations.find(row=>row.path.endsWith('/editor-commit'))?.body.galleries[0].photos).toEqual([{mediaId:900001}]);
 expect(f.media.filter(row=>row.productId===1&&!row.variantId).map(row=>row.url)).toEqual(['/assets/hero-monstera.webp?photo=variant']);
});

test('@desktop retrying a failed commit reuses the operation ID and installs the gallery once',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true,loseProductCopyResponse:true});
 await open(page);const e=await edit(page);
 await e.getByRole('button',{name:'Удалить обложку',exact:true}).click();
 await expect(e.locator('.editor-gallery-cover img')).toHaveAttribute('src',/photo=variant/);
 const save=e.getByRole('button',{name:'Сохранить',exact:true});
 await save.click();
 await expect(e.getByText('Ответ сохранения потерян. HTTP 500', {exact:false})).toBeVisible();
 expect(f.plans.size).toBe(0);
 await save.click();
 await expect(e).toHaveCount(0);
 expect(new Set(f.mutations.filter(row=>row.path.endsWith('/editor-commit')).map(row=>row.body.saveId)).size).toBe(1);
 expect(f.media.filter(row=>row.productId===1&&!row.variantId).map(row=>row.url)).toEqual(['/assets/hero-monstera.webp?photo=variant']);
 expect(f.mutations.filter(({path})=>path.endsWith('/editor-commit'))).toHaveLength(2);
});

test('@desktop preserves a cover taken from the second photo of a deleted variant',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true});
 const removing=f.variants.get(1)![0];
 removing.sabyId='';removing.externalIds=[];
 f.media.push({id:900002,productId:1,variantId:10,url:'/assets/hero-monstera.webp?photo=new-cover',primary:false,sortOrder:1});
 await open(page);const e=await edit(page);
 const cover=e.locator('.editor-gallery-cover img');
 await e.locator('.editor-photo-thumb').nth(1).press('Alt+ArrowLeft');
 await e.locator('.editor-photo-thumb').first().press('Alt+ArrowLeft');
 await expect(cover).toHaveAttribute('src',/photo=new-cover/);
 await e.getByRole('button',{name:'Удалить вариант D11',exact:true}).click();
 await saveEditor(e);
 expect(f.variants.get(1)!.some(row=>row.id===10)).toBe(false);
 expect(f.media.filter(row=>row.productId===1&&!row.variantId&&row.primary).map(row=>row.url)).toEqual(['/assets/hero-monstera.webp?photo=new-cover']);
 const cmd=f.mutations.find(row=>row.path.endsWith('/editor-commit'))!.body;
 expect(cmd.remove).toEqual([10]);expect(cmd.galleries[0].photos[0].mediaId).toBe(900002);
 const retained=f.media.find(row=>row.id===100001);
 expect(retained?.variantId).toBeUndefined();
 expect(retained).toBeTruthy();
 await page.reload();
 await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
 await saveEditor(e);
 expect(f.media.some(row=>row.id===100001)).toBe(true);
 expect(f.media.filter(row=>row.productId===1&&!row.variantId&&row.primary).map(row=>row.url)).toEqual(['/assets/hero-monstera.webp?photo=new-cover']);
});

test('@desktop @phone seasonal packaging stays separate and survives reload',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);
 for(const [season,width] of [['летней упаковки','15'],['зимней коробки','20']]){await e.getByLabel(`Длина ${season}, см`,{exact:true}).fill('40');await e.getByLabel(`Ширина ${season}, см`,{exact:true}).fill(width);await e.getByLabel(`Высота ${season}, см`,{exact:true}).fill(width);}
 await saveEditor(e);expect(f.variants.get(1)?.[0].attributes).toMatchObject({package_length_cm:40,package_width_cm:15,package_height_cm:15,package_winter_length_cm:40,package_winter_width_cm:20,package_winter_height_cm:20});await page.reload();await expect(e.getByLabel('Ширина летней упаковки, см',{exact:true})).toHaveValue('15');await expect(e.getByLabel('Ширина зимней коробки, см',{exact:true})).toHaveValue('20');expect(await e.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true);
});

test('@desktop @phone Saby code chooses link intent and stays local before Save',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);
 await page.route('**/admin/saby/link-candidates?q=X1042',route=>route.fulfill({json:{candidates:[{code:'X1042',name:'Аглаонема из СБИС',missing:false,category:{id:'fixture-category',name:'Тестовая категория СБИС'},folder:{id:'fixture-folder',name:'Тестовый раздел СБИС'},channels:['wb']}]}}));
 const code=e.getByLabel('Код товара в СБИС',{exact:true});await expect(code).toBeVisible();
 await code.fill('Х1042');
 await expect(e.getByText('Аглаонема из СБИС · Wildberries · Связь применится при сохранении.')).toBeVisible();
 await expect(e.getByRole('combobox',{name:'Категория в СБИС',exact:true})).toHaveValue('Тестовая категория СБИС');
 await expect(e.getByRole('combobox',{name:'Раздел в СБИС',exact:true})).toHaveValue('Тестовый раздел СБИС');
 await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await e.getByRole('tab',{name:'Товар',exact:true}).click();await expect(code).toHaveValue('X1042');
 await expect(e.getByText(/^Штрихкод/)).toHaveCount(0);
 expect(f.mutations).toHaveLength(0);
});

test('@desktop Saby edits stay local until unified Save',async({page})=>{
 const f=await fixture(page);await open(page);const e=await edit(page);await sabyFields(e);expect(f.plans.size).toBe(0);expect(f.mutations).toHaveLength(0);await page.reload();await expect(e.getByRole('combobox',{name:'Категория в СБИС',exact:true})).toHaveValue('Тестовая категория СБИС');await saveEditor(e);expect(f.plans.get(1).variants[0].saby.category.id).toBe('fixture-category');expect(f.mutations.map(({path,method})=>({path,method}))).toEqual([{path:'/api/v1/admin/products/1/editor-commit',method:'POST'}]);
});

test('@desktop @phone late catalog snapshot cannot discard a route editor draft',async({page})=>{
 const f=await fixture(page);let release!:()=>void;const held=new Promise<void>(resolve=>{release=resolve});await page.route('**/api/v1/admin/products',async route=>{if(route.request().method()!=='GET')return route.fallback();await held;await route.fulfill({json:{products:[product(1),product(2)]}})});
 await page.goto('/admin?section=products');await page.getByRole('button',{name:'Добавить товар',exact:true}).click();const e=page.locator('.editor-page');await e.getByLabel('Название товара *',{exact:true}).fill('Новый фикус после задержки');release();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Новый фикус после задержки');await expect(page).toHaveURL(/create=1/);expect(f.mutations.filter(r=>r.path==='/api/v1/admin/products')).toHaveLength(0);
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

test('@desktop @phone Flowwow channel saves site-authoritative publication settings',async({page},testInfo)=>{
 const state=await fixture(page);
 await page.route('**/api/v1/admin/flowwow/references?*',route=>{const q=new URL(route.request().url()).searchParams;return route.fulfill({json:q.get('kind')==='categories'?{data:[{name:'Растения',subCategories:[{subCategoryId:101,name:'Горшечные'}]}]}:{data:[{field:'height',name:'Высота Flowwow',type:'measure',required:true,measure:[{id:3}]}]}})});
 await open(page);const editor=await edit(page);await editor.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 const channel=editor.getByRole('group',{name:'Настройки Flowwow',exact:true});
 const destination=channel.getByRole('button',{name:'Создать на Flowwow',exact:true});
 await expect(destination).toBeDisabled();
 await channel.getByLabel('Подкатегория Flowwow').selectOption('101');
 await channel.getByRole('spinbutton',{name:'Высота Flowwow: значение',exact:true}).fill('35');
 await destination.click();
 await expect(channel.getByRole('button',{name:'Flowwow · к созданию',exact:true})).toHaveAttribute('aria-pressed','true');
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
 await channel.scrollIntoViewIfNeeded();
 const tabbar=page.locator('.ws-tabbar');
 if(await tabbar.isVisible()){
  const save=await editor.getByRole('button',{name:'Сохранить',exact:true}).boundingBox();
  expect(save!.y+save!.height).toBeLessThanOrEqual((await tabbar.boundingBox())!.y);
 }
 await page.screenshot({path:testInfo.outputPath('flowwow-editor.png')});
 await editor.getByRole('tab',{name:'Товар',exact:true}).click();
 await expect(editor.getByLabel('Цена Flowwow, ₽',{exact:true})).toHaveValue('1490');
 await editor.getByRole('button',{name:'Вручную',exact:true}).click();
 await editor.getByLabel('Цена Flowwow, ₽',{exact:true}).fill('3450');
 await saveEditor(editor);
 const saved=state.mutations.filter(x=>x.path.endsWith('/editor-commit')&&x.method==='POST'&&!x.body.captureGallery).at(-1)?.body;
 expect(saved.saveId).toBeTruthy();expect(saved.config.variants[0].flowwow.enabled).toBe(true);expect(saved.config.variants[0].flowwow.category.id).toBe('101');expect(saved.config.variants[0].flowwow.priceMinor).toBe(345000);expect(saved.config.variants[0].flowwow.attributes.height).toEqual({val:35,measure:3});
});

for(const role of ['administrator','manager'] as const)test(`@desktop @phone ${role} has the full product editor`,async({page})=>{
 const f=await fixture(page,{role});await open(page);const e=await edit(page);
 await expect(e.getByLabel('Цена на сайте, ₽ *',{exact:true})).toBeEnabled();
 await e.getByText('Настройки варианта',{exact:true}).click();
 await expect(e.getByLabel('Оптовый минимум, шт.',{exact:true})).toBeEnabled();
 await expect(e.getByLabel('Код товара в СБИС',{exact:true})).toBeEnabled();
 await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1990.50');
 await e.getByLabel('Оптовый минимум, шт.',{exact:true}).fill('3');
 await e.getByLabel('Высота',{exact:true}).fill('46');
 await expect(e.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('2490');
 await expect(e.getByLabel('Цена Ozon, ₽',{exact:true})).toHaveValue('2990');
 expect(f.calls).toContain('/api/v1/admin/catalog-editor/settings');expect(f.calls).toContain('/api/v1/admin/procurement/pricing/preview');expect(f.calls).not.toContain('/api/v1/admin/settings');
 await e.getByRole('button',{name:'Вручную',exact:true}).click();
 await e.getByLabel('Цена Wildberries, ₽',{exact:true}).fill('2700');await e.getByLabel('Цена Ozon, ₽',{exact:true}).fill('3150');
 await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 await expect(e.getByRole('textbox',{name:'Артикул Ozon',exact:true})).toBeEnabled();
 await e.getByRole('tab',{name:'Товар',exact:true}).click();
 await e.getByRole('button',{name:'+ Добавить вариант',exact:true}).click();
 await e.getByLabel('Диаметр горшка',{exact:true}).fill('24');await sabyFields(e);
 await saveEditor(e);
 const changed=f.updates[0].body.variants.find((v:any)=>v.id===10);
 expect(changed.priceMinor).toBe(199050);expect(changed.wholesaleMinQty).toBe(3);expect(changed.attributes.height_cm).toBe(46);
 expect(f.updates[0].body.variants.find((v:any)=>v.id<0).label).toBe('D24');
 expect(f.variants.get(1)!.filter(v=>!v.archived)).toHaveLength(3);
 expect(f.mutations.filter(x=>x.path.endsWith('/editor-commit')&&x.method==='POST'&&!x.body.captureGallery)).toHaveLength(1);
 expect(f.mutations.filter(x=>x.path.endsWith('/editor-plan/sync-existing'))).toHaveLength(0);
 expect(f.plans.get(1).variants).toHaveLength(3);
 const plan=f.plans.get(1).variants.find((v:any)=>v.variantId===10);expect(plan.wbPrice).toBe('2700');expect(plan.ozonPrice).toBe('3150');
});

for (const role of ['administrator', 'manager'] as const) {
  test(`@desktop ${role} saves Saby, Ozon and Wildberries links in the card editor`, async ({page}) => {
    const f = await fixture(page, {role});
    await open(page);
    const editor = await edit(page);
    await editor.getByLabel('Код товара в СБИС', {exact: true}).fill('X100');
    await editor.getByRole('tab', {name: 'Маркетплейсы', exact: true}).click();
    for (const [channel, article] of [['Ozon', 'ozon-card'], ['Wildberries', 'wb-card']]) {
      const input=editor.getByLabel(`Артикул ${channel}`, {exact: true});
      await input.fill(article);
      await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeDisabled();
      await input.locator('../..').getByRole('button',{name:'Проверить товар',exact:true}).click();
      await expect(editor.getByLabel(`Название ${channel}`,{exact:true})).toHaveValue(channel==='Ozon'?'Товар ozon':'Товар wb');
      await editor.getByLabel(`Описание ${channel}`,{exact:true}).fill(`Новое описание ${channel}`);
    }
    await saveEditor(editor);
    const plan = f.plans.get(1).variants.find((variant: {variantId: number}) => variant.variantId === 10);
    expect(plan.saby).toMatchObject({mode: 'link', existingCode: 'X100'});
    expect(plan.marketplace.ozon).toMatchObject({mode: 'link', existingId: 'id:221', content:{description:'Новое описание Ozon'}});
    expect(plan.marketplace.wb).toMatchObject({mode: 'link', existingId: '331', content:{description:'Новое описание Wildberries'}});
  });
}

test('@desktop @phone manager removes saved photos and archives a linked variant inside the editor',async({page})=>{
 const f=await fixture(page,{role:'manager',variantGalleryPhoto:true});await open(page);const e=await edit(page);
 const removePhoto=e.getByRole('button',{name:/^Удалить фото /}).first();await expect(removePhoto).toBeEnabled();await removePhoto.click();
 await e.getByRole('button',{name:'Удалить вариант D17',exact:true}).click();
 await saveEditor(e);
 const cmd=f.mutations.find(x=>x.path.endsWith('/editor-commit'))!.body;
 expect(cmd.galleries.find((g:any)=>g.variantId===10).photos).toEqual([]);expect(cmd.remove).toEqual([11]);
 expect(f.variants.get(1)!.find(v=>v.id===11)!.archived).toBe(true);
 expect(savedMessages.get(e)).toContain('В архиве из-за связей: D17');
 expect(f.mutations.filter(x=>x.path.endsWith('/editor-commit')&&x.method==='POST'&&!x.body.captureGallery)).toHaveLength(1);
});

test('@desktop administrator can open product creation through a direct URL',async({page})=>{
 await fixture(page,{role:'administrator'});await page.goto('/admin?section=products&create=1');
 await expect(page.locator('.editor-page').getByRole('button',{name:'Далее',exact:true})).toBeDisabled();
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

test('@desktop @phone saved price proposals require an explicit channel confirmation with the saved fingerprint',async({page})=>{
 await fixture(page);
 let approvals=0;
 let price={id:91,variantId:10,channel:'wb',targetId:'WB-price-fixture',priceMinor:250000,compareAtMinor:300000,expectedSitePriceMinor:149000,status:'draft',message:'Готово к проверке',fingerprint:'exact-price-snapshot',executionMode:'live',canApprove:true,canRetry:false,blockReason:''};
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{prices:[price],publicationMode:'live'}}));
 await page.route('**/api/v1/admin/products/1/editor-prices/91/approve',route=>{approvals++;expect(route.request().postDataJSON()).toEqual({fingerprint:'exact-price-snapshot'});price={...price,status:'queued',canApprove:false};return route.fulfill({json:price})});
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();const panel=e.getByRole('region',{name:'Подтверждение цен площадок'});
 await expect(panel.getByRole('button',{name:'Подтвердить цену',exact:true})).toBeEnabled();await expect(panel).toContainText('Базовая цена WB');expect(approvals).toBe(0);
 await saveEditor(e);await expect(panel.getByRole('button',{name:'Подтвердить цену',exact:true})).toBeEnabled();expect(approvals).toBe(0);
 await panel.getByRole('button',{name:'Подтвердить цену',exact:true}).click();await expect(panel).toContainText('В очереди');expect(approvals).toBe(1);
 await e.getByRole('tab',{name:'Товар',exact:true}).click();await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();expect(approvals).toBe(1);
});

test('@desktop price confirmation conflict remains visible and never discards the unsaved editor draft',async({page})=>{
 await fixture(page);
 let approvals=0;
 const price={id:92,variantId:10,channel:'avito',targetId:'AVITO-price-fixture',priceMinor:250000,compareAtMinor:null,expectedSitePriceMinor:149000,status:'draft',message:'Готово',fingerprint:'stale-snapshot',executionMode:'live',canApprove:true,canRetry:false,blockReason:''};
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{prices:[price],publicationMode:'live'}}));
 await page.route('**/api/v1/admin/products/1/editor-prices/92/approve',route=>{approvals++;return route.fulfill({status:409,json:{error:'Предложение цены изменилось'}})});
 await open(page);const e=await edit(page);await e.getByLabel('Название товара *',{exact:true}).fill('Несохранённое имя');await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();const panel=e.getByRole('region',{name:'Подтверждение цен площадок'});
 await panel.getByRole('button',{name:'Подтвердить цену',exact:true}).click();await expect(panel.getByRole('alert')).toContainText('Предложение цены изменилось');expect(approvals).toBe(1);
 await e.getByRole('tab',{name:'Товар',exact:true}).click();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Несохранённое имя');
 await e.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1600');await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();await expect(panel.getByRole('button',{name:'Подтвердить цену',exact:true})).toBeDisabled();expect(approvals).toBe(1);
});

test('@desktop disabled publication keeps migrated price drafts unapproved',async({page})=>{
 await fixture(page);let approvals=0;
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{publicationMode:'disabled',prices:[{id:93,variantId:10,channel:'ozon',targetId:'OZON-migrated',priceMinor:250000,compareAtMinor:320000,expectedSitePriceMinor:149000,status:'draft',message:'Перенесённый черновик',fingerprint:'migrated',executionMode:'disabled',canApprove:false,canRetry:false,blockReason:'Отправка отключена'}]}}));
 await page.route('**/api/v1/admin/products/1/editor-prices/*/approve',route=>{approvals++;return route.fulfill({json:{}})});
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();const panel=e.getByRole('region',{name:'Подтверждение цен площадок'});await expect(panel).toContainText('Перенесённый черновик');await expect(panel).toContainText('Отправка цен отключена');await expect(panel.getByRole('button',{name:'Подтвердить цену',exact:true})).toHaveCount(0);expect(approvals).toBe(0);
});

test('@desktop mock price retry stays explicit and uses the operation fingerprint',async({page})=>{
 await fixture(page);let retries=0;
 let price={id:94,variantId:10,channel:'ozon',targetId:'OZON-local',priceMinor:250000,compareAtMinor:320000,expectedSitePriceMinor:149000,status:'failed',message:'Локальная ошибка',fingerprint:'exact-retry',executionMode:'mock',canApprove:false,canRetry:true,blockReason:''};
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{publicationMode:'mock',prices:[price]}}));
 await page.route('**/api/v1/admin/products/1/editor-prices/94/retry',route=>{retries++;expect(route.request().postDataJSON()).toEqual({fingerprint:'exact-retry'});price={...price,status:'queued',canRetry:false};return route.fulfill({json:price})});
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();const panel=e.getByRole('region',{name:'Подтверждение цен площадок'});await expect(panel).toContainText('Реальные цены площадок не меняются');expect(retries).toBe(0);await panel.getByRole('button',{name:'Повторить отправку',exact:true}).click();await expect(panel).toContainText('В очереди');expect(retries).toBe(1);
});


test('@desktop WB price confirmation shows the effective integer-discount price before approval',async({page})=>{
 await fixture(page);let approvals=0;
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{publicationMode:'live',prices:[{id:95,variantId:10,channel:'wb',targetId:'WB-rounded',priceMinor:150025,compareAtMinor:200000,expectedSitePriceMinor:149000,status:'draft',message:'Проверьте округление',fingerprint:'rounded-price',executionMode:'live',canApprove:true,canRetry:false,blockReason:''}]}}));
 await page.route('**/api/v1/admin/products/1/editor-prices/95/approve',route=>{approvals++;return route.fulfill({json:{}})});
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();const panel=e.getByRole('region',{name:'Подтверждение цен площадок'});
 await expect(panel.locator('div').filter({has:page.locator('dt').filter({hasText:'Расчётная цена'})}).last().locator('dd')).toContainText(/1\s?500,25/);
 await expect(panel.locator('div').filter({has:page.locator('dt').filter({hasText:'Скидка WB'})}).last().locator('dd')).toHaveText('24%');
 await expect(panel.locator('div').filter({has:page.locator('dt').filter({hasText:'Цена WB после округления скидки'})}).last().locator('dd')).toContainText(/1\s?520/);
 expect(approvals).toBe(0);
});


test('@desktop read-only price reconciliation keeps the frozen fingerprint after the site price changes',async({page})=>{
 const f=await fixture(page);f.variants.get(1)![0].price=1600;let checks=0;
 let price={id:96,variantId:10,channel:'wb',targetId:'WB-inflight',priceMinor:250000,compareAtMinor:300000,expectedSitePriceMinor:149000,status:'needs_attention',message:'Ответ не получен',fingerprint:'frozen-old-request',executionMode:'live',canApprove:false,canRetry:true,blockReason:''};
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{publicationMode:'live',prices:[price]}}));
 await page.route('**/api/v1/admin/products/1/editor-prices/96/retry',route=>{checks++;expect(route.request().postDataJSON()).toEqual({fingerprint:'frozen-old-request'});price={...price,status:'queued',canRetry:false};return route.fulfill({json:price})});
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();const panel=e.getByRole('region',{name:'Подтверждение цен площадок'});const check=panel.getByRole('button',{name:'Проверить результат',exact:true});await expect(check).toBeEnabled();await check.click();await expect(panel).toContainText('В очереди');expect(checks).toBe(1);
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
 await open(page);const e=await edit(page);const auto=e.getByRole('group',{name:'Режим цен маркетплейсов'}).getByRole('button',{name:'Авто',exact:true});await auto.click();release();await expect(auto).toHaveAttribute('aria-pressed','true');await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10).priceMode).toBe('auto');
});


test('@desktop saved manual marketplace amounts survive a fresh browser draft and Save unchanged',async({page})=>{
 const f=await fixture(page);f.plans.set(1,{variants:[{variantId:10,priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'}]});
 await open(page);let e=await edit(page);
 for(const [label,value] of [['Цена Wildberries, ₽','3210.25'],['Цена Ozon, ₽','4321.45']])await expect(e.getByLabel(label,{exact:true})).toHaveValue(value);
 await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10)).toMatchObject({priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'});
 await page.evaluate(()=>localStorage.removeItem('ficusin:product-edit-draft:v1:1'));await page.reload();e=page.locator('.editor-page');
 await expect(e.getByRole('group',{name:'Режим цен маркетплейсов'}).getByRole('button',{name:'Вручную',exact:true})).toHaveAttribute('aria-pressed','true');
 for(const [label,value] of [['Цена Wildberries, ₽','3210.25'],['Цена Ozon, ₽','4321.45']])await expect(e.getByLabel(label,{exact:true})).toHaveValue(value);
 await saveEditor(e);expect(f.plans.get(1).variants.find((v:any)=>v.variantId===10)).toMatchObject({priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'});
});

test('@desktop a late saved plan preserves newer manual price edits including zero',async({page})=>{
 await fixture(page);let release!:()=>void;const held=new Promise<void>(resolve=>{release=resolve});
 await page.route('**/api/v1/admin/products/1/editor-plan',async route=>{if(route.request().method()!=='GET')return route.fallback();await held;return route.fulfill({json:{config:{variants:[{variantId:10,priceMode:'manual',ozonPrice:'4321.45',wbPrice:'3210.25'}]},publications:[],links:{},barcodes:{},publicationMode:'disabled'}})});
 await open(page);const e=await edit(page);const manual=e.getByRole('group',{name:'Режим цен маркетплейсов'}).getByRole('button',{name:'Вручную',exact:true});await manual.click();await e.getByLabel('Цена Wildberries, ₽',{exact:true}).fill('0');await e.getByLabel('Цена Ozon, ₽',{exact:true}).fill('5220.21');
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
 f.plans.set(1,{variants:[{variantId:10,saby:{mode:'link',existingCode:'fixture-code',category:{id:'fixture-category',name:'Категория'},folder:{id:'fixture-folder',name:'Раздел'}},marketplace:{name:'',article:'10',description:'',brand:'',model:'',tnved:'',units:1,ozon:{enabled:false,mode:'create',existingId:'',category:{id:'123',typeId:456,name:'Растения Ozon'}},wb:{enabled:false,mode:'create',existingId:'',category:{id:'',name:''}}}}]});
 const reads:URLSearchParams[]=[];
 await page.route('**/api/v1/admin/catalog-editor/references?*',route=>{
  const params=new URL(route.request().url()).searchParams;
  if(params.get('channel')!=='ozon')return route.fallback();
  if(params.get('kind')==='attributes')return route.fulfill({json:{data:{result:[{id:85,name:'Бренд',dictionary_id:2}]}}});
  reads.push(params);
  return route.fulfill({json:{data:params.get('cursor')?{result:[{id:901,value:'Первая марка'},{id:902,value:'Вторая марка'}]}:{result:[{id:901,value:'Первая марка'}],next:901}}});
 });
 await open(page);const e=await edit(page);await e.getByRole('tab',{name:'Маркетплейсы',exact:true}).click();
 const ozon=e.getByRole('region',{name:'Ozon',exact:true});
 const brand=ozon.getByRole('combobox',{name:'Бренд *',exact:true});await brand.click();
 const list=ozon.getByRole('listbox',{name:'Бренд *',exact:true});await expect(list.getByRole('option')).toHaveCount(1);
 await list.getByRole('button',{name:'Показать ещё',exact:true}).click();await expect(list.getByRole('option')).toHaveCount(2);
 await list.getByRole('option',{name:'Вторая марка',exact:true}).click();await expect(brand).toHaveValue('Вторая марка');
 expect(reads.map(p=>({channel:p.get('channel'),kind:p.get('kind'),category:p.get('category'),typeId:p.get('typeId'),attribute:p.get('attribute'),cursor:p.get('cursor')}))).toEqual([{channel:'ozon',kind:'values',category:'123',typeId:'456',attribute:'85',cursor:''},{channel:'ozon',kind:'values',category:'123',typeId:'456',attribute:'85',cursor:'901'}]);
 await expect.poll(()=>page.evaluate(()=>JSON.parse(localStorage.getItem('ficusin:product-edit-draft:v1:1')||'{}').variants?.find((v:{serverId:number})=>v.serverId===10)?.marketplace?.ozon?.content?.brandId)).toBe(902);
 await page.reload();await expect(ozon.getByRole('combobox',{name:'Бренд *',exact:true})).toHaveValue('Вторая марка');
});

test('@desktop owner integration permission keeps catalogue import available',async({page})=>{
 await fixture(page,{role:'owner'});await open(page);
 await expect(page.getByRole('button',{name:'Импорт из СБИС',exact:true})).toBeEnabled();
 await expect(page.getByRole('button',{name:'Добавить товар',exact:true})).toBeEnabled();
});

function oldBrowserDraft() {
 return {version:1,name:'Сохранённая работа V1',categoryId:2,latinName:'Aglaonema',description:'Локальное описание',shortDescription:'',care:'',warnings:'',price:'1490',wholesaleMinQty:'1',active:true,attributes:{light:'diffused'},faq:[{id:'old-question',question:'Старый вопрос',answer:'Сохранённый ответ'}],media:[],remoteInitialized:true,creationId:'unchanged-creation-id',remoteCreatedProductId:1,selectedVariantId:'legacy-10',editorTab:'product',variants:[{id:'legacy-10',serverId:10,sku:'10',label:'D11',price:'1490',wholesaleMinQty:'1',active:false,archived:false,attributes:{pot_diameter_cm:11,height_cm:40},externalIds:[],media:[{id:'legacy-file',name:'Сохранённое фото.png',type:'image/png'}],mediaInitialized:true,mediaCustomized:true,ozon:{article:'',price:'0'},wb:{article:'WB-OLD',price:'3456.70'},sabyEditor:{mode:'create',existingCode:'',category:{id:'',name:''},folder:{id:'',name:''}},sabyEditorTouched:{mode:true,existingCode:true,category:true,folder:true}}]};
}

test('@desktop @phone V1 browser work and binary photographs migrate once and survive reload',async({page})=>{
 const f=await fixture(page);const raw=JSON.stringify(oldBrowserDraft());
 await page.addInitScript(({raw})=>{
  const key='ficusin:product-edit-draft:v1:1';if(localStorage.getItem(key)!==null)return;localStorage.setItem(key,raw);
  const req=indexedDB.open('ficusin-product-drafts',1);req.onupgradeneeded=()=>req.result.createObjectStore('media');req.onsuccess=()=>{const db=req.result,tx=db.transaction('media','readwrite');const bytes=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg=='),c=>c.charCodeAt(0));tx.objectStore('media').put({version:1,type:'image/png',bytes:bytes.buffer},'legacy-file');tx.oncomplete=()=>db.close();};
 },{raw});
 await page.goto('/admin?section=products&product=1');const e=page.locator('.editor-page');
 await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Сохранённая работа V1');
 await expect(e.getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();
 const check=()=>page.evaluate(()=>({backup:localStorage.getItem('ficusin:product-edit-draft:v1:1:migration-backup:v1'),draft:JSON.parse(localStorage.getItem('ficusin:product-edit-draft:v1:1')!)}));
 let value=await check();expect(value.backup).toBe(raw);expect(value.draft.version).toBe(2);expect(value.draft.creationId).toBe('unchanged-creation-id');expect(value.draft.remoteCreatedProductId).toBe(1);expect(value.draft.selectedVariantId).toBe('legacy-10');
 expect(value.draft.variants[0]).toMatchObject({marketplacePriceMode:'manual',marketplace:{ozon:{article:''},wb:{article:'WB-OLD'}},ozon:{price:'0'},sabyEditor:{mode:'create',existingCode:''},sabyEditorTouched:{mode:true,existingCode:true}});
 await page.reload();await expect(e.getByLabel('Название товара *',{exact:true})).toHaveValue('Сохранённая работа V1');await expect(e.getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();value=await check();expect(value.backup).toBe(raw);expect(value.draft.variants[0].media[0].id).toBe('legacy-file');expect(f.mutations).toHaveLength(0);
});

for(const failure of ['malformed','quota'] as const)test(`@desktop @phone unsafe ${failure} V1 migration preserves its source and blocks editor writes`,async({page})=>{
 const f=await fixture(page),raw=failure==='malformed'?'{broken':JSON.stringify(oldBrowserDraft());
 await page.addInitScript(({raw,failure})=>{const key='ficusin:product-edit-draft:v1:1',set=Storage.prototype.setItem;if(localStorage.getItem(key)===null)set.call(localStorage,key,raw);if(failure==='quota')Storage.prototype.setItem=function(k,v){if(k.startsWith(key))throw new DOMException('Full','QuotaExceededError');return set.call(this,k,v);};},{raw,failure});
 await page.goto('/admin?section=products&product=1');const e=page.locator('.editor-page');await expect(e.getByRole('alert')).toContainText('Исходные данные не удалены');await expect(e.getByRole('button',{name:'Сохранить',exact:true})).toHaveCount(0);await expect(e.getByLabel('Название товара *',{exact:true})).toHaveCount(0);
 await page.reload();await expect(e.getByRole('alert')).toContainText('Исходные данные не удалены');expect(await page.evaluate(()=>localStorage.getItem('ficusin:product-edit-draft:v1:1'))).toBe(raw);expect(f.mutations).toHaveLength(0);
});


test('@desktop legacy IndexedDB Blob is atomically backed up as exact binary bytes before replacement',async({page})=>{
 await fixture(page);await open(page);const raw=JSON.stringify(oldBrowserDraft());
 await page.evaluate(async raw=>{localStorage.setItem('ficusin:product-edit-draft:v1:1',raw);await new Promise<void>((resolve,reject)=>{const request=indexedDB.open('ficusin-product-drafts',1);request.onupgradeneeded=()=>request.result.createObjectStore('media');request.onsuccess=()=>{const db=request.result,tx=db.transaction('media','readwrite');const bytes=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg=='),c=>c.charCodeAt(0));tx.objectStore('media').put(new Blob([bytes],{type:'image/png'}),'legacy-file');tx.oncomplete=()=>{db.close();resolve();};tx.onerror=()=>reject(tx.error);};});},raw);
 await page.goto('/admin?section=products&product=1&editor=media');await expect(page.getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();
 const read=()=>page.evaluate(async()=>{const db=await new Promise<IDBDatabase>(resolve=>{const r=indexedDB.open('ficusin-product-drafts',1);r.onsuccess=()=>resolve(r.result);});try{return await Promise.all(['legacy-file','migration-backup:v1:legacy-file'].map(id=>new Promise<any>(resolve=>{const r=db.transaction('media').objectStore('media').get(id);r.onsuccess=()=>resolve({version:r.result.version,type:r.result.type,bytes:Array.from(new Uint8Array(r.result.bytes))});})));}finally{db.close();}});
 await expect.poll(async()=>(await read())[0].version).toBe(1);const [current,backup]=await read();expect(current).toEqual(backup);expect(current.type).toBe('image/png');expect(current.bytes.slice(0,8)).toEqual([137,80,78,71,13,10,26,10]);await page.reload();await expect(page.getByRole('img',{name:'Сохранённое фото.png',exact:true})).toBeVisible();expect(await read()).toEqual([current,backup]);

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
test('@desktop @phone Save closes after site persistence while marketplace work is still pending',async({page})=>{
 const f=await fixture(page);
 let updating=true;
 let savedId='';
 await page.route('**/api/v1/admin/products/1/editor-commit',route=>{savedId=route.request().postDataJSON().saveId;return route.fallback();});
 await page.route('**/api/v1/admin/products/editor-sync',route=>route.fulfill({
   json:{products:savedId&&updating?[{productId:1,saveId:savedId,updating:true,updatingChannels:['flowwow'],errors:[]}]:[]},
 }));
 await open(page);
 const e=await edit(page);
 await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Полное сохранение');
 expect(f.updates).toHaveLength(0);
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(e).toHaveCount(0);
 expect(f.updates.at(-1)?.body.description).toBe('Полное сохранение');
 await expect(page.locator('.catalog-action-notice')).toContainText('Изменения товара сохранены');
 const row=page.locator('table.products tbody tr').filter({has:page.getByRole('link',{name:'Аглаонема Мария',exact:true})});
 await expect(row.getByText('Обновляем',{exact:true})).toBeVisible();
 const flowwow=row.locator('.catalog-channel-list li').filter({has:page.getByRole('img',{name:'Flowwow',exact:true})});
 await expect(flowwow.getByRole('img',{name:'Flowwow обновляется',exact:true})).toBeVisible();
 await expect(row.locator('.catalog-channel-spinner')).toHaveCount(1);
 updating=false;
 await expect(row.getByText('Обновляем',{exact:true})).toHaveCount(0,{timeout:10000});
 await expect(row.locator('.catalog-channel-spinner')).toHaveCount(0);
 await expect(flowwow).toHaveCount(0);
});

test('@desktop @phone a photo failure names the marketplace in the catalogue after reload',async({page},testInfo)=>{
 const catalog=await fixture(page,{variantTasks:['Заполните: Освещение','Заполните: Влажность']});
 Object.assign(catalog.products[0],{externalIds:['ozon','saby','wb','wildberries','flowwow'].map(provider=>({provider,type:'id',externalId:'demo'}))});
 let savedId='';
 await page.route('**/api/v1/admin/products/1/editor-commit',route=>{savedId=route.request().postDataJSON().saveId;return route.fallback();});
 await page.route('**/api/v1/admin/products/editor-sync',route=>route.fulfill({
   json:{products:savedId?[{productId:1,saveId:savedId,updating:false,errors:[
    {channel:'wb',variantId:10,variant:'D11',message:'Фотографии не обновлены. Площадка отклонила файл'},
   ]}]:[]},
 }));
 await open(page);
 const e=await edit(page);
 await e.getByRole('textbox',{name:'О растении',exact:true}).fill('Сохранено вместе с предупреждением');
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(e).toHaveCount(0);
 await expect(page.locator('.catalog-action-notice')).toContainText('Изменения товара сохранены');
 await page.reload();
 const error=page.locator('.catalog-sync-error');
 await expect(error).toBeHidden();
 const name=page.getByRole('link',{name:'Аглаонема Мария',exact:true});
 const row=page.locator('table.products tbody tr').filter({has:name});
 const recommendations=row.getByRole('button',{name:'Рекомендации по заполнению',exact:true});
 const failure=row.getByRole('button',{name:'Ошибка обмена',exact:true});
 const nameBox=await name.boundingBox();
 for(const notice of [recommendations,failure]){
   const buttonBox=await notice.boundingBox();
   expect(buttonBox!.x).toBeGreaterThanOrEqual(nameBox!.x+nameBox!.width);
   expect(Math.abs(buttonBox!.y-nameBox!.y)).toBeLessThanOrEqual(1);
 }
 const logos=row.locator('.catalog-channel-list').getByRole('img');
 await expect(logos).toHaveCount(4);
 for(const channel of ['Ozon','СБИС','Wildberries','Flowwow']){
   const logo=row.getByRole('img',{name:channel,exact:true});
   await expect.poll(()=>logo.evaluate(img=>(img as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);
   expect((await logo.boundingBox())!.width).toBeLessThanOrEqual(18);
 }
 await expect(row.getByText('Заполните: Освещение',{exact:true})).toBeHidden();
 if(testInfo.project.name==='desktop')await recommendations.hover();else await recommendations.click();
 await expect(row.getByText('Заполните: Освещение',{exact:true})).toBeVisible();
 await expect(row.getByText('Заполните: Влажность',{exact:true})).toBeVisible();
 await failure.click();
 await expect(error).toBeVisible();
 await expect(row.getByText('Заполните: Освещение',{exact:true})).toBeHidden();
 const messageBox=await error.boundingBox();
 expect(messageBox!.x+messageBox!.width).toBeLessThanOrEqual(await page.evaluate(()=>innerWidth));
 await expect(error).toContainText('Wildberries');
 await expect(error).toContainText('Фотографии не обновлены. Площадка отклонила файл');
 await expect(page.getByText('Обновляем',{exact:true})).toHaveCount(0);
 await error.scrollIntoViewIfNeeded();
 expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1)).toBe(true);
 await page.screenshot({path:testInfo.outputPath('catalog-marketplace-error.png')});
});

test('@desktop @phone delayed commit locks text, custom controls and photo changes until completed Save',async({page})=>{
 const f=await fixture(page,{sharedGalleryPhoto:true});f.media.push({id:100002,productId:1,url:'/assets/hero-monstera.webp?second-shared',primary:false,sortOrder:2});let release!:()=>void;const gate=new Promise<void>(resolve=>release=resolve);let started=false;
 await page.route('**/api/v1/admin/products/1/editor-commit',async route=>{if(route.request().method()==='POST'){started=true;await gate}await route.fallback()});
 await open(page);const e=await edit(page),description=e.getByRole('textbox',{name:'О растении',exact:true,includeHidden:true});await description.fill('Отправленное описание');
 const cover=e.locator('.editor-gallery-cover'),coverURL=await cover.locator('img').getAttribute('src');const photo=e.locator('.editor-photo-item').first(),photoID=await photo.getAttribute('data-photo-drop');const orderBefore=await e.locator('.editor-photo-item').evaluateAll(nodes=>nodes.map(node=>node.getAttribute('data-photo-drop')));
 await e.getByRole('button',{name:'Сохранить',exact:true}).click();await expect.poll(()=>started).toBe(true);
 await expect(e).toHaveAttribute('inert','');await expect(e).toHaveAttribute('aria-busy','true');await expect(description).toBeDisabled();
 await expect(description.fill('Новая потерянная правка',{timeout:300})).rejects.toThrow();await expect(description).toHaveValue('Отправленное описание');
 await expect(e.locator('.editor-add-variant')).toBeDisabled();await expect(e.locator('.editor-photo-thumb').first()).toBeDisabled();await expect(e.locator('input[type="file"]')).toBeDisabled();await expect(cover).toHaveAttribute('draggable','false');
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

test('@desktop @phone editor confirms exact independent prices only for selected marketplaces',async({page})=>{
 const f=await fixture(page);
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
  config:{variants:[]},publications:[],links:{10:{wb:'100',ozon:'OZ-100',flowwow:'FLOW-100'}},barcodes:{},publicationMode:'live',
 }}));
 const approvals:unknown[]=[];
 await page.route('**/api/v1/admin/products/1/editor-prices/confirm',route=>{
  approvals.push(route.request().postDataJSON());
  return route.fulfill({status:202,json:{jobs:[101,102]}});
 });
 await open(page);
 const editor=await edit(page);
 await editor.getByRole('button',{name:'Вручную',exact:true}).click();
 await editor.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1500');
 await editor.getByLabel('Цена Wildberries, ₽',{exact:true}).fill('2700');
 await editor.getByLabel('Цена Ozon, ₽',{exact:true}).fill('3150');
 await editor.getByLabel('Цена Flowwow, ₽',{exact:true}).fill('3456.78');
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 const confirmation=page.getByRole('dialog',{name:'Подтвердить новые цены'});
 await expect(confirmation).toBeVisible();
 for(const name of ['Wildberries','Ozon','Flowwow'])await expect(confirmation.getByRole('checkbox',{name,exact:true})).toBeChecked();
 expect(f.updates).toHaveLength(0);
 expect(approvals).toHaveLength(0);
 await confirmation.getByRole('checkbox',{name:'Ozon',exact:true}).uncheck();
 await confirmation.getByRole('button',{name:'Сохранить и отправить'}).click();
 await expect(editor).toHaveCount(0);
 expect(f.updates[0].body.variants[0].priceMinor).toBe(150000);
 expect(approvals).toEqual([{variants:[{variantId:10,sitePriceMinor:150000,prices:[
  {channel:'wb',priceMinor:270000},{channel:'flowwow',priceMinor:345678},
 ]}]}]);
});

test('@desktop drafts belong to the signed-in manager on a shared browser',async({page})=>{
 await fixture(page);
 let accountId=151;
 await page.route('**/api/v1/admin/dashboard',async route=>{
   await route.fulfill({json:{user:{id:accountId,fullName:'Менеджер'},role:'manager',permissions:['dashboard.read','products.read','products.edit'],dashboard:{products:2,variants:4,orders:0,customers:0,wholesalePending:0,lastSync:null,recentOrders:[]}}});
 });
 await open(page);
 const editor=await edit(page);
 const text=editor.getByRole('textbox',{name:'О растении',exact:true});
 await text.fill('Личный черновик первого менеджера');
 accountId=152;await page.reload();
 await expect(text).toHaveValue('Описание растения');
 await text.fill('Личный черновик второго менеджера');
 accountId=151;await page.reload();
 await expect(text).toHaveValue('Личный черновик первого менеджера');
});

test('@desktop a different saved revision replaces an older local draft and its gallery',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true});
 await open(page);
 const editor=await edit(page);
 await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Старый локальный текст');
 Object.assign(f.products[0],{description:'Текст от менеджера',editorSaveId:'second',editorSavedAt:new Date().toISOString()});
 f.media.push({id:900001,productId:1,variantId:10,url:'/assets/hero-monstera.webp?photo=manager',primary:false,sortOrder:1});
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(editor.getByText('Карточку уже сохранили. Показана актуальная версия.')).toBeVisible();
 await expect(editor.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Текст от менеджера');
 await expect(editor.getByText('Карточку уже сохранили. Показана актуальная версия.')).toBeVisible();
 await expect(editor.locator('img[src*="photo=manager"]')).toBeVisible();
 expect(f.updates).toHaveLength(0);
 await page.reload();
 await expect(editor.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Текст от менеджера');
 await expect(editor.getByText('Карточку уже сохранили. Показана актуальная версия.')).toHaveCount(0);
 await editor.getByText('Мои предыдущие черновики (1)').click();
 await editor.getByRole('button',{name:'Перенести описание в форму'}).click();
 await expect(editor.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Старый локальный текст');
 expect(f.updates).toHaveLength(0);
});

test('@desktop Ozon shows an estimated photo overflow before Save',async({page})=>{
 await fixture(page,{variantGalleryPhoto:true});
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
  config:{variants:[]},publications:[],links:{10:{ozon:'offer-10'}},barcodes:{},publicationMode:'live',
 }}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?variantId=10',route=>route.fulfill({json:{
  errors:{},cards:{ozon:{externalIds:{productId:'100',offerId:'offer-10'},card:{
   name:'Карточка Ozon',description:'Описание Ozon',images:Array.from({length:15},(_,i)=>`https://ozon.example.test/${i}.jpg`),
   marketplace:{article:'offer-10'},channel:{category:{id:'900003',name:'Растения'},attributes:{}},
  }}},
 }}));
 await open(page);
 const loaded=page.waitForResponse('**/api/v1/admin/products/1/marketplace-cards?variantId=10');
 const editor=await edit(page);
 await loaded;
 await editor.locator('input[type="file"]').setInputFiles({
  name:'extra.png',mimeType:'image/png',
  buffer:Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg==','base64'),
 });
 await expect(editor.getByRole('status').filter({hasText:'В Ozon сейчас 15 фото'})).toContainText('16 из 15');
 await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
});

test('@desktop opens the current site data from a stale catalogue list',async({page})=>{
 const f=await fixture(page);
 await open(page);
 Object.assign(f.products[0],{description:'Актуальный серверный текст',price:1670,editorSaveId:'latest-edit',editorSavedAt:new Date().toISOString()});
 f.variants.get(1)![0].price=1670;
 const editor=await edit(page);
 await expect(editor.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Актуальный серверный текст');
 await expect(editor.getByLabel('Цена на сайте, ₽ *',{exact:true})).toHaveValue('1670');
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(editor).toHaveCount(0);
 expect(f.updates).toHaveLength(0);
});

test('@desktop an old saved draft is discarded when reopening a changed card',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true});
 await open(page);
 const editor=await edit(page);
 await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Старый черновик');
 Object.assign(f.products[0],{description:'Сохранён новый текст',editorSaveId:'remote-edit',editorSavedAt:new Date().toISOString()});
 await page.reload();
 await expect(editor.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Сохранён новый текст');
 expect(f.updates).toHaveLength(0);
});

test('@desktop saves reordered variant photos without resending the images',async({page})=>{
 const f=await fixture(page,{variantGalleryPhoto:true});
 f.media.push({id:900002,productId:1,variantId:10,url:'/assets/hero-monstera.webp?photo=second',primary:false,sortOrder:1});
 await open(page);
 const editor=await edit(page);
 const first=editor.getByRole('button',{name:/Фото 1: Фото варианта/});
 await first.press('Alt+ArrowRight');
 await expect(editor.getByText('Порядок фото обновлён')).toBeVisible();
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(editor).toHaveCount(0);
 const order=f.mutations.find(x=>x.path.endsWith('/editor-commit'))?.body.galleries.find((g:any)=>g.variantId===10);
 expect(order.photos).toEqual([{mediaId:900002},{mediaId:100001}]);
 expect(f.mutations.some(x=>x.path.includes('/media/')&&x.method==='DELETE')).toBe(false);
 const reopened=await edit(page);
 await expect(reopened.getByRole('button',{name:/Фото 1: Фото варианта/}).locator('img')).toHaveAttribute('src',/photo=second/);
});

for (const priceOnly of [true,false]) test('@desktop @phone a linked WB card without a price gets an explicit initial price proposal '+(priceOnly?'without publishing content':'when saving'),async({page})=>{
 const f=await fixture(page);
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
  config:{variants:[]},publications:[],links:{10:{wb:'100',ozon:'OZ-100'}},barcodes:{},publicationMode:'live',
 }}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?variantId=10',route=>route.fulfill({json:{
  errors:{},cards:{wb:{externalIds:{productId:'100',offerId:'linked-wb'},wbPriceMissing:true,card:{
   name:'Карточка WB',description:'Описание WB',wbPrice:'',
   marketplace:{article:'linked-wb',brand:'Фикусин'},channel:{category:{id:'900003',name:'Растения'},attributes:{}},
  }}},
 }}));
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{
  prices:[
   {id:100,variantId:10,channel:'wb',targetId:'99',status:'queued',priceMinor:249000},
   {id:99,variantId:10,channel:'wb',targetId:'100',status:'synced',priceMinor:249000},
  ],
 }}));
 const approvals:unknown[]=[];
 await page.route('**/api/v1/admin/products/1/editor-prices/confirm',route=>{
  approvals.push(route.request().postDataJSON());
  return route.fulfill({status:202,json:{jobs:[101]}});
 });
 await open(page);
 const editor=await edit(page);
 await expect(editor.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('2490');
 if(priceOnly){
  await editor.getByRole('button',{name:'Отправить первую цену WB'}).click();
  await expect(editor.getByRole('status').filter({hasText:'Цена WB поставлена в очередь.'})).toBeVisible();
  expect(f.mutations.some(x=>x.path.endsWith('/editor-commit'))).toBe(false);
  expect(approvals).toEqual([{variants:[{variantId:10,sitePriceMinor:149000,prices:[
   {channel:'wb',priceMinor:249000,formula:true,initialWbTargetId:'100'},
  ]}]}]);
  return;
 }
 await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Изменилось только описание');
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 const confirmation=page.getByRole('dialog',{name:'Подтвердить новые цены'});
 await expect(confirmation).toBeVisible();
 await expect(confirmation.getByText(/2\s*490(?:,00)?\s*₽/)).toBeVisible();
 await expect(confirmation.getByRole('checkbox',{name:'Ozon',exact:true})).toHaveCount(0);
 expect(f.updates).toHaveLength(0);
 expect(approvals).toHaveLength(0);
 await confirmation.getByRole('button',{name:'Сохранить и отправить'}).click();
 await expect(editor).toHaveCount(0);
 expect(approvals).toEqual([{variants:[{variantId:10,sitePriceMinor:149000,prices:[
  {channel:'wb',priceMinor:249000,formula:true,initialWbTargetId:'100'},
 ]}]}]);
});

test('@desktop confirmation refreshes calculated prices before saving the new retail price',async({page})=>{
 const f=await fixture(page);
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
  config:{variants:[]},publications:[],links:{10:{wb:'100',ozon:'OZ-100'}},barcodes:{},publicationMode:'live',
 }}));
 await page.route('**/api/v1/admin/procurement/pricing/preview',route=>{
  const retail=route.request().postDataJSON().retailRub;
  return route.fulfill({json:{quotes:{wb:{priceRub:retail+1000},ozon:{priceRub:retail+1500}}}});
 });
 const approvals:unknown[]=[];
 await page.route('**/api/v1/admin/products/1/editor-prices/confirm',route=>{
  approvals.push(route.request().postDataJSON());
  return route.fulfill({status:202,json:{jobs:[101,102]}});
 });
 await open(page);
 const editor=await edit(page);
 await expect(editor.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('2490');
 await editor.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1750');
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 const confirm=page.getByRole('dialog',{name:'Подтвердить новые цены'});
 await expect(confirm.getByRole('button',{name:'Сохранить и отправить'})).toBeEnabled();
 expect(f.updates).toHaveLength(0);
 await confirm.getByRole('button',{name:'Сохранить и отправить'}).click();
 await expect(editor).toHaveCount(0);
 expect(approvals).toEqual([{variants:[{variantId:10,sitePriceMinor:175000,prices:[
  {channel:'wb',priceMinor:275000,formula:true},{channel:'ozon',priceMinor:325000,formula:true},
 ]}]}]);
});


test('@desktop administrator keeps the draft after a dropped save request and can retry',async({page})=>{
 const fixtureState=await fixture(page,{role:'administrator'});
 let failures=0;
 await page.route('**/api/v1/admin/products/1/editor-commit',async route=>{
  if(failures++<2){await route.abort('failed');return;}
  await route.fallback();
 });
 await open(page);const editor=await edit(page);
 const description=editor.getByRole('textbox',{name:'О растении',exact:true});
 await description.fill('Исправление администратора');
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 await expect(editor.getByRole('alert')).toContainText('Сервер не подтвердил сохранение');
 await expect(description).toHaveValue('Исправление администратора');
 await saveEditor(editor);
 expect(fixtureState.updates).toHaveLength(1);
 expect(fixtureState.updates[0].body.description).toBe('Исправление администратора');
});


test('@desktop Auto Flowwow follows the site and confirmation includes only changed amounts',async({page})=>{
 const state=await fixture(page,{role:'administrator'});
 await page.route('**/api/v1/admin/products/1/editor-plan',route=>route.fulfill({json:{
  config:state.plans.get(1)||{variants:[{variantId:10,priceMode:'auto',wbPrice:'2490',ozonPrice:'2990',flowwow:{priceMinor:149000}}]},
  publications:[],links:{10:{wb:'wb-10',ozon:'ozon-10',flowwow:'flowwow-10'}},barcodes:{},publicationMode:'mock',
 }}));
 await page.route('**/api/v1/admin/products/1/marketplace-cards?*',route=>route.fulfill({json:{cards:{},errors:{}}}));
 await page.route('**/api/v1/admin/products/1/editor-prices',route=>route.fulfill({json:{prices:[],publicationMode:'mock'}}));
 await open(page);const editor=await edit(page);
 await editor.getByLabel('Цена на сайте, ₽ *',{exact:true}).fill('1580');
 await expect(editor.getByLabel('Цена Flowwow, ₽',{exact:true})).toHaveValue('1580');
 await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'Подтвердить новые цены'});
 await expect(dialog.getByRole('checkbox',{name:'Flowwow',exact:true})).toBeChecked();
 await expect(dialog.getByRole('checkbox')).toHaveCount(1);
 await expect(dialog).toContainText(/1[\s ]580/);
 expect(state.mutations.filter(({path})=>path.endsWith('/editor-prices/confirm'))).toHaveLength(0);
 await dialog.getByRole('button',{name:/сохранить.*отправить|подтвердить/i}).click();
 await expect(editor).toHaveCount(0);
 const confirmations=state.mutations.filter(({path})=>path.endsWith('/editor-prices/confirm'));
 expect(confirmations).toHaveLength(1);
 expect(confirmations[0].body.variants[0].prices).toEqual([{channel:'flowwow',priceMinor:158000}]);
});

test('@desktop @phone менеджер выбирает существующий размер в редакторе', async ({page}) => {
 const data=await fixture(page,{role:'manager'});
 data.products.forEach(p=>{p.status='published'});
 const checks: Record<string,unknown>[]=[];
 await page.route('**/merge-published/preview',async route=>{
   checks.push(route.request().postDataJSON());
   await route.fulfill({json:{ready:false,blockers:['Вариант уже связан с товаром'],skus:[]}});
 });
 await open(page); const editor=await edit(page);
 await editor.getByRole('button',{name:'Добавить из существующей карточки'}).click();
 const search=editor.getByRole('combobox',{name:'Карточка для добавления размера'});
 await search.fill('Хлор');await editor.getByRole('option',{name:/Хлорофитум/}).click();
 const dialog=page.getByRole('dialog',{name:'Добавление существующего размера'});
 await expect(dialog.getByRole('button',{name:'Перенести размер'})).toBeDisabled();
 await dialog.getByRole('radio',{name:'Перенести D17'}).check();
 await expect(dialog.getByText('Вариант уже связан с товаром')).toBeVisible();
 expect(checks).toEqual([expect.objectContaining({targetProductId:1,sourceProductIds:[2],sourceVariantId:21})]);
 expect(data.mutations.filter(m=>m.path.endsWith('/merge-published'))).toHaveLength(0);
 await page.route('**/merge-published/preview',r=>r.fulfill({json:{ready:true,blockers:[],identityWarning:'проверенная пара',targetRevision:'current-target',sourceRevision:'current-source'}}));
 let applied:Record<string,unknown>|undefined;
 await page.route('**/merge-published',async r=>{applied=r.request().postDataJSON();await r.fulfill({json:{ok:true}})});
 await dialog.getByRole('button',{name:'Обновить проверку'}).click();
 await expect(dialog.getByRole('radio',{name:'Перенести D17'})).toBeChecked();
 await expect(dialog.getByRole('button',{name:'Перенести размер'})).toBeDisabled();
 await dialog.getByRole('checkbox').check();
 await dialog.getByRole('button',{name:'Перенести размер'}).click();
 await expect.poll(()=>applied).toEqual(expect.objectContaining({targetRevision:'current-target',sourceRevision:'current-source',sourceVariantId:21,identityConfirmation:'проверенная пара'}));
});

test('@desktop ручной режим ждёт сохранённую цену WB', async({page})=>{
 const f=await fixture(page);
 let release!:()=>void;
 const wait=new Promise<void>(resolve=>{release=resolve});
 await page.route('**/products/1/editor-plan',async route=>{
   await wait;
   await route.fulfill({json:{config:{variants:[{variantId:10,priceMode:'manual',wbPrice:'2400',ozonPrice:''}]},publications:[],links:{},sabyLinks:{},barcodes:{}}});
 });
 await open(page);const e=await edit(page);const manual=e.getByRole('button',{name:'Вручную',exact:true});
 try{await manual.click()}finally{release()}
 await expect(e.getByLabel('Цена Wildberries, ₽',{exact:true})).toHaveValue('2400');
 expect(f.mutations.filter(m=>m.path.includes('/editor-prices/confirm'))).toHaveLength(0);
});
