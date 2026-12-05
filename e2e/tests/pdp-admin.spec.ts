import { expect, test } from "@playwright/test";
import { mockApi, owner } from "./helpers";

const adminOwner = {
  ...owner,
  user: { ...owner.user, adminRole: "owner" as const },
};

const adminProduct = {
  editorRevision: 0,
  id: 1,
  slug: "1",
  name: "Аглаонема Мария",
  latinName: "Aglaonema",
  shortDescription: "Неприхотливое растение",
  description: "Старое описание",
  careInstructions: "Поливать умеренно",
  status: "published",
  featured: false,
  image: "/assets/hero-monstera.webp",
  price: 1490,
  stock: 5,
  sku: "1",
  variantLabel: "D12",
  wholesaleMinQty: 1,
  sabyCode: "X100",
  catalogSection: "plants",
  categoryId: 1,
  passport: { faq: [] },
  importantWarnings: [],
  externalIds: [{ provider: "saby", type: "id", externalId: "saby-1" }],
  attributes: {},
};

test("@desktop покупатель не видит инструменты редактирования PDP", async ({ page }) => {
  await mockApi(page);
  await page.goto("/product/1");
  await expect(page.getByText("Режим администратора")).toHaveCount(0);
});

test("@desktop владелец открывает из PDP общий редактор и сохраняет описание", async ({ page }) => {
  await mockApi(page, adminOwner);
  let saved = {...adminProduct};
  let update: Record<string, unknown> | undefined;
  let plan = {variants: []};
  const variant = {id:10, productId:1, sku:"1",label:"D12",price:1490,stock:5,wholesaleMinQty:1,active:true,archived:false,attributes:{pot_diameter_cm:12,height_cm:35},externalIds:adminProduct.externalIds,images:[]};
  await page.route("**/api/v1/admin/**", async route => {
    const req=route.request(),path=new URL(req.url()).pathname;
    const send=(json:unknown)=>route.fulfill({json});
    if(path.endsWith('/dashboard'))return send({role:'owner',user:adminOwner.user,permissions:['products.read','products.edit','products.manage'],dashboard:{products:1,variants:1,orders:0,customers:1,wholesalePending:0,recentOrders:[]}});
    if(path==='/api/v1/admin/products')return send({products:[saved]});
    if(path.endsWith('/categories'))return send({categories:[{id:1,parentId:null,name:'Растения',slug:'plants',sortOrder:1,productsCount:1}]});
    if(path.endsWith('/attributes'))return send({attributes:[]});
    if(path.endsWith('/variants'))return send({variants:[variant]});
    // The product list shows its size's small CDN preview. Only the full image
    // is editable, and both media endpoints report that it belongs to size 10.
    if(path.endsWith('/media'))return send({media:[{id:7,productId:1,variantId:10,url:adminProduct.image+'?large',primary:true,sortOrder:0}]});
    if(path.endsWith('/collection-definitions'))return send({collections:[]});
    if(path.endsWith('/catalog-editor/references'))return send({categories:[],folders:[]});
    if(path.endsWith('/editor-plan')){if(req.method()==='PUT')plan=req.postDataJSON().config;return send({config:plan,publications:[],links:{},barcodes:{},publicationMode:'disabled'});}
    if(path.endsWith('/settings'))return send({values:{'cdek.packaging_season':'summer'}});
    if(path.endsWith('/editor-commit') && req.method()==='POST'){
      const cmd=req.postDataJSON();expect(cmd.galleries).toEqual([]);update=cmd.product;saved={...saved,...update,editorRevision:saved.editorRevision+1};plan=cmd.config;return send({product:saved,saveId:cmd.saveId,archived:[],variantIds:{}});
    }
    return route.fulfill({status:404,json:{error:`Unmocked admin endpoint: ${path}`}});
  });
  await page.goto('/product/1');
  await page.getByRole('button',{name:'Редактировать карточку',exact:true}).click();
  await expect(page).toHaveURL(/\/admin\?section=products&product=1/);
  const editor=page.locator('.editor-page');
  await expect(editor.getByRole('heading',{name:'Аглаонема Мария',exact:true})).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(editor.getByRole('tab')).toHaveCount(3);
  await editor.getByRole('textbox',{name:'О растении',exact:true}).fill('Новое описание из PDP');
  await editor.getByRole('button',{name:'Сохранить',exact:true}).click();
  await expect(editor).toHaveCount(0);await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');await page.goto('/admin?section=products&product=1&editor=media');await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
  expect(update?.description).toBe('Новое описание из PDP');
  await page.reload();
  await expect(editor.getByRole('textbox',{name:'О растении',exact:true})).toHaveValue('Новое описание из PDP');
});

