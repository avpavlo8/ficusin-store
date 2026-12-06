import assert from "node:assert/strict";
import test from "node:test";
import { variantGallery, variantMediaToPersist } from "../src/galleryOrder.ts";

test("shared cover is inherited; existing variant entries keep their identity and position", () => {
  const cover = {
    id: "cover",
    serverId: 7,
    source: "https://images.example/cover.jpg",
    type: "image/jpeg",
    name: "Cover",
  };
  const first = {
    id: "first-photo",
    serverId: 8,
    source: "https://images.example/first.jpg",
    type: "image/jpeg",
    name: "First",
  };
  const second = {
    ...first,
    id: "second-photo",
    serverId: 9,
    source: "https://images.example/second.jpg",
  };
  const draft = {
    media: [cover],
    cover,
    variants: [
      { id: "first", media: [first], mediaCustomized: true },
      {
        id: "second",
        media: [{ ...cover, id: "old-cover-copy", serverId: 10 }, second],
        mediaCustomized: true,
      },
    ],
  };
  assert.deepEqual(variantGallery(draft, "first"), [cover, first]);
  assert.deepEqual(variantGallery(draft, "second"), draft.variants[1].media);
  assert.deepEqual(variantMediaToPersist(draft, "first"), [first]);
  assert.deepEqual(variantMediaToPersist(draft, "second"), draft.variants[1].media);
  assert.deepEqual(
    variantMediaToPersist(
      { ...draft, variants: [{ id: "first", media: [], mediaCustomized: true }] },
      "first",
    ),
    [],
  );
});

test("an explicitly empty size never displays an inherited site cover", () => {
  const cover = { id: "common", name: "Common", type: "image/jpeg" };
  const own = { id: "own", name: "Size photo", type: "image/jpeg" };
  const draft = {
    cover,
    media: [cover],
    variants: [
      { id: "hidden", siteGalleryExplicit: true, media: [] },
      { id: "visible", siteGalleryExplicit: true, media: [own] },
      { id: "inheriting", media: [] },
    ],
  };
  assert.deepEqual(variantGallery(draft, "hidden"), []);
  assert.deepEqual(variantGallery(draft, "visible"), [own]);
  assert.deepEqual(variantGallery(draft, "inheriting"), [cover]);
});
