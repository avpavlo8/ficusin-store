import assert from "node:assert/strict";
import test from "node:test";
import { emptyProductDraft, loadEditorDraft } from "../src/productCreationDraft.ts";

test("opening a product keeps one current draft for its account and preserves unconfirmed saves", (t) => {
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