async function unifiedPhotoFixture(page: import('@playwright/test').Page, role: 'owner'|'manager'|'administrator') {
  const user={...owner,user:{...owner.user,adminRole:role}};
  await mockApi(page,user);
  let saved={...adminProduct};
  const photoURL=(key:string)=>'https://photos.example.test/plant.png?'+key;
  await page.route('https://photos.example.test/**',route=>route.fulfill({contentType:'image/png',body:png}));
  const variant={id:10,productId:1,sku:'1',label:'D12',price:1490,stock:5,wholesaleMinQty:1,active:true,archived:false,attributes:{pot_diameter_cm:12,height_cm:35},externalIds:adminProduct.externalIds,images:[]};
  let plan={variants:[]};let uploadCount=0;let nextID=100;
  type Photo={id:number;productId:number;variantId?:number;url:string;primary:boolean;sortOrder:number};
  const media:Photo[]=[{id:7,productId:1,url:adminProduct.image,primary:true,sortOrder:0},{id:9,productId:1,variantId:10,url:photoURL('variant=10'),primary:true,sortOrder:0}];
  const mutations:Array<{path:string;method:string}>=[];
  await page.route('**/api/v1/admin/**',async route=>{
    const req=route.request(),path=new URL(req.url()).pathname,method=req.method();
    const send=(json:unknown,status=200)=>route.fulfill({status,json});
    if(!['GET','HEAD'].includes(method))mutations.push({path,method});
    if(path.endsWith('/dashboard'))return send({role,user:user.user,permissions:['products.read','products.edit','products.manage'],dashboard:{products:1,variants:1,orders:0,customers:1,wholesalePending:0,recentOrders:[]}});
    if(path==='/api/v1/admin/products')return send({products:[saved]});
    if(path==='/api/v1/admin/categories')return send({categories:[{id:1,parentId:null,name:'Растения',slug:'plants',sortOrder:1,productsCount:1}]});
    if(path.endsWith('/attributes'))return send({attributes:[]});
    if(path.endsWith('/variants'))return send({variants:[variant]});
    if(path.endsWith('/collection-definitions'))return send({collections:[]});
    if(path.endsWith('/catalog-editor/references'))return send({categories:[],folders:[]});
    if(path.endsWith('/editor-plan/sync-existing'))return send({queued:0,skipped:0,warnings:[]});
    if(path.endsWith('/editor-plan')){if(method==='PUT'){plan=req.postDataJSON().config;}return send({config:plan,publications:[],links:{},barcodes:{},publicationMode:'disabled'});}
    if(path.endsWith('/catalog-editor/settings'))return send({values:{'cdek.packaging_season':'summer'}});
    if(path.endsWith('/editor-uploads')){uploadCount++;return send({token:'uploaded='+uploadCount,url:photoURL('uploaded='+uploadCount)},201);}
    if(path.endsWith('/editor-commit')){
      const command=req.postDataJSON();if(command.config)plan=command.config;saved={...saved,...command.product,editorRevision:saved.editorRevision+1};
      const originals=[...media];
      for(const group of command.galleries){
        const vid=group.variantId||undefined;
        const old=media.filter(p=>p.variantId===vid);
        const wanted=group.photos.map((ref:{mediaId?:number;upload?:string;primary?:boolean},i:number)=>{
          const source=originals.find(p=>p.id===ref.mediaId);
          const row=old.find(p=>p.id===ref.mediaId) || {id:++nextID,productId:1,variantId:vid,url:source?.url || photoURL(ref.upload!),primary:false,sortOrder:0};
          row.primary=group.photos.some((photo:any)=>photo.primary)?!!ref.primary:i===0;row.sortOrder=i;return row;
        });
        for(const row of old)media.splice(media.indexOf(row),1);
        media.push(...wanted);
      }
      return send({product:saved,saveId:command.saveId,archived:[],variantIds:{}});
    }
    const group=path.match(/\/(products|variants)\/(\d+)\/media$/);
    if(group&&method==='GET')return send({media:media.filter(row=>group[1]==='products'?!row.variantId:row.variantId===Number(group[2]))});
    return send({});
  });
  return {media,mutations,get uploadCount(){return uploadCount;}};
}
const png=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=','base64');

