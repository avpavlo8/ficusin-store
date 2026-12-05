import assert from "node:assert/strict";
import test from "node:test";
import { flowwowDimension, changeDimensionUnit } from "../src/flowwowDimensions.ts";
import { flowwowPlan } from "../src/flowwowTypes.ts";

const dimensions = { height_cm: "40", pot_diameter_cm: 12.7, package_width_cm: 160 };
const field = { field: "height", type: "measure", measure: [{ id: 6 }, { id: 3 }] };
test("Flowwow uses the selected size in centimetres and only its exact dimensional fields", () => {
  assert.deepEqual(flowwowDimension(field, dimensions), { val: 40, measure: 3 });
  assert.deepEqual(flowwowDimension({ ...field, field: "width" }, dimensions), {
    val: 12.7,
    measure: 3,
  });
  assert.equal(flowwowDimension({ ...field, field: "postWidth" }, dimensions), undefined);
  assert.equal(flowwowDimension({ ...field, name: "Высота упаковки" }, dimensions), undefined);
  assert.equal(flowwowDimension({ ...field, type: "decimal" }, dimensions), 40);
});
test("inch-only categories convert cm and respect limits of both the property and its units", () => {
  const inches = { ...field, measure: [{ id: 6, maxDecimalPlaces: 1, minValue: 2, maxValue: 18 }] };
  assert.deepEqual(flowwowDimension(inches, dimensions), { val: 15.7, measure: 6 });
  assert.equal(flowwowDimension({ ...inches, maxValue: 15 }, dimensions), undefined);
  assert.equal(
    flowwowDimension({ ...field, measure: [{ id: 3, maxDecimalPlaces: 0 }] }, { height_cm: 12.7 }),
    undefined,
  );
  assert.equal(flowwowDimension({ ...field, measure: [{ id: 4 }] }, dimensions), undefined);
  assert.equal(changeDimensionUnit(field, 12.7, 3, 6), 5);
  assert.equal(changeDimensionUnit(field, 5, 6, 3), 12.7);
});
test("saved editor plans only carry explicit dimension overrides", () => {
  const remoteDimensions = { height: { val: 71, measure: 3 }, width: { val: 19, measure: 3 } };
  const attributes = { height: { val: 45, measure: 3 } };
  assert.deepEqual(flowwowPlan({ remoteDimensions, attributes }), { attributes });
});
