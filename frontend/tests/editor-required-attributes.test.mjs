import test from "node:test";
import assert from "node:assert/strict";
import {
  requiredEditorAttributes,
  validateEditorSubmission,
} from "../src/editorRequiredAttributes.ts";
import { blankMarketplaceChannel } from "../src/catalogEditorChannels.ts";

function variant() {
  const ch = {
    ...blankMarketplaceChannel(),
    enabled: true,
    article: "SKU",
    category: { id: "10", typeId: 20 },
  };
  return {
    label: "D9",
    price: "100",
    serverId: 9,
    attributes: { pot_diameter_cm: 9, height_cm: 15 },
    marketplace: {
      wb: { ...ch },
      ozon: { ...ch },
      brand: "Бренд",
      model: "Модель",
      tnved: "1234567890",
      units: 1,
    },
    flowwow: { ...ch, attributes: { paid: false, alternative: "Сорт" } },
  };
}
const draft = (...variants) => ({
  name: "Фикус",
  description: "Из сайта",
  media: [{ type: "image/jpeg" }],
  variants,
});
const read = async (path) => {
  if (path.includes("flowwow"))
    return {
      data: [
        { field: "height", name: "Высота", type: "measure", required: true, measure: [{ id: 3 }] },
        { field: "paid", name: "Платная упаковка", type: "bool", required: true },
        { field: "variety", name: "Разновидность", required: true, dependsOn: ["alternative"] },
        { field: "stock", name: "Остаток", required: true },
      ],
    };
  const fields = [
    { id: 1, required: true, name: "Аннотация" },
    { id: 2, required: true, name: "Диаметр горшка" },
    { id: 3, required: true, name: "Страна производства" },
  ];
  return { data: { result: fields } };
};
test("saving names each active marketplace and size with missing attributes, including unopened variants", async () => {
  const first = variant(),
    second = variant();
  second.flowwow.attributes = { paid: false, height: { measure: 3 } };
  second.attributes.height_cm = undefined;
  second.label = "D12";
  second.marketplace.wb.publicationPaused = true;
  second.marketplace.ozon.attributes = { 3: [{ value: "Россия" }] };
  first.marketplace.ozon.description = " ";
  assert.deepEqual(await requiredEditorAttributes(draft(first, second), {}, read), [
    "Ozon · D9 — Аннотация, Страна производства",
    "Wildberries · D9 — Страна производства",
    "Flowwow · D12 — Высота, Разновидность",
  ]);
});
test("a new WB card requires its own TN VED code and loads its subject dictionary", async () => {
  const row = variant();
  row.marketplace.ozon.enabled = false;
  row.flowwow.enabled = false;
  const requests = [];
  const readWB = async (path) => {
    requests.push(path);
    return { data: { data: [{ charcID: 8, name: "Код ТН ВЭД", required: true }] } };
  };
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, readWB), [
    "Wildberries · D9 — Код ТН ВЭД",
  ]);
  row.marketplace.wb.tnved = "0604204000";
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, readWB), []);
  assert.ok(requests.some((path) => path.includes("kind=tnved&category=10&q=0604204000")));
});
test("existing remote attributes survive unsupplied values, explicit clears are checked", async () => {
  const row = variant();
  row.marketplace.ozon.attributes = { 3: " " };
  row.marketplace.wb.attributes = {};
  row.flowwow.attributes = {};
  assert.deepEqual(
    await requiredEditorAttributes(
      draft(row),
      { 9: { wb: "wb", ozon: "oz", flowwow: "fw" } },
      read,
    ),
    ["Ozon · D9 — Страна производства"],
  );
});
test("no references are needed for a site-only draft or archived variants", async () => {
  const first = variant(),
    archived = variant();
  archived.archived = true;
  first.marketplace.wb.enabled = false;
  first.marketplace.ozon.enabled = false;
  first.flowwow.enabled = false;
  assert.deepEqual(
    await requiredEditorAttributes(draft(first, archived), {}, () =>
      assert.fail("unselected channel lookup"),
    ),
    [],
  );
});

