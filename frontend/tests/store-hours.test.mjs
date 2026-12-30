import assert from "node:assert/strict";
import test from "node:test";
import { storeHours } from "../src/lib/storeHours.ts";

test("holiday schedule uses Moscow dates and expires automatically", () => {
  const regular = ["Ежедневно, 08:00–20:00"];
  const holidays = [
    "31 декабря 2026: 08:00–16:00",
    "1–3 января 2027: выходные",
    "С 4 января: ежедневно, 08:00–20:00",
  ];

  assert.deepEqual(storeHours(new Date("2026-12-29T20:59:59Z")), regular);
  for (const date of [
    "2026-12-29T21:00:00Z",
    "2026-12-31T12:00:00Z",
    "2026-12-31T21:00:00Z",
    "2027-01-03T20:59:59Z",
  ]) {
    assert.deepEqual(storeHours(new Date(date)), holidays);
  }
  assert.deepEqual(storeHours(new Date("2027-01-03T21:00:00Z")), regular);
  assert.deepEqual(storeHours(new Date("2027-12-31T12:00:00Z")), regular);
});
