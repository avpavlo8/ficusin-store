import assert from "node:assert/strict";
import test from "node:test";
import {
  galleryQuery,
  sharedOrderEdited,
  channelPhotoOrder,
  coverFirst,
  coverPhotoRefs,
  displayedPhotoCovers,
  coverEditsAfterArticleChange,
  coverEditGallery,
  remainingPhotoCovers,
  resolvePhotoCovers,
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

test("independent covers promote exactly one photo and follow the common order after removal", () => {
  const urls = ["site", "second", "exclusive"];
  const order = [visible("site"), visible("second"), exclusive("exclusive")];
  const covers = { wb: "exclusive", ozon: "second" };
  assert.deepEqual(coverFirst(urls, covers.wb), ["exclusive", "site", "second"]);
  assert.deepEqual(coverFirst(urls, covers.ozon), ["second", "site", "exclusive"]);
  assert.deepEqual(urls, ["site", "second", "exclusive"]);
  assert.deepEqual(remainingPhotoCovers(covers, order.slice(0, 2)), { ozon: "second" });
  assert.equal(remainingPhotoCovers(undefined, order), undefined);
  const draft = { ...row, photoOrder: order, photoCovers: covers };
  const cards = {
    wb: { ...card(["slot1", "slot2", "slot3"]), photoSources: ["exclusive", "second"] },
    ozon: card(["second", "exclusive"]),
    flowwow: card(["second"]),
  };
  assert.equal(needsCommonPhotoOrder(draft, order, { cards }), false);
});

test("choosing a legacy card cover keeps its other photos and de-duplicates equivalent sources", () => {
  const source = {
    groups: [["shared", "cdn"]],
    cards: { wb: { ...card(["slot1", "slot2"]), photoSources: ["immutable", "cdn"] } },
  };
  const order = [
    visible("site"),
    visible("shared"),
    exclusive("immutable"),
    exclusive("other-channel"),
  ];
  assert.deepEqual(coverEditGallery(row, "wb", order, source, "shared"), ["shared", "immutable"]);
  assert.deepEqual(coverEditGallery(row, "wb", order, source), ["shared", "immutable"]);
  assert.deepEqual(coverEditGallery(row, "ozon", order, { cards: {} }, "immutable"), [
    "immutable",
    "shared",
    "other-channel",
  ]);
});

test("an uploaded cover resolves through the same file ID before connecting a marketplace", async () => {
  const ref = "draft-photo:local-19/" + encodeURIComponent("Новый лист.jpg");
  const order = [visible("site"), exclusive(ref)];
  const covers = remainingPhotoCovers({ wb: ref }, order);
  const projected = await resolvePhotoCovers(covers, async (item) => {
    assert.equal(item.id, "local-19");
    assert.equal(item.name, "Новый лист.jpg");
    return "https://shop.test/large/19.jpg";
  });
  assert.deepEqual(projected, { wb: "https://shop.test/large/19.jpg" });
  assert.deepEqual(covers, { wb: ref });
});

test("replacing an article discards only its old target's cover edit", () => {
  const draft = {
    ...row,
    marketplace: { wb: { article: "old" }, ozon: {} },
    photoCovers: { wb: "wb", ozon: "ozon" },
    photoCoverEdits: { wb: { gallery: ["wb"], base: card(["wb"]) } },
  };
  const changed = { wb: { article: "new" }, ozon: {} };
  assert.deepEqual(coverEditsAfterArticleChange(draft, changed), {
    photoCovers: { ozon: "ozon" },
    photoCoverEdits: {},
  });
  assert.deepEqual(
    coverEditsAfterArticleChange({ ...draft, photoOrder: [visible("wb")] }, changed),
    { photoCovers: draft.photoCovers, photoCoverEdits: {} },
  );
  assert.deepEqual(
    coverEditsAfterArticleChange({ ...draft, marketplace: row.marketplace }, changed),
    {},
  );
});

test("explicit covers and their CDN aliases are exclusive while the inherited first photo stays visible", () => {
  const sources = { cards: {}, groups: [["site-second", "ozon-copy"]] };
  const draft = {
    ...row,
    photoOrder: [visible("first"), visible("site-second"), visible("third")],
    photoCovers: { ozon: "ozon-copy", wb: "third" },
  };
  const order = unifiedPhotoOrder([], draft, sources);
  assert.deepEqual(order, [visible("first"), exclusive("site-second"), exclusive("third")]);
  assert.deepEqual(displayedPhotoCovers(draft.photoCovers, order, sources), {
    ozon: "site-second",
    wb: "third",
  });
  assert.ok(coverPhotoRefs({ wb: "third" }, sources).has("third"));
  assert.deepEqual(
    unifiedPhotoOrder(
      [],
      { ...draft, photoOrderEdited: true, photoCovers: {}, hiddenCoverPhotos: ["third"] },
      sources,
    ),
    [visible("first"), visible("site-second"), exclusive("third")],
  );
});

test("an explicit cover remains editable after removing the last site photo without a live card", () => {
  const draft = { ...row, photoCovers: { wb: "local-copy" } };
  assert.deepEqual(unifiedPhotoOrder([], draft, { cards: {} }), [exclusive("local-copy")]);
});

test("reopening an edited draft keeps one tile with both marketplace covers", () => {
  const sources = { groups: [["original", "wb-copy", "ozon-copy"]], cards: {} };
  const draft = {
    ...row,
    photoOrderEdited: true,
    photoOrder: [
      visible("other"),
      exclusive("original"),
      exclusive("wb-copy"),
      exclusive("ozon-copy"),
    ],
    photoCovers: { wb: "wb-copy", ozon: "ozon-copy" },
  };
  const order = unifiedPhotoOrder([], draft, sources);
  assert.deepEqual(order, [visible("other"), exclusive("original")]);
  assert.deepEqual(displayedPhotoCovers(draft.photoCovers, order, sources), {
    wb: "original",
    ozon: "original",
  });
});

test("Flowwow has its own visible cover without the storefront cover or MP slides", async () => {
  const order = [
    visible("site"),
    exclusive("slide"),
    ...Array.from({ length: 8 }, (_, n) => visible(String(n))),
  ];
  const sources = { cards: {}, productCover: "site" };
  assert.deepEqual(channelPhotoOrder(order, "flowwow", "7", sources), [
    "7",
    "0",
    "1",
    "2",
    "3",
    "4",
  ]);
  assert.deepEqual(channelPhotoOrder(order, "flowwow", "slide", sources), [
    "0",
    "1",
    "2",
    "3",
    "4",
    "5",
  ]);
  assert.deepEqual(
    unifiedPhotoOrder([], { ...row, photoOrder: order, photoCovers: { flowwow: "7" } }, sources),
    order.slice(1),
  );
  assert.deepEqual(await resolvePhotoCovers({ flowwow: "7" }, async (item) => item.source), {
    flowwow: "7",
  });
});

test("Flowwow cover and scope preserve a linked 15-photo Ozon gallery even with 19 shared photos", () => {
  const order = [
    visible("site"),
    visible("plant"),
    visible("pot"),
    ...Array.from({ length: 17 }, (_, i) => exclusive("slide" + i)),
  ];
  const draft = { ...row, photoOrder: order, photoOrderEdited: true, flowwowScopeOnly: true };
  assert.equal(channelPhotoOrder(order, "ozon").length, 19);
  assert.deepEqual(channelPhotoOrder(order, "flowwow", "pot"), ["pot", "plant"]);
  assert.equal(sharedOrderEdited(draft), false);
  const links = { ozon: "oz", wb: "wb", flowwow: "fw" };
  const cards = { ozon: card(["a"]), flowwow: card(["x"]) };
  assert.equal(galleryQuery(draft, links, true), "ozonArticle=&wbArticle=");
  assert.ok(sameGalleryBases(cards, { flowwow: cards.flowwow }, { row: draft, links }));
  assert.ok(!sameGalleryBases(cards, { flowwow: card(["y"]) }, { row: draft, links }));
  assert.ok(
    !sameGalleryBases(
      cards,
      { flowwow: cards.flowwow },
      { row: { ...draft, photoCoverEdits: { ozon: { gallery: ["new"] } } }, links },
    ),
  );
  assert.equal(sharedOrderEdited({ ...draft, flowwowScopeOnly: false }), true);
  assert.equal(sharedOrderEdited({ ...draft, flowwowScopeOnly: undefined }), true);
});
