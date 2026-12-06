import assert from "node:assert/strict";
import test from "node:test";
import {
  galleryQuery,
  unifiedPhotoOrder,
  sameGalleryBases,
  needsCommonPhotoOrder,
  needsWBImport,
} from "../src/unifiedGallery.ts";

const photo = (source) => ({ source, id: source, type: "image/jpeg" });
const visible = (url) => ({ url, marketplaceOnly: false });
const exclusive = (url) => ({ url, marketplaceOnly: true });
const card = (photos, id = "78") => ({ productId: id, offerId: "SKU", photos });
const row = { marketplace: { wb: {}, ozon: {} } };

test("site photos lead the combined gallery and source copies have a single scope", () => {
  const sources = {
    groups: [["site", "cdn"]],
    cards: { ozon: card(["cdn", "new"]), wb: card(["new", "wb"]), flowwow: card(["fw"]) },
  };
  assert.deepEqual(unifiedPhotoOrder([photo("site")], row, sources), [
    visible("site"),
    exclusive("new"),
    exclusive("wb"),
    exclusive("fw"),
  ]);
});

test("saved order and removed photos survive pending publication, genuinely new images are added", () => {
  const ozon = { galleryBase: card(["cdn", "removed"]) };
  const current = {
    marketplace: { wb: {}, ozon },
    photoOrder: [exclusive("uploaded"), visible("site")],
  };
  const sources = {
    groups: [
      ["site", "cdn"],
      ["removed", "removed-copy"],
    ],
    cards: { ozon: card(["cdn", "removed-copy", "added-later"]) },
  };
  assert.deepEqual(unifiedPhotoOrder([], current, sources), [
    exclusive("uploaded"),
    visible("site"),
    exclusive("added-later"),
  ]);
  assert.deepEqual(
    unifiedPhotoOrder([], { ...current, photoOrderEdited: true }, sources),
    current.photoOrder,
  );
});

test("gallery lookup excludes disconnected targets and resolves newly selected articles", () => {
  const draft = {
    marketplace: {
      wb: { articleCheck: "found", article: "new" },
      ozon: { articleCheck: "absent" },
    },
    flowwow: { publicationPaused: true },
  };
  assert.deepEqual(
    Object.fromEntries(
      new URLSearchParams(galleryQuery(draft, { ozon: "old", flowwow: "33", wb: "!ambiguous" })),
    ),
    { ozonArticle: "", wbArticle: "new", flowwowArticle: "" },
  );
  assert.equal(galleryQuery(row, {}), null);
  assert.equal(sameGalleryBases({ ozon: card(["a", "b"]) }, { ozon: card(["b", "a"]) }), false);
});

test("WB slots use immutable previews and submitted URLs, including a legacy selection awaiting approval", () => {
  const sources = {
    groups: [["site", "own-A"]],
    cards: { wb: { ...card(["slot-1", "slot-2"]), photoSources: ["own-B", "own-A"] } },
  };
  const draft = { ...row, photoOrder: [visible("site"), exclusive("slot-1")] };
  const order = unifiedPhotoOrder([], draft, sources);
  assert.deepEqual(order, [visible("site"), exclusive("own-B")]);
  assert.ok(needsWBImport(draft, sources));
  assert.ok(needsCommonPhotoOrder(draft, order, sources));
  assert.deepEqual(sources.cards.wb.photos, ["slot-1", "slot-2"]);
});

test("reused WB slots cannot hide new photos or replace previously approved copies", () => {
  const baseline = { ...card(["slot-1", "slot-2"]), photoSources: ["own-A", "removed"] };
  const live = { ...baseline, photoSources: ["own-C", "removed"] };
  const draft = { ...row, photoOrder: [exclusive("own-A")], photoBases: { wb: baseline } };
  assert.deepEqual(unifiedPhotoOrder([], draft, { cards: { wb: live } }), [
    exclusive("own-A"),
    exclusive("own-C"),
  ]);
  assert.equal(sameGalleryBases({ wb: baseline }, { wb: live }), false);
  assert.equal(
    sameGalleryBases({ wb: live }, { wb: { ...live, photoSources: [...live.photoSources] } }),
    true,
  );
  assert.deepEqual(
    unifiedPhotoOrder([], { ...draft, photoOrderEdited: true }, { cards: { wb: live } }),
    draft.photoOrder,
  );
});

test("removed legacy WB slots need explicit replacement and a saved copy survives slot deletion", () => {
  const base = { ...card(["retired", "known"]), photoSources: [undefined, "own-A"] };
  const draft = {
    ...row,
    photoOrder: [exclusive("retired"), visible("known")],
    photoBases: { wb: base },
  };
  const live = { cards: { wb: card([]) } };
  const order = unifiedPhotoOrder([], draft, live);
  assert.deepEqual(order, [exclusive("retired"), visible("own-A")]);
  assert.ok(needsWBImport({ ...draft, photoOrder: order }, live));
  assert.equal(needsWBImport({ ...draft, photoOrder: order.slice(1) }, live), false);
});
test("prefer the owned WB copy when another marketplace has the same picture", () => {
  const sources = {
    groups: [["remote-ozon", "own-A"]],
    cards: { ozon: card(["remote-ozon"]), wb: { ...card(["slot"]), photoSources: ["own-A"] } },
  };
  assert.deepEqual(unifiedPhotoOrder([], row, sources), [exclusive("own-A")]);
});
