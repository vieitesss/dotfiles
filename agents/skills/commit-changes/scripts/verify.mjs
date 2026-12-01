#!/usr/bin/env node
//
// verify.mjs — Jev (TypeSafe System One) guardrail for one staged commit.
//
// Issue 0002 (docs/issues/0002-jev-commit-changes-guardrails.md). Jev never
// writes the message; it only checks the one you drafted against the staged
// diff, in one parallel request:
//   message_matches (Noul)   does the message accurately describe the diff?
//   has_secrets     (Noul)   does the diff add a likely secret?
//   commit_type     (Choice) feat / fix / docs / refactor / test / chore
//
// Usage (after staging a group and drafting its message):
//   node verify.mjs "feat: add retry to fetch" [--threshold 0.6] [--json]
//
// Verdicts: ok | revise (message_matches < threshold or type disagrees with
// the message prefix) | secrets (has_secrets >= SECRETS_THRESHOLD).
// Exit codes: 0 ok · 1 revise or secrets · 2 git failure or bad usage ·
// 3 no TYPESAFE_API_KEY (skip the check) · 4 Jev call failed (skip the check).

import { execFileSync } from "node:child_process";
import { realpathSync } from "node:fs";
import { pathToFileURL } from "node:url";

const DIFF_CAP = 12000;
const SECRETS_THRESHOLD = 0.5;
const TYPE_CONFIDENCE = 0.8;
const TYPES = ["feat", "fix", "docs", "refactor", "test", "chore"];

const QUESTIONS = {
  message_matches: {
    type: "noul",
    instructions:
      "`message` is a one-line commit message. `diff` is the staged change it will be " +
      "committed with. Is the message a fair one-line summary of the diff? A short message " +
      "that names the main change is fine; judge only whether it is consistent with the diff " +
      "and does not claim something the diff does not do.",
    criteria: {
      true: "The message is a fair, consistent summary of the diff's main change.",
      false: "The message describes a different change, omits the main change, or claims something the diff does not do.",
    },
  },
  has_secrets: {
    type: "noul",
    instructions:
      "Does `diff` add a likely secret or sensitive value: an API key, token, password, " +
      "private key, or credential? Placeholders and variable names alone are not secrets.",
    criteria: {
      true: "An added line contains a likely real secret.",
      false: "No added line contains a likely real secret.",
    },
  },
  commit_type: {
    type: "choice",
    instructions: "Which Conventional Commit type best fits `diff`?",
    criteria: {
      feat: "Adds new user-visible behavior or capability.",
      fix: "Corrects a bug or wrong behavior.",
      docs: "Changes documentation or comments only.",
      refactor: "Restructures code without changing behavior.",
      test: "Adds or changes tests only.",
      chore: "Tooling, config, dependencies, or maintenance.",
    },
  },
};

function stagedDiff() {
  return execFileSync("git", ["diff", "--cached", "--no-color"], {
    encoding: "utf8",
    maxBuffer: 64 * 1024 * 1024,
  });
}

function messageType(message) {
  const m = /^(\w+)(\([^)]*\))?!?:/.exec(message);
  return m && TYPES.includes(m[1]) ? m[1] : null;
}

// secrets first: a leaked secret outranks a wording problem.
function applyPolicy(answers, message, threshold) {
  const reasons = [];
  if (answers.has_secrets.noul >= SECRETS_THRESHOLD) {
    return { verdict: "secrets", reasons: [`has_secrets ${answers.has_secrets.noul.toFixed(2)}`] };
  }
  if (answers.message_matches.noul < threshold) {
    reasons.push(`message_matches ${answers.message_matches.noul.toFixed(2)} < ${threshold}`);
  }
  const wanted = answers.commit_type;
  const given = messageType(message);
  if (given && wanted.choice !== given && wanted.confidence >= TYPE_CONFIDENCE) {
    reasons.push(`type is ${given}, Jev says ${wanted.choice} (conf ${wanted.confidence.toFixed(2)})`);
  }
  return { verdict: reasons.length ? "revise" : "ok", reasons };
}

function parseArgs(argv) {
  const args = { message: null, threshold: 0.6, json: false };
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === "--threshold") args.threshold = Number(argv[++i]);
    else if (argv[i] === "--json") args.json = true;
    else if (args.message === null) args.message = argv[i];
    else args.message = null;
  }
  if (!args.message || !(args.threshold > 0 && args.threshold <= 1)) {
    process.stderr.write('usage: verify.mjs "<one-line message>" [--threshold 0.6] [--json]\n');
    process.exit(2);
  }
  return args;
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  if (!process.env.TYPESAFE_API_KEY) {
    process.stderr.write("verify: TYPESAFE_API_KEY not set — skip the check\n");
    process.exit(3);
  }
  let diff;
  try {
    diff = stagedDiff();
  } catch (err) {
    process.stderr.write(`verify: git failed: ${err.message}\n`);
    process.exit(2);
  }
  if (!diff.trim()) {
    process.stderr.write("verify: nothing staged\n");
    process.exit(2);
  }

  const { TypeSafeClient } = await import("@typesafe-ai/sdk");
  let answers;
  try {
    const response = await new TypeSafeClient().systemOne({
      state: { message: args.message, diff: diff.slice(0, DIFF_CAP) },
      questions: QUESTIONS,
    });
    answers = response.answers;
  } catch (err) {
    process.stderr.write(`verify: Jev call failed: ${err.message} — skip the check\n`);
    process.exit(4);
  }

  const result = { message: args.message, ...applyPolicy(answers, args.message, args.threshold), answers };
  if (args.json) process.stdout.write(JSON.stringify(result, null, 2) + "\n");
  else process.stdout.write(`${result.verdict}${result.reasons.length ? `: ${result.reasons.join("; ")}` : ""}\n`);
  process.exit(result.verdict === "ok" ? 0 : 1);
}

const invokedPath = process.argv[1] ? realpathSync(process.argv[1]) : null;
if (invokedPath !== null && import.meta.url === pathToFileURL(invokedPath).href) await main();

export { applyPolicy, messageType };