for(const role of ['owner','manager','administrator'] as const)test(`@desktop @phone ${role} opens PDP photos in the unified editor and saves its draft gallery`,async({page})=>{
  const f=await unifiedPhotoFixture(page,role);await page.goto('/product/1');await page.getByRole('button',{name:'Фотографии',exact:true}).click();
  await expect(page).toHaveURL(/\/admin\?section=products&product=1&editor=media#product-media$/);
  const editor=page.locator('.editor-page'),gallery=editor.getByRole('complementary',{name:'Фото и видео товара',exact:true});
  await expect(gallery).toBeFocused({timeout:15000});await expect(page.getByRole('dialog')).toHaveCount(0);
  await gallery.locator('input[type="file"]').setInputFiles({name:'plant.png',mimeType:'image/png',buffer:png});
  const uploaded=gallery.getByRole('button',{name:/^Фото \d+: plant.png\./});await expect(uploaded).toBeVisible();expect(f.uploadCount).toBe(0);
  // The same accessible ordering gesture as the catalogue moves the new image
  // in front of this size's photo and makes it the size's cover.
  await uploaded.press('Alt+ArrowLeft');await uploaded.press('Enter');
  await expect(gallery.locator('.editor-gallery-cover img')).toHaveAttribute('alt','plant.png');
  await editor.getByRole('tab',{name:'Вопросы и ответы',exact:true}).click();
  await page.goto('/product/1');await page.getByRole('button',{name:'Фотографии',exact:true}).click();
  await expect(editor.getByRole('tab',{name:'Товар',exact:true})).toHaveAttribute('aria-selected','true');
  await expect(gallery).toBeFocused();await expect(gallery.locator('.editor-gallery-cover img')).toHaveAttribute('alt','plant.png');expect(f.uploadCount).toBe(0);
  await editor.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(editor).toHaveCount(0);await expect(page.locator('.catalog-action-notice')).toContainText('Сохранено на сайте');await page.goto('/admin?section=products&product=1&editor=media');await expect(editor.getByRole('button',{name:'Сохранить',exact:true})).toBeEnabled();
  expect(f.uploadCount).toBe(1);expect(f.media.find(photo=>photo.id===7)?.url).toBe(adminProduct.image);const cover=f.media.find(photo=>photo.variantId===10&&photo.primary)!;expect(cover.url).toContain('uploaded=');
  await expect(gallery.locator('.editor-gallery-cover img')).toHaveAttribute('src',cover.url);
  await gallery.locator('.editor-photo-item').filter({has:page.locator('img[src*="variant=10"]')}).getByRole('button',{name:/^Удалить фото /}).click();
  await editor.getByRole('button',{name:'Сохранить',exact:true}).click();await expect(editor).toHaveCount(0);await expect.poll(()=>f.mutations.filter(req=>req.path.endsWith('editor-commit')).length).toBe(2);await page.goto('/admin?section=products&product=1&editor=media');
  expect(f.media.some(photo=>photo.id===9)).toBe(false);
  await page.reload();await expect(gallery).toBeFocused();await expect(gallery.locator('.editor-gallery-cover img')).toHaveAttribute('src',cover.url);
});
