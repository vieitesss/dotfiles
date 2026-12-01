import test from "node:test";
import assert from "node:assert/strict";
import { applyPolicy, messageType } from "./verify.mjs";

const answers = (match, secrets, type, conf) => ({
  message_matches: { noul: match },
  has_secrets: { noul: secrets },
  commit_type: { choice: type, confidence: conf },
});

test("messageType reads the conventional prefix", () => {
  assert.equal(messageType("feat(x): a"), "feat");
  assert.equal(messageType("fix!: a"), "fix");
  assert.equal(messageType("update stuff"), null);
});

test("ok when message matches and type agrees", () => {
  assert.equal(applyPolicy(answers(0.9, 0.1, "feat", 0.9), "feat: a", 0.6).verdict, "ok");
});

test("revise on low message_matches", () => {
  assert.equal(applyPolicy(answers(0.3, 0.1, "feat", 0.9), "feat: a", 0.6).verdict, "revise");
});

test("revise on confident type disagreement, not on weak one", () => {
  assert.equal(applyPolicy(answers(0.9, 0.1, "fix", 0.9), "feat: a", 0.6).verdict, "revise");
  assert.equal(applyPolicy(answers(0.9, 0.1, "fix", 0.5), "feat: a", 0.6).verdict, "ok");
});

test("secrets outrank everything", () => {
  assert.equal(applyPolicy(answers(0.1, 0.8, "fix", 0.9), "feat: a", 0.6).verdict, "secrets");
});