test("Flowwow required composition and documents require complete rows", async () => {
  const row = variant();
  row.marketplace.ozon.enabled = false;
  row.marketplace.wb.enabled = false;
  const read = async () => ({
    data: [
      { field: "bundle", name: "Состав", type: "consist", required: true },
      { field: "docs", name: "Документ", type: "compliance_documents", required: true },
    ],
  });
  row.flowwow.attributes = {
    bundle: [{ name: "Фикус", quantity: 1, measure: 1 }],
    docs: [{ type: 3 }, { link: "example" }],
  };
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, read), [
    "Flowwow · D9 — Документ",
  ]);
  row.flowwow.attributes.docs[1].type = 4;
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, read), []);
});
test("editing only the website with linked cards needs no remote reference reads", async () => {
  const row = variant();
  row.flowwow.attributes = {};
  assert.deepEqual(
    await requiredEditorAttributes(draft(row), { 9: { wb: "wb", ozon: "oz", flowwow: "fw" } }, () =>
      assert.fail("no explicit required clear"),
    ),
    [],
  );
});

test("an edit while the schema loads is checked before the first product create", async () => {
  const row = variant();
  row.marketplace.wb.enabled = false;
  row.marketplace.ozon.enabled = false;
  let current = draft(row),
    count = 0;
  const gate = Promise.withResolvers();
  const pending = validateEditorSubmission(
    () => current,
    {},
    true,
    async () => {
      count++;
      await gate.promise;
      return { data: [{ field: "name", name: "Название", type: "text", required: true }] };
    },
  );
  current = { ...current, name: " " };
  gate.resolve();
  await assert.rejects(pending, /Название/);
  assert.equal(count, 1);
});

test("Flowwow creation checks photos and uses the selected season's postal dimensions", async () => {
  const row = variant();
  row.marketplace.ozon.enabled = false;
  row.marketplace.wb.enabled = false;
  row.flowwow.attributes = { isPostDelivery: true };
  Object.assign(row.attributes, {
    package_winter_length_cm: 40,
    package_winter_width_cm: 25,
    package_winter_height_cm: 60,
    package_weight_grams: 700,
  });
  const read = async (path) =>
    path.endsWith("settings")
      ? { values: { "cdek.packaging_season": "winter" } }
      : {
          data: ["postWidth", "postHeight", "postLength", "postWeight"].map((field) => ({
            field,
            name: field,
            type: "measure",
            required: true,
            measure: [{ id: field === "postWeight" ? 2 : 3 }],
          })),
        };
  assert.deepEqual(await requiredEditorAttributes({ ...draft(row), media: [] }, {}, read), [
    "Flowwow · D9 — Фотография",
  ]);
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, read), []);
  delete row.attributes.package_winter_length_cm;
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, read), [
    "Flowwow · D9 — postWidth, postHeight, postLength, postWeight",
  ]);
});

test("ficus category requires the order minimum, watering frequency and description while stock comes from Saby", async () => {
  const row = variant();
  row.marketplace.ozon.enabled = false;
  row.marketplace.wb.enabled = false;
  row.flowwow.category = { id: "431", name: "Фикус" };
  row.flowwow.description = " ";
  const fields = [
    { field: "minOrderCount", name: "Минимальный заказ", type: "decimal", required: true },
    { field: "wateringFrequency", name: "Частота полива", type: "select", required: true },
    { field: "description", name: "Описание", type: "text", required: true },
    {
      field: "stock",
      name: "Остаток",
      type: "decimal",
      required: true,
      dependsOn: ["productionTime"],
    },
    {
      field: "productionTime",
      name: "Время изготовления",
      type: "measure",
      required: true,
      dependsOn: ["stock"],
    },
  ];
  const read = async () => ({ data: fields });
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, read), [
    "Flowwow · D9 — Минимальный заказ, Частота полива, Описание",
  ]);
  row.flowwow.attributes = { minOrderCount: 1, wateringFrequency: 2 };
  delete row.flowwow.description;
  assert.deepEqual(await requiredEditorAttributes(draft(row), {}, read), []);
});
