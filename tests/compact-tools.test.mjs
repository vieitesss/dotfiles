// Test for pi/agent/extensions/compact-tools.ts. Run: node --test tests/compact-tools.test.mjs
//
// Covers the part that touches no terminal: the argument a collapsed row names,
// the summary it adds, the one line it draws, the error lines under it, and how
// the row hands the two slots back to the next renderer once it is expanded.

import assert from "node:assert/strict";
import test from "node:test";

import {
	compactRenderers,
	errorLines,
	formatLine,
	keyArg,
	summarize,
} from "../pi/agent/extensions/compact-tools.ts";

/** A theme that keeps the text and drops the color. */
const plain = { fg: (_color, text) => text, bold: (text) => text };

/** A tool result whose text blocks hold `text`. */
const result = (text) => ({ content: [{ type: "text", text }] });

/** A component with the lines the test asserts on. */
const component = (...lines) => ({ render: () => lines, invalidate: () => {} });

/** The render context pi passes to a slot renderer. */
const context = (over) => ({
	args: { path: "a.ts" },
	cwd: "/repo",
	expanded: false,
	isPartial: true,
	isError: false,
	durationMs: undefined,
	outputPad: 1,
	invalidate: () => {},
	...over,
});

test("names the argument that says what the call touches", () => {
	assert.equal(keyArg("read", { path: "/repo/src/a.ts" }, { cwd: "/repo" }), "src/a.ts");
	assert.equal(keyArg("bash", { command: "git status" }), "git status");
	assert.equal(keyArg("grep", { pattern: "TODO", path: "src" }), "TODO");
	assert.equal(keyArg("edit", { path: "src/a.ts", edits: [] }), "src/a.ts");
	assert.equal(keyArg("mcp__srv__do", { size: 1, name: "hello" }), "hello");
});

test("shortens a path against the cwd, then against home", () => {
	assert.equal(keyArg("read", { path: "/repo/src/a.ts" }, { cwd: "/repo" }), "src/a.ts");
	assert.equal(keyArg("read", { path: "/home/u/x/y" }, { cwd: "/repo", home: "/home/u" }), "~/x/y");
	assert.equal(keyArg("read", { path: "src/a.ts" }, { cwd: "/repo" }), "src/a.ts");
});

test("keeps the first line of a multi-line argument", () => {
	assert.equal(keyArg("task", { prompt: "line one\nline two" }), "line one");
	assert.equal(keyArg("bash", { command: "echo a\necho b" }), "echo a");
});

test("sums up a result only when it is cheap to count", () => {
	assert.equal(summarize("read", {}, result("l1\nl2\nl3")), "3 lines");
	assert.equal(summarize("grep", {}, result("No matches found")), "0 matches");
	assert.equal(summarize("grep", {}, result("a:1\nb:2")), "2 matches");
	assert.equal(summarize("bash", {}, result("Command exited with code 2")), "exit 2");
	assert.equal(summarize("bash", {}, result("ok")), "exit 0");
	assert.equal(summarize("read", {}, undefined), undefined);
	assert.equal(summarize("mcp__srv__do", {}, result("whatever")), undefined);
});

test("sums up an edit as lines added and removed", () => {
	const args = { path: "a.ts", edits: [{ oldText: "a\nb", newText: "a\nb\nc" }] };
	assert.equal(summarize("edit", args, result("ok")), "+3 −2");
	assert.equal(summarize("write", { path: "a.ts", content: "a\nb" }, result("ok")), "2 lines");
});

test("draws the collapsed row as one line", () => {
	assert.equal(
		formatLine(
			[
				{ color: "success", text: "✓" },
				{ color: "toolTitle", text: " read" },
				{ color: "toolOutput", text: "  src/a.ts" },
				{ color: "dim", text: " · 3 lines" },
				{ color: "dim", text: " · 12ms" },
			],
			plain,
			80,
		),
		"✓ read  src/a.ts · 3 lines · 12ms",
	);
});

test("truncates the row to the width with an ellipsis", () => {
	const parts = [
		{ color: "success", text: "✓" },
		{ color: "toolTitle", text: " read" },
		{ color: "toolOutput", text: "  src/a.ts" },
	];
	assert.equal(formatLine(parts, plain, 80), "✓ read  src/a.ts");
	assert.equal(formatLine(parts, plain, 12), "✓ read  src…");
	assert.equal(formatLine(parts, plain, 1), "…");
});

test("caps the error output at three lines", () => {
	assert.deepEqual(errorLines(result("a\nb\n\nc\nd\ne")), ["a", "b", "c"]);
	assert.deepEqual(errorLines(result("a")), ["a"]);
	assert.deepEqual(errorLines(result("")), []);
	assert.deepEqual(errorLines(undefined), []);
});

test("collapsed rows draw one line and never more", () => {
	const renderers = compactRenderers("read", undefined);
	assert.equal(renderers.renderShell, "self");

	const running = renderers.renderCall({ path: "a.ts" }, plain, context({}));
	assert.deepEqual(running.render(80), [" … read  a.ts"]);

	const settled = renderers.renderCall({ path: "a.ts" }, plain, context({ isPartial: false }));
	assert.deepEqual(settled.render(80), []);

	const done = renderers.renderResult(
		result("l1\nl2\nl3"),
		{ expanded: false, isPartial: false },
		plain,
		context({ isPartial: false, durationMs: 12 }),
	);
	assert.deepEqual(done.render(80), [" ✓ read  a.ts · 3 lines · 12ms"]);

	const streaming = renderers.renderResult(
		result("l1"),
		{ expanded: false, isPartial: true },
		plain,
		context({}),
	);
	assert.deepEqual(streaming.render(80), []);
});

test("collapsed errors keep the line and three lines of output", () => {
	const renderers = compactRenderers("bash", undefined);
	const failed = renderers.renderResult(
		result("one\ntwo\nthree\nfour"),
		{ expanded: false, isPartial: false },
		plain,
		context({ args: { command: "make" }, isPartial: false, isError: true, durationMs: 5 }),
	);
	assert.deepEqual(failed.render(80), [
		" ✗ bash  make · exit 0 · 5ms",
		" one",
		" two",
		" three",
	]);
});

test("expanded rows hand both slots to the next renderer", () => {
	const inner = {
		renderShell: "self",
		renderCall: () => component("inner call"),
		renderResult: () => component("inner result"),
	};
	const renderers = compactRenderers("read", inner);

	assert.deepEqual(
		renderers.renderCall({ path: "a.ts" }, plain, context({ expanded: true })).render(80),
		["inner call"],
	);
	assert.deepEqual(
		renderers
			.renderResult(result("x"), { expanded: true, isPartial: false }, plain, context({ expanded: true }))
			.render(80),
		["inner result"],
	);
});

test("expanded rows fall back to plain text when nothing renders the slot", () => {
	const renderers = compactRenderers("mcp__srv__do", undefined);
	const call = renderers.renderCall({ query: "q" }, plain, context({ args: { query: "q" }, expanded: true }));
	const lines = call.render(80);
	assert.equal(lines[0], " mcp__srv__do");
	assert.ok(lines.join("\n").includes('"query": "q"'));

	const shown = renderers.renderResult(
		result("first\nsecond"),
		{ expanded: true, isPartial: false },
		plain,
		context({ expanded: true }),
	);
	assert.deepEqual(shown.render(80), [" first", " second"]);
});
