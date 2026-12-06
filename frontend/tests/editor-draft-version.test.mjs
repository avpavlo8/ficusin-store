import assert from "node:assert/strict";
import test from "node:test";
import {
  emptyProductDraft,
  loadEditorDraft,
  saveProductDraft,
  discardProductDraft,
  draftGeneration,
  loadProductDraft,
} from "../src/productCreationDraft.ts";

function storage(t) {
  const values = new Map();
  const previous = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: {
      get length() {
        return values.size;
      },
      key: (i) => Array.from(values.keys())[i] ?? null,
      getItem: (key) => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: (key) => values.delete(key),
    },
  });
  t.after(() =>
    previous
      ? Object.defineProperty(globalThis, "localStorage", previous)
      : delete globalThis.localStorage,
  );
  return values;
}

test("opening a product keeps one current draft for its account and preserves unconfirmed saves", (t) => {
  const values = storage(t);
  const current = "ficusin:product-edit-draft:v2:7:5",
    old = "ficusin:product-edit-draft:v1:5";
  const draft = { ...emptyProductDraft(), name: "Правка менеджера", baseRevision: 12 };
  values.set(current, JSON.stringify(draft));
  for (const suffix of [
    "",
    ":account:7",
    ":account:7:conflict:old",
    ":conflict:old",
    ":account:70",
    ":account:8:conflict:old",
  ])
    values.set(old + suffix, "legacy");
  const load = (rev) =>
    loadEditorDraft(current, { ...emptyProductDraft(), name: "Сервер" }, rev, 5);
  assert.equal(load(undefined).blocked, true);
  assert.equal(values.size, 7);
  assert.equal(load(12).draft.name, "Правка менеджера");
  assert.deepEqual(
    [...values.keys()],
    [current, old + ":account:70", old + ":account:8:conflict:old"],
  );
  assert.equal(load(13).draft.name, "Сервер");
  assert.equal(values.has(current), false);
  values.set(
    current,
    JSON.stringify({ ...draft, pendingSave: { saveId: "frozen", accountId: 7, productId: 5 } }),
  );
  assert.equal(load(13).draft.pendingSave.saveId, "frozen");
});

test("discard clears only this product, rejects old autosaves and ignores late stale journals", async (t) => {
  const values = storage(t);
  const own = "ficusin:product-edit-draft:v2:7:5",
    other = "ficusin:product-edit-draft:v2:7:6";
  const old = { ...emptyProductDraft(), name: "Правка", baseRevision: 12 };
  saveProductDraft(old, own);
  const previous = values.get(own);
  values.set(own + ":migration-backup:v1", previous);
  values.set(other, previous);
  await discardProductDraft(own, null);
  assert.equal(values.get(own), undefined);
  assert.equal(values.get(own + ":migration-backup:v1"), undefined);
  assert.equal(values.get(other), previous);
  assert.equal(saveProductDraft(old, own, null), false);
  values.set(own, previous); // delayed storage write from an editor opened before the reset
  assert.equal(loadEditorDraft(own, { ...old, name: "На сайте" }, 12, 5).draft.name, "На сайте");
  assert.equal(loadProductDraft(own).draft.name, "");
  const generation = draftGeneration(own);
  assert.ok(generation);
  assert.equal(saveProductDraft({ ...old, name: "Новая правка" }, own, generation), true);
  await discardProductDraft(own, null); // stale second tab cannot erase a newer edit
  assert.equal(loadEditorDraft(own, old, 12, 5).draft.name, "Новая правка");
});

test("discard keeps an unconfirmed save and its receipt identity", async (t) => {
  const values = storage(t),
    key = "ficusin:product-edit-draft:v2:1:18";
  const draft = JSON.stringify({ ...emptyProductDraft(), pendingSave: { saveId: "unconfirmed" } });
  values.set(key, draft);
  await assert.rejects(discardProductDraft(key, null), /подтверждения/);
  assert.equal(values.get(key), draft);
  assert.equal(draftGeneration(key), null);
});
