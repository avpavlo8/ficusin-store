import test from "node:test";
import assert from "node:assert/strict";
import { projectMarketplaceTexts, sharedTextInput } from "../src/marketplaceTexts.ts";
import { requiredEditorAttributes } from "../src/editorRequiredAttributes.ts";

const channel = (name) => ({
  name,
  description: name,
  enabled: true,
  mode: "link",
  article: "sku",
  existingId: "42",
  category: { id: "10" },
});
const row = {
  id: "D9",
  label: "D9",
  attributes: {},
  price: "1000",
  marketplace: { wb: channel("WB"), ozon: channel("Ozon") },
  flowwow: channel("FW"),
};
test("opening mixed legacy channel texts does not change their stored payload", () => {
  assert.equal(projectMarketplaceTexts(row, {}), row);
  assert.deepEqual(sharedTextInput(["one", "two"], "site", "mixed"), {
    value: "",
    placeholder: "mixed",
  });
  assert.deepEqual(sharedTextInput([undefined, undefined], "site", "mixed"), {
    value: "",
    placeholder: "С сайта: site",
  });
  assert.equal(sharedTextInput(["", ""], "site", "mixed").value, "");
  assert.deepEqual(sharedTextInput(["one", "two"], "site", "mixed", ""), {
    value: "",
    placeholder: "",
  });
});
test("shared edits write both selected titles and three descriptions, keeping paused or ambiguous channels intact", () => {
  const pending = {
    ...row,
    marketplaceTextEdits: { name: "Shared title", description: "Shared description" },
  };
  const updated = projectMarketplaceTexts(pending, {});
  assert.equal(updated.flowwow.name, "FW");
  assert.equal(updated.flowwow.description, "Shared description");
  for (const key of ["wb", "ozon"]) {
    assert.equal(updated.marketplace[key].name, "Shared title");
    assert.equal(updated.marketplace[key].description, "Shared description");
    assert.equal(updated.marketplace[key].updateLinkedContent, true);
  }
  const paused = {
    ...pending,
    marketplace: {
      ...pending.marketplace,
      ozon: { ...pending.marketplace.ozon, publicationPaused: true },
    },
  };
  assert.equal(
    projectMarketplaceTexts(paused, { wb: "!ambiguous" }).marketplace.wb,
    paused.marketplace.wb,
  );
  assert.equal(projectMarketplaceTexts(paused, {}).marketplace.ozon, paused.marketplace.ozon);
  assert.equal(row.marketplace.wb.name, "WB");
});
test("a shared blank description is validated by each selected channel schema", async () => {
  const pending = { ...row, marketplaceTextEdits: { description: " " } };
  const read = async (path) =>
    path.includes("flowwow")
      ? { data: [{ field: "description", name: "Описание", type: "text", required: true }] }
      : { data: { result: [{ id: 1, name: "Аннотация", is_required: true }] } };
  const result = await requiredEditorAttributes(
    { name: "site", description: "site description", variants: [pending] },
    {},
    read,
  );
  assert.equal(result.length, 3);
});
