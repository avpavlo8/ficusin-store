import assert from "node:assert/strict";
import test from "node:test";
import { editContent, editorContent } from "../src/variantContent.ts";

test("изменения общих полей и индивидуальных полей размера сохраняются независимо", () => {
  const small = {
    id: "small",
    contentOverrides: {
      description: "D13",
      passport: { watering: "Размер D13" },
      attributes: { light: "diffused" },
      importantWarnings: [],
    },
  };
  const large = { id: "large" };
  const draft = {
    description: "D17",
    name: "Самшит",
    passport: { watering: "Размер D17", soil: "Торф" },
    attributes: { light: "sunny", height: 15 },
    faq: [],
    warnings: "",
    variants: [small, large],
  };
  const shown = editorContent(draft, small);
  const patch = editContent(draft, small, {
    description: "Маленький",
    passport: { ...shown.passport, soil: "Грунт", watering: "Новый полив" },
    attributes: { ...shown.attributes, height: 19 },
    warnings: "",
  });
  const result = { ...draft, ...patch };
  assert.equal(editorContent(result, result.variants[0]).description, "Маленький");
  assert.equal(editorContent(result, result.variants[1]).description, "D17");
  assert.deepEqual(result.passport, { soil: "Грунт", watering: "Размер D17" });
  assert.deepEqual(result.variants[0].contentOverrides.passport, { watering: "Новый полив" });
  assert.deepEqual(result.attributes, { height: 19, light: "sunny" });
  assert.deepEqual(result.variants[0].contentOverrides.attributes, { light: "diffused" });
});

test("явно пустой FAQ перенесённого размера остаётся пустым", () => {
  const size = { id: "small", contentOverrides: { passport: { faq: null } } };
  const common = { variants: [size], faq: [{ id: "old", question: "Общий", answer: "Общий" }] };
  assert.deepEqual(editorContent(common, size).faq, []);
  const faq = [{ id: "x", question: "Индивидуальный", answer: "Ответ" }];
  const changed = editContent(common, size, { faq });
  assert.equal(changed.faq, undefined);
  assert.deepEqual(changed.variants[0].contentOverrides.passport.faq, [
    { question: "Индивидуальный", answer: "Ответ" },
  ]);
});
