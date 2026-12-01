#!/usr/bin/env node
//
// classify.mjs — Jev (TypeSafe System One) input hardening for clockify-fill.
//
// Issue 0004 (docs/issues/0004-jev-clockify-fill.md). Jev only classifies;
// rounding, relative-time arithmetic, and the preview/confirm checkpoint stay
// in the skill.
//
//   events   stdin: JSON [{"text": "...", ...passthrough}]
//            out:   same objects + {event, confidence, flagged}
//            event = start_of_day | lunch_start | lunch_end | end_of_day | none.
//            Works for Chat messages (Step 2.5) and for a conversational
//            statement such as "salí hace 30 min" (pass the user message;
//            the duration arithmetic stays with the agent).
//            flagged = true when confidence < --min-confidence (default 0.7):
//            ask the user instead of trusting or skipping the message.
//
//   project  stdin: JSON {"repo": "owner/name", "titles": ["PR/issue title"],
//                         "projects": ["Clockify project name"]}
//            out:   {repo, project, confidence, cached, flagged}
//            One call per repo; the answer is cached in
//            ${XDG_CACHE_HOME:-~/.cache}/clockify-fill/projects.json and
//            reused until the Clockify project list changes (the list's
//            hash is stored with each entry).
//
// Usage: node classify.mjs events|project [--min-confidence 0.7] [--model m]
// Exit codes: 0 ok · 2 bad usage/input · 3 no TYPESAFE_API_KEY ·
// 4 a Jev call failed (fall back to the skill's keyword table / manual choice).

import { createHash } from "node:crypto";
import { mkdirSync, readFileSync, realpathSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";

const EVENT_QUESTION = {
  type: "choice",
  instructions:
    "`text` is a message a person wrote about their own working day (Spanish or " +
    "English, possibly informal, with typos or emoji). Which work-time event does it " +
    "announce? Choose `none` when it announces none of them.",
  criteria: {
    start_of_day: "Greets or announces starting work for the day (e.g. 'buenas', 'empiezo').",
    lunch_start: "Announces stopping for lunch or a midday break (e.g. 'paro a comer').",
    lunch_end: "Announces being back from lunch or the break (e.g. 'de vuelta').",
    end_of_day: "Announces finishing work for the day or the week (e.g. 'hasta mañana', 'buen finde').",
    none: "Announces none of these events.",
  },
};

function projectQuestion(projects) {
  return {
    type: "choice",
    instructions:
      "`repo` and `titles` describe one repository and some of its pull request or " +
      "issue titles. Which Clockify project does time spent on this repo belong to?",
    criteria: Object.fromEntries(projects.map((p) => [p, `Work on this repository is booked to "${p}".`])),
  };
}

function flagged(confidence, min) {
  return confidence < min;
}

function listHash(projects) {
  return createHash("sha256").update([...projects].sort().join("\n")).digest("hex").slice(0, 16);
}

function cachePath() {
  const base = process.env.XDG_CACHE_HOME || path.join(os.homedir(), ".cache");
  return path.join(base, "clockify-fill", "projects.json");
}

function readCache(file) {
  try {
    return JSON.parse(readFileSync(file, "utf8"));
  } catch {
    return {};
  }
}

function fail(message, code) {
  process.stderr.write(`classify: ${message}\n`);
  process.exit(code);
}

function parseArgs(argv) {
  const [mode, ...rest] = argv;
  const args = { mode, minConfidence: 0.7, model: null };
  for (let i = 0; i < rest.length; i++) {
    if (rest[i] === "--min-confidence") args.minConfidence = Number(rest[++i]);
    else if (rest[i] === "--model") args.model = rest[++i];
    else fail(`unknown argument ${rest[i]}`, 2);
  }
  if (!["events", "project"].includes(mode) || !(args.minConfidence > 0 && args.minConfidence <= 1)) {
    fail("usage: classify.mjs events|project [--min-confidence 0.7] [--model m] (JSON on stdin)", 2);
  }
  return args;
}

function readInput() {
  try {
    return JSON.parse(readFileSync(0, "utf8"));
  } catch (err) {
    return fail(`stdin is not valid JSON: ${err.message}`, 2);
  }
}

async function ask(client, args, state, question) {
  const request = { state, questions: { q: question } };
  if (args.model) request.model = args.model;
  return (await client.systemOne(request)).answers.q;
}

async function classifyEvents(client, args, messages) {
  if (!Array.isArray(messages) || messages.some((m) => typeof m?.text !== "string")) {
    fail('events input must be an array of {"text": string}', 2);
  }
  return Promise.all(
    messages.map(async (m) => {
      const a = await ask(client, args, { text: m.text }, EVENT_QUESTION);
      return { ...m, event: a.choice, confidence: a.confidence, flagged: flagged(a.confidence, args.minConfidence) };
    }),
  );
}

async function classifyProject(client, args, input) {
  const { repo, titles = [], projects } = input ?? {};
  if (typeof repo !== "string" || !Array.isArray(projects) || projects.length === 0) {
    fail('project input needs {"repo": string, "projects": [string, ...]}', 2);
  }
  const file = cachePath();
  const cache = readCache(file);
  const hash = listHash(projects);
  const hit = cache[repo];
  if (hit && hit.listHash === hash && projects.includes(hit.project)) {
    return { repo, project: hit.project, confidence: hit.confidence, cached: true, flagged: false };
  }
  const a = await ask(client, args, { repo, titles }, projectQuestion(projects));
  const result = { repo, project: a.choice, confidence: a.confidence, cached: false, flagged: flagged(a.confidence, args.minConfidence) };
  // A low-confidence guess is shown to the user, never cached as fact.
  if (!result.flagged) {
    mkdirSync(path.dirname(file), { recursive: true });
    cache[repo] = { project: a.choice, confidence: a.confidence, listHash: hash };
    writeFileSync(file, JSON.stringify(cache, null, 2) + "\n");
  }
  return result;
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  if (!process.env.TYPESAFE_API_KEY) fail("TYPESAFE_API_KEY not set — use the skill's manual path", 3);
  const input = readInput();
  const { TypeSafeClient } = await import("@typesafe-ai/sdk");
  const client = new TypeSafeClient();
  try {
    const out = args.mode === "events" ? await classifyEvents(client, args, input) : await classifyProject(client, args, input);
    process.stdout.write(JSON.stringify(out, null, 2) + "\n");
  } catch (err) {
    fail(`Jev call failed: ${err.message} — use the skill's manual path`, 4);
  }
}

const invokedPath = process.argv[1] ? realpathSync(process.argv[1]) : null;
if (invokedPath !== null && import.meta.url === pathToFileURL(invokedPath).href) await main();

export { flagged, listHash, projectQuestion };
