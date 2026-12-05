import assert from "node:assert/strict";
import test from "node:test";
import { galleryQuery, unifiedPhotoOrder, sameGalleryBases } from "../src/unifiedGallery.ts";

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
