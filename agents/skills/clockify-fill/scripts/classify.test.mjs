import test from "node:test";
import assert from "node:assert/strict";
import { flagged, listHash, projectQuestion } from "./classify.mjs";

test("flagged below the minimum confidence only", () => {
  assert.equal(flagged(0.69, 0.7), true);
  assert.equal(flagged(0.7, 0.7), false);
});

test("listHash ignores order, changes with the list", () => {
  assert.equal(listHash(["A", "B"]), listHash(["B", "A"]));
  assert.notEqual(listHash(["A", "B"]), listHash(["A", "C"]));
});

test("projectQuestion has one criterion per project", () => {
  assert.deepEqual(Object.keys(projectQuestion(["A", "B"]).criteria), ["A", "B"]);
});
