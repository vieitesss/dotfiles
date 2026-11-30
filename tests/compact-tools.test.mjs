// Test for pi/agent/extensions/compact-tools.ts. Run: node --test tests/compact-tools.test.mjs
//
// Covers the argument a collapsed row names, the summary it adds, the padded band
// it draws, the error lines under it, and how the row hands the two slots back to
// the next renderer once it is expanded. The last half drives pi's own
// ToolExecutionComponent, so a row is judged the way pi draws it; those tests skip
// when no pi install is present on this machine.

import assert from "node:assert/strict";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { registerHooks } from "node:module";
import { homedir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { pathToFileURL } from "node:url";

/**
 * The `@earendil-works` package directory of the pi release on this machine: the
 * current release when it names one, else the newest release present.
 */
function piPackages() {
	const install = join(homedir(), ".pi", "agent", "install");
	const releases = join(install, "releases");
	const versions = [];
	try {
		versions.push(readFileSync(join(install, "current-version"), "utf8").trim());
	} catch {}
	try {
		versions.push(...readdirSync(releases).sort((a, b) => a.localeCompare(b, undefined, { numeric: true })).reverse());
	} catch {}
	for (const version of versions) {
		const packages = join(releases, version, "node_modules", "@earendil-works");
		if (existsSync(join(packages, "pi-coding-agent", "package.json"))) return packages;
	}
	return undefined;
}

const pi = piPackages();

/**
 * The extension imports `visibleWidth` from pi-tui by name, the way pi hands it to
 * every extension. Outside pi, node needs the same alias; with no pi install there
 * is nothing to point it at, and since the painting tests skip, a stub that counts
 * code points keeps the pure tests loadable.
 */
registerHooks({
	resolve(specifier, context, next) {
		if (specifier !== "@earendil-works/pi-tui") return next(specifier, context);
		const installed = join(pi ?? "", "pi-tui", "dist", "index.js");
		const url = pi
			? pathToFileURL(installed).href
			: "data:text/javascript,export const visibleWidth=(text)=>[...text].length;";
		return { url, shortCircuit: true };
	},
});

const { compactRenderers, errorLines, formatLine, keyArg, summarize } = await import(
	"../pi/agent/extensions/compact-tools.ts"
);

const skip = pi
	? false
	: "no pi install found under ~/.pi/agent/install; skipping the tests that drive pi's ToolExecutionComponent";
// `theme.bold` is chalk, which reads the terminal once, when pi's theme module
// loads: piped into `node --test` it would report no color and drop every bold
// escape. Ask for the escapes a terminal gets, so the bold tests can read them,
// and ask before anything else pulls chalk in.
process.env.FORCE_COLOR = "3";
const { ToolExecutionComponent } = pi
	? await import(`${pi}/pi-coding-agent/dist/modes/interactive/components/tool-execution.js`)
	: {};
const { createAllToolRenderers } = pi
	? await import(`${pi}/pi-coding-agent/dist/core/tools/renderers/index.js`)
	: {};
const { initTheme, loadThemeFromPath, theme } = pi
	? await import(`${pi}/pi-coding-agent/dist/modes/interactive/theme/theme.js`)
	: {};
const { stripTerminalSequences, visibleWidth } = pi ? await import(`${pi}/pi-tui/dist/index.js`) : {};
const { loadExtensions } = pi ? await import(`${pi}/pi-coding-agent/dist/core/extensions/index.js`) : {};
if (pi) initTheme("dark", false);

/** The theme pi hands a renderer after `initTheme` picked `name`. */
function themeFor(name) {
	initTheme(name, false);
	return theme;
}

/** A theme that keeps the text and drops the color. */
const plain = { fg: (_color, text) => text, bg: (_color, text) => text, bold: (text) => text };

/** A tool result whose text blocks hold `text`. */
const result = (text) => ({ content: [{ type: "text", text }] });

/** A component with the lines the test asserts on. */
const component = (...lines) => ({ render: () => lines, invalidate: () => {} });

/** One tool call as pi runs it, drawn by `renderers`. */
function toolRow(tool, args, renderers) {
	return new ToolExecutionComponent(tool, "call-1", args, {}, renderers, { requestRender() {} }, process.cwd());
}

/** A settled result whose text block holds `text`. */
function settled(text, isError = false) {
	return { content: [{ type: "text", text }], isError, durationMs: 12 };
}

/** The lines a row draws, with color removed. */
function drawnLines(row, width = 80) {
	return row.render(width).map((line) => stripTerminalSequences(line).trimEnd());
}

/** The row's own line: the first line of its band that carries text. */
function rowLine(row, width = 80) {
	return drawnLines(row, width).find((line) => line !== "");
}

/**
 * How many visible columns of `line` are drawn outside any background. A component
 * that closes the background early — a nested box ending in `\e[49m`, say — leaves
 * holes `startsWith` cannot see. Extended colors carry parameters that look like
 * codes, so a `48;…` sequence is walked past as one.
 */
function unpaintedColumns(line) {
	let outside = 0;
	let painted = false;
	const tokens = /\x1b\[([0-9;]*)m|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|([^\x1b])/g;
	for (let match = tokens.exec(line); match; match = tokens.exec(line)) {
		if (match[2] !== undefined) {
			if (!painted) outside += visibleWidth(match[2]);
			continue;
		}
		if (match[1] === undefined) continue;
		const params = match[1].split(";").map(Number);
		for (let i = 0; i < params.length; i++) {
			const param = params[i];
			if (param === 0 || param === 49) painted = false;
			else if (param === 48) {
				painted = true;
				const kind = params[i + 1];
				i += kind === 5 ? 2 : kind === 2 ? 4 : 0;
			}
		}
	}
	return outside;
}

/** The render context pi passes to a slot renderer. */
const context = (over) => ({
	args: { path: "a.ts" },
	cwd: "/repo",
	expanded: false,
	isPartial: true,
	isError: false,
	durationMs: undefined,
	outputPad: 1,
	state: {},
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
	assert.equal(keyArg("task", { prompt: "\n  \nfirst\nsecond" }), "first");
});

test("strips escape sequences and control characters from an argument", () => {
	assert.equal(keyArg("bash", { command: "\u001b[31mred\u001b[0m" }), "red");
	assert.equal(keyArg("bash", { command: "hello\rworld\u0007" }), "hello world");
});

test("sums up a result only when it is cheap to count", () => {
	assert.equal(summarize("read", {}, result("l1\nl2\nl3")), "3 lines");
	assert.equal(summarize("grep", {}, result("No matches found")), "0 matches");
	assert.equal(summarize("grep", {}, result("a:1\nb:2")), "2 matches");
	assert.equal(summarize("find", {}, result("No files found matching pattern")), "0 matches");
	assert.equal(summarize("read", {}, undefined), undefined);
	assert.equal(summarize("mcp__srv__do", {}, result("whatever")), undefined);
});

test("sums up an exit code only from what pi reported itself", () => {
	assert.equal(summarize("bash", {}, result("Command exited with code 2"), true), "exit 2");
	assert.equal(summarize("bash", {}, result("ok"), false), "exit 0");
	assert.equal(summarize("bash", {}, result("child exited with code 1"), false), "exit 0");
	assert.equal(summarize("bash", {}, result("child exited with code 1\n\nCommand exited with code 2"), true), "exit 2");
	assert.equal(summarize("bash", {}, result("Command aborted"), true), undefined);
	assert.equal(summarize("bash", {}, result("Command timed out after 5 seconds"), true), undefined);
});

test("keeps no count for a failed call, whose text is the error", () => {
	assert.equal(summarize("read", {}, result("File not found"), true), undefined);
	assert.equal(summarize("grep", {}, result("ripgrep exited with code 2"), true), undefined);
	assert.equal(summarize("find", {}, result("fd failed"), true), undefined);
});

test("sums up an edit as lines added and removed", () => {
	const args = { path: "a.ts", edits: [{ oldText: "a\nb", newText: "a\nb\nc" }] };
	assert.equal(summarize("edit", args, result("ok")), "+3 −2");
	assert.equal(summarize("write", { path: "a.ts", content: "a\nb" }, result("ok")), "+2");
});

test("treats an argument of the wrong type as absent", () => {
	assert.equal(summarize("edit", { edits: {} }, result("ok")), "+0 −0");
	assert.equal(summarize("edit", { edits: [{ oldText: 5, newText: null }] }, result("ok")), "+0 −0");
	assert.equal(summarize("edit", { edits: "nope" }, result("ok")), "+0 −0");
	assert.equal(summarize("write", { content: 123 }, result("ok")), "+0");
});

test("draws the collapsed row as one line", () => {
	assert.equal(
		formatLine(
			[
				{ color: "success", text: "✓" },
				{ color: "toolTitle", text: " read" },
				{ color: "dim", text: "  src/a.ts" },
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
	assert.equal(formatLine(parts, plain, 0), "");
});

test("caps the error output at three lines", () => {
	assert.deepEqual(errorLines(result("a\nb\n\nc\nd\ne")), ["a", "b", "c"]);
	assert.deepEqual(errorLines(result("a")), ["a"]);
	assert.deepEqual(errorLines(result("")), []);
	assert.deepEqual(errorLines(undefined), []);
	assert.deepEqual(errorLines(result("\u001b[1ma\u001b[0m\nline\r")), ["a", "line"]);
});

/** The lines a component draws, with the row's right padding removed. */
function trimmed(component, width = 80) {
	return component.render(width).map((line) => line.trimEnd());
}

test("collapsed rows draw one band and never more", () => {
	const renderers = compactRenderers("read", undefined);
	assert.equal(renderers.renderShell, "self");

	const running = renderers.renderCall({ path: "a.ts" }, plain, context({}));
	assert.deepEqual(trimmed(running), ["", " … read  a.ts", ""], "a blank band line above and below the row");
	assert.deepEqual(running.render(0), [], "width 0 draws no lines");

	const settled = renderers.renderCall({ path: "a.ts" }, plain, context({ isPartial: false }));
	assert.deepEqual(settled.render(80), []);

	const done = renderers.renderResult(
		result("l1\nl2\nl3"),
		{ expanded: false, isPartial: false },
		plain,
		context({ isPartial: false, durationMs: 12 }),
	);
	assert.deepEqual(trimmed(done), ["", " ✓ read  a.ts · 3 lines · 12ms", ""]);

	const streaming = renderers.renderResult(
		result("l1"),
		{ expanded: false, isPartial: true },
		plain,
		context({}),
	);
	assert.deepEqual(streaming.render(80), []);
});

test("collapsed errors keep the row and three lines of output in one band", () => {
	const renderers = compactRenderers("bash", undefined);
	const failed = renderers.renderResult(
		result("one\ntwo\nthree\nfour"),
		{ expanded: false, isPartial: false },
		plain,
		context({ args: { command: "make" }, isPartial: false, isError: true, durationMs: 5 }),
	);
	assert.deepEqual(trimmed(failed), [
		"",
		" ✗ bash  make · 5ms",
		" one",
		" two",
		" three",
		"",
	]);
});

test("expanded rows hand both slots to the next renderer", () => {
	const inner = {
		renderShell: "self",
		renderCall: () => component("inner call"),
		renderResult: () => component("inner result"),
	};
	const renderers = compactRenderers("read", inner);
	// One row, both slots: pi runs the call renderer, then the result renderer, then
	// draws what the two components hand back.
	const ctx = context({ expanded: true, state: {} });
	const call = renderers.renderCall({ path: "a.ts" }, plain, ctx);
	const settled = renderers.renderResult(result("x"), { expanded: true, isPartial: false }, plain, ctx);

	assert.deepEqual(trimmed(call), ["", " inner call"], "the call part opens the block");
	assert.deepEqual(trimmed(settled), [" inner result", ""], "the result part closes it");
});

test("expanded rows fall back to plain text when nothing renders the slot", () => {
	const renderers = compactRenderers("mcp__srv__do", undefined);
	const call = renderers.renderCall({ query: "q" }, plain, context({ args: { query: "q" }, expanded: true }));
	const lines = trimmed(call);
	assert.equal(lines[1], " mcp__srv__do");
	assert.ok(lines.join("\n").includes('"query": "q"'));

	const fallback = renderers.renderResult(
		result("first\nsecond"),
		{ expanded: true, isPartial: false },
		plain,
		context({ expanded: true }),
	);
	assert.deepEqual(trimmed(fallback), [" first", " second", ""]);
});

test("expanding hands the next renderer its own component, never this row's", () => {
	const seen = [];
	const inner = {
		renderShell: "self",
		renderCall: (_args, _theme, ctx) => {
			seen.push(ctx.lastComponent);
			return component("inner call");
		},
		renderResult: (_result, _options, _theme, ctx) => {
			seen.push(ctx.lastComponent);
			return component("inner result");
		},
	};
	const renderers = compactRenderers("read", inner);

	// pi hands back what this row drew last as `lastComponent` on the next frame.
	const collapsedCall = renderers.renderCall({ path: "a.ts" }, plain, context({ isPartial: false }));
	const collapsedResult = renderers.renderResult(
		result("x"),
		{ expanded: false, isPartial: false },
		plain,
		context({ isPartial: false }),
	);
	const expandedCall = renderers.renderCall(
		{ path: "a.ts" },
		plain,
		context({ expanded: true, isPartial: false, lastComponent: collapsedCall }),
	);
	const expandedResult = renderers.renderResult(
		result("x"),
		{ expanded: true, isPartial: false },
		plain,
		context({ expanded: true, isPartial: false, lastComponent: collapsedResult }),
	);

	assert.deepEqual(collapsedCall.render(80), []);
	assert.deepEqual(trimmed(expandedCall), ["", " inner call", ""]);
	assert.deepEqual(trimmed(expandedResult), [" inner result", ""]);
	assert.deepEqual(seen, [undefined, undefined]);
});

test("an expanded row hands the tool its own renderers back", { skip }, () => {
	const renderers = createAllToolRenderers();
	const calls = [
		["bash", { command: "echo hello" }, "hello"],
		["read", { path: "a.txt" }, "file body"],
		["edit", { path: "a.txt", edits: [{ oldText: "a", newText: "b" }] }, "ok"],
	];
	/** The lines a block carries, without the shell and the padding around it. */
	const text = (drawn) => drawn.map((line) => line.trim()).filter((line) => line !== "");
	for (const [tool, args, result] of calls) {
		const next = renderers[tool];
		const row = toolRow(tool, args, compactRenderers(tool, next));
		row.updateResult(settled(result), false);
		row.render(80);
		row.handleMouse({ type: "click", button: "left", x: 2, y: 1, width: 80, height: 1 });
		const expanded = drawnLines(row);

		// pi's own shell around the same renderers: the same block, pads and all.
		const reference = toolRow(tool, args, next);
		reference.updateResult(settled(result), false);
		reference.setExpanded(true);

		if (tool === "edit") {
			// edit draws its own frame, so pi's shell nests it and this row hands the frame
			// through: the same lines, drawn once.
			assert.deepEqual(text(expanded), text(drawnLines(reference)), `${tool} expands into pi's own lines`);
			continue;
		}
		assert.deepEqual(expanded, drawnLines(reference), `${tool} expands into pi's own frame`);
		assert.ok(expanded.length > 2, `${tool} really expanded`);
	}
});

test("a failed command reports only the exit code pi appended", { skip }, () => {
	const line = (text, isError) => {
		const row = toolRow("bash", { command: "make" }, compactRenderers("bash", undefined));
		row.updateResult(settled(text, isError), false);
		return rowLine(row);
	};
	assert.equal(line("Command aborted", true).includes("exit"), false);
	assert.equal(line("Command timed out after 5 seconds", true).includes("exit"), false);
	assert.ok(line("child exited with code 1", false).includes("· exit 0 ·"));
	assert.ok(line("child exited with code 1\n\nCommand exited with code 2", true).includes("· exit 2 ·"));
});

test("a search that found nothing counts zero matches", { skip }, () => {
	const row = toolRow("find", { pattern: "*.zzz" }, compactRenderers("find", undefined));
	row.updateResult(settled("No files found matching pattern"), false);
	assert.ok(rowLine(row).includes("· 0 matches ·"));
});

test("arguments of the wrong type still draw one compact line", { skip }, () => {
	const calls = [
		["edit", { path: "a.ts", edits: {} }],
		["edit", { path: "a.ts", edits: [{ oldText: 5, newText: null }] }],
		["write", { path: "a.ts", content: 123 }],
	];
	for (const [tool, args] of calls) {
		const row = toolRow(tool, args, compactRenderers(tool, undefined));
		row.updateResult(settled("l1\nl2\nl3\nl4\nl5"), false);
		const lines = drawnLines(row);
		assert.equal(lines.length, 4, `${tool} stays one band under pi's separator`);
		assert.deepEqual([lines[0], lines[1], lines[3]], ["", "", ""], `${tool} pads the row with blank lines`);
		assert.ok(lines[2].includes(` ${tool}`));
	}
});

test("escape sequences and carriage returns never reach a row", { skip }, () => {
	const colored = toolRow("bash", { command: "test" }, compactRenderers("bash", undefined));
	colored.updateResult(settled("1234567890\u001b[38;2;255;0;0mRED\u001b[0m", true), false);
	const error = colored.render(15)[3];
	assert.equal(error.includes("\u001b[38;2;255"), false, "no fragment of the source sequence is drawn");
	assert.equal(stripTerminalSequences(error).trimEnd(), " 1234567890RED");

	const cr = toolRow("bash", { command: "hello\rworld" }, compactRenderers("bash", undefined));
	cr.updateResult(settled("ok"), false);
	const line = cr.render(80)[2];
	assert.equal(line.includes("\r"), false, "no carriage return is drawn");
	assert.ok(stripTerminalSequences(line).trimEnd().includes("hello world"));
});

/** Where `text` sits in `line` between the two escapes `open` and `close`. */
function between(line, open, close) {
	const start = line.indexOf(open);
	const end = line.indexOf(close, start + open.length);
	assert.ok(start >= 0 && end > start, `the line carries ${JSON.stringify(open)} … ${JSON.stringify(close)}`);
	return { before: line.slice(0, start), inside: line.slice(start + open.length, end), after: line.slice(end + close.length) };
}

test("draws everything after the tool name in the border-muted color", { skip }, () => {
	const themePath = (name) =>
		join(pi, "pi-coding-agent", "dist", "modes", "interactive", "theme", name);
	const themes = [
		["dark", themeFor("dark")],
		["light", themeFor("light")],
		["256color", loadThemeFromPath(themePath("dark.json"), "256color")],
	];

	for (const [name, themed] of themes) {
		const args = { path: "src/a.ts" };
		const row = compactRenderers("read", undefined).renderResult(
			result("l1\nl2\nl3"),
			{ expanded: false, isPartial: false },
			themed,
			context({ args, isPartial: false, durationMs: 12 }),
		);
		const line = row.render(80)[1];

		for (const text of ["  src/a.ts", " · 3 lines", " · 12ms"]) {
			assert.ok(
				line.includes(themed.fg("borderMuted", text)),
				`${name} draws ${JSON.stringify(text)} in the border-muted color`,
			);
		}
		assert.ok(
			!line.includes(themed.fg("toolOutput", "  src/a.ts")),
			`${name} takes the argument off the tool-output color`,
		);
		assert.ok(
			line.includes(themed.fg("toolTitle", themed.bold(" read"))),
			`${name} keeps the name in the tool-title color, bold`,
		);
	}
});

test("bolds the tool name and nothing else", { skip }, () => {
	const boldOpen = "\u001b[1m";
	const boldClose = "\u001b[22m";
	const themePath = (name) =>
		join(pi, "pi-coding-agent", "dist", "modes", "interactive", "theme", name);
	const themes = [
		["dark", themeFor("dark")],
		["light", themeFor("light")],
		["256color", loadThemeFromPath(themePath("dark.json"), "256color")],
	];

	for (const [name, themed] of themes) {
		const args = { path: "src/a.ts" };
		const renderers = compactRenderers("read", undefined);
		const row = renderers.renderResult(
			result("l1\nl2\nl3"),
			{ expanded: false, isPartial: false },
			themed,
			context({ args, isPartial: false, durationMs: 12 }),
		);
		const line = row.render(40)[1];

		// The whole row still reads as one line of text: bold adds no glyph.
		assert.equal(
			stripTerminalSequences(line).trim(),
			"✓ read  src/a.ts · 3 lines · 12ms",
			`${name} keeps the row's text`,
		);
		// Only the tool name sits between the bold escapes.
		const bold = between(line, boldOpen, boldClose);
		assert.equal(stripTerminalSequences(bold.inside).trim(), "read", `${name} bolds the tool name alone`);
		assert.ok(!stripTerminalSequences(bold.before).includes("read"), `${name} leaves the mark unbolded`);
		for (const rest of ["src/a.ts", "· 3 lines", "· 12ms"]) {
			assert.ok(stripTerminalSequences(bold.after).includes(rest), `${name} leaves ${rest} unbolded`);
		}
		assert.equal(line.split(boldOpen).length - 1, 1, `${name} opens bold once`);

		// Bold adds no column: the row still stops inside the width.
		for (const width of [40, 20, 5, 1]) {
			for (const drawn of row.render(width)) {
				assert.ok(visibleWidth(drawn) <= width, `${name} draws no wider than ${width} columns`);
			}
		}

		// A running row carries the same bold name, and error lines carry none.
		const running = renderers.renderCall(args, themed, context({ args })).render(40)[1];
		assert.equal(stripTerminalSequences(between(running, boldOpen, boldClose).inside).trim(), "read", `${name} bolds a running row`);
		const failed = renderers
			.renderResult(
				result("one\ntwo"),
				{ expanded: false, isPartial: false },
				themed,
				context({ args, isPartial: false, isError: true }),
			)
			.render(40);
		assert.ok(failed.length > 1, `${name} shows the error lines under the row`);
		assert.equal(failed.length, 5, `${name} keeps one blank line around the row and its two error lines`);
		for (const drawn of failed.slice(2)) {
			assert.equal(drawn.split(boldOpen).length - 1, 0, `${name} leaves error lines unbolded`);
		}
	}
});

test("keeps a clipped tool name bold", { skip }, () => {
	const boldOpen = "\u001b[1m";
	const boldClose = "\u001b[22m";
	const renderers = compactRenderers("bash_longish_name", undefined);
	const row = renderers.renderResult(
		result("ok"),
		{ expanded: false, isPartial: false },
		themeFor("dark"),
		context({ args: {}, isPartial: false, durationMs: 5 }),
	);
	const line = row.render(12)[1];
	const plain = stripTerminalSequences(line);

	assert.ok(plain.includes("…"), "the name is clipped");
	const bold = between(line, boldOpen, boldClose);
	const clipped = stripTerminalSequences(bold.inside).trim();
	assert.ok(clipped.length > 0, "the clipped name keeps a bold run");
	assert.ok("bash_longish_name".startsWith(clipped), `what bold holds (${clipped}) is the name's prefix`);
	assert.ok(!plain.includes("bash_longish_name"), "and the name is cut short");
});

test("paints every collapsed line edge to edge in its status background", { skip }, () => {
	const themePath = (name) =>
		join(pi, "pi-coding-agent", "dist", "modes", "interactive", "theme", name);
	const themes = [
		["dark", themeFor("dark")],
		["light", themeFor("light")],
		["256color", loadThemeFromPath(themePath("dark.json"), "256color")],
	];
	const open = { pending: "toolPendingBg", success: "toolSuccessBg", error: "toolErrorBg" };
	// A path and an edit summary holding what the terminal draws narrower than this
	// extension's own measurer counts: `−`, `’`, `→`, a combining mark and an emoji.
	const args = { path: "src/a−b’c→d e\u0301 🚀.ts", edits: [{ oldText: "a\nb", newText: "a\nb\nc" }] };

	for (const [name, themed] of themes) {
		const renderers = compactRenderers("edit", undefined);
		const rows = {
			pending: renderers.renderCall(args, themed, context({ args })),
			success: renderers.renderResult(
				result("ok"),
				{ expanded: false, isPartial: false },
				themed,
				context({ args, isPartial: false, durationMs: 12 }),
			),
			error: renderers.renderResult(
				result("one\ntwo"),
				{ expanded: false, isPartial: false },
				themed,
				context({ args, isPartial: false, isError: true, durationMs: 12 }),
			),
		};

		for (const status of ["pending", "success", "error"]) {
			for (const width of [80, 40, 20, 5, 1]) {
				const lines = rows[status].render(width);
				const expected = status === "error" ? 5 : 3;
				assert.equal(lines.length, expected, `${name} ${status} draws ${expected} lines at ${width}`);
				assert.equal(stripTerminalSequences(lines[0]).trim(), "", `${name} ${status} opens with a blank line`);
				assert.equal(
					stripTerminalSequences(lines[lines.length - 1]).trim(),
					"",
					`${name} ${status} closes with a blank line`,
				);
				for (const line of lines) {
					const text = stripTerminalSequences(line);
					assert.equal(visibleWidth(line), width, `${name} ${status} at ${width}: ${JSON.stringify(text)} is ${width} columns`);
					assert.ok(
						line.startsWith(themed.getBgAnsi(open[status])),
						`${name} ${status} opens in ${open[status]}`,
					);
					// One close, at the end: the foreground and bold resets inside do not close it.
					assert.equal(
						line.lastIndexOf("\u001b[49m"),
						line.length - 5,
						`${name} ${status} closes the background once, at the end`,
					);
				}
			}
		}
	}
});

test("a collapsed row is a blank line, the row, and a blank line, in every state", { skip }, () => {
	const themed = themeFor("dark");
	const width = 40;
	const cases = [
		["running", "toolPendingBg", () => {}, 3],
		["success", "toolSuccessBg", (row) => row.updateResult(settled("l1\nl2"), false), 3],
		["error", "toolErrorBg", (row) => row.updateResult(settled("one\ntwo\nthree", true), false), 6],
	];

	for (const [status, token, arrive, expected] of cases) {
		const row = toolRow("read", { path: "a.ts" }, compactRenderers("read", undefined));
		arrive(row);
		const lines = row.render(width);

		assert.equal(lines.length, expected + 1, `${status} draws pi's separator plus ${expected} band lines`);
		const band = lines.slice(1);
		for (const line of band) {
			assert.equal(visibleWidth(line), width, `${status} fills its ${width} columns`);
			assert.ok(line.startsWith(themed.getBgAnsi(token)), `${status} paints the line in ${token}`);
		}
		const text = band.map((line) => stripTerminalSequences(line).trim());
		assert.equal(text[0], "", `${status} pads above the row`);
		assert.equal(text[text.length - 1], "", `${status} pads below the row`);
		assert.ok(band[1].includes(" read"), `${status} draws the row under the blank line`);
		assert.deepEqual(
			text.slice(2, -1),
			status === "error" ? ["one", "two", "three"] : [],
			`${status} keeps only the error lines between the row and the lower pad`,
		);
	}

	// Width 0 draws nothing at all, not even the padding.
	const narrow = toolRow("read", { path: "a.ts" }, compactRenderers("read", undefined));
	assert.deepEqual(narrow.render(0), []);
});

test("a row that finishes swaps its pending band for the success band", { skip }, () => {
	const themed = themeFor("dark");
	const width = 40;
	const row = toolRow("read", { path: "a.ts" }, compactRenderers("read", undefined));

	for (const line of row.render(width).slice(1)) {
		assert.ok(line.startsWith(themed.getBgAnsi("toolPendingBg")), "the running row is a pending band");
	}

	row.updateResult(settled("l1\nl2"), false);
	const done = row.render(width);
	const text = done.map((line) => stripTerminalSequences(line));

	assert.equal(done.length, 4, "still one band: no second row and no second pad");
	assert.equal(text[0], "", "pi's own separator stays as it was");
	assert.equal(text[1], " ".repeat(width));
	assert.ok(text[2].includes(" read"), "the row is drawn once, in the result slot");
	assert.equal(text[3], " ".repeat(width));
	for (const line of done.slice(1)) {
		assert.ok(line.startsWith(themed.getBgAnsi("toolSuccessBg")), "the band turns success");
		assert.equal(line.includes(themed.getBgAnsi("toolPendingBg")), false, "no pending line is left behind");
	}
});

test("an expanded row keeps the status background its state paints", { skip }, () => {
	const themed = themeFor("dark");
	const builtin = createAllToolRenderers();
	// edit draws a frame of its own; "an expanded edit row is one frame" covers it.
	const calls = [
		["bash", { command: "echo hello" }, "hello"],
		["read", { path: "a.txt" }, "file body"],
		["write", { path: "w.txt", content: "one\ntwo" }, "ok"],
		["mcp__srv__do", { query: "q" }, "first\nsecond"],
	];
	const states = [
		["running", "toolPendingBg", () => {}],
		["success", "toolSuccessBg", (row, text) => row.updateResult(settled(text), false)],
		["error", "toolErrorBg", (row, text) => row.updateResult(settled(text, true), false)],
	];

	for (const [tool, args, text] of calls) {
		for (const [status, token, arrive] of states) {
			const row = toolRow(tool, args, compactRenderers(tool, builtin[tool]));
			arrive(row, text);
			row.setExpanded(true);
			const paint = themed.getBgAnsi(token);

			for (const width of [80, 40]) {
				// pi draws its own separator line above whatever the shell renders.
				const lines = row.render(width).slice(1);
				const drawn = lines.map((line) => stripTerminalSequences(line));
				assert.ok(lines.length > 2, `${tool} ${status} expanded at ${width}`);
				assert.equal(drawn[0].trim(), "", `${tool} ${status} pads above the block`);
				assert.equal(drawn[drawn.length - 1].trim(), "", `${tool} ${status} pads below the block`);
				for (const line of lines) {
					assert.equal(visibleWidth(line), width, `${tool} ${status} at ${width} fills every column`);
					assert.ok(line.startsWith(paint), `${tool} ${status} at ${width} paints ${token}`);
					assert.equal(unpaintedColumns(line), 0, `${tool} ${status} at ${width} leaves no column unpainted`);
				}
			}
		}
	}
});

test("an expanded edit row is one frame, edge to edge", { skip }, () => {
	const builtin = createAllToolRenderers();
	const args = { path: "a.txt", edits: [{ oldText: "alpha", newText: "ALPHA" }] };
	const outputPad = 1;
	const width = 40;

	/** A row pi draws with this extension's renderers around the builtin edit ones. */
	const editRow = (callArgs = args) => toolRow("edit", callArgs, compactRenderers("edit", builtin.edit));

	// pi draws its own separator line above whatever the shell renders.
	const block = (row) => row.render(width).slice(1);

	/** Every fact a single-frame block has: one edge above, one below, no holes. */
	const assertOneFrame = (lines, label) => {
		const drawn = lines.map((line) => stripTerminalSequences(line));
		assert.ok(drawn.length > 2, `${label} really expanded`);
		assert.equal(drawn[0].trim(), "", `${label} has one blank line above`);
		assert.equal(drawn[drawn.length - 1].trim(), "", `${label} has one blank line below`);
		assert.notEqual(drawn[1].trim(), "", `${label} does not pad twice above`);
		assert.notEqual(drawn[drawn.length - 2].trim(), "", `${label} does not pad twice below`);
		const title = drawn.find((line) => line.trimStart().startsWith("edit"));
		assert.ok(title, `${label} names the tool`);
		assert.equal(
			title.length - title.trimStart().length,
			outputPad,
			`${label} indents the call by outputPad, not twice`,
		);
		for (const [index, line] of lines.entries()) {
			assert.equal(visibleWidth(line), width, `${label} line ${index} fills its ${width} columns`);
			assert.equal(unpaintedColumns(line), 0, `${label} line ${index} is painted edge to edge`);
		}
	};

	const streaming = editRow({});
	streaming.setExpanded(true);
	assertOneFrame(block(streaming), "streaming");

	const row = editRow();
	row.setArgsComplete();
	row.setExpanded(true);
	assertOneFrame(block(row), "running");

	row.updateResult(settled("ok"), false);
	const settledBlock = block(row);
	assertOneFrame(settledBlock, "success");

	const failed = editRow();
	failed.setArgsComplete();
	failed.updateResult(settled("boom", true), false);
	failed.setExpanded(true);
	assertOneFrame(block(failed), "error");

	const click = () => row.handleMouse({ type: "click", button: "left", x: 2, y: 1, width: 40, height: 1 });
	click();
	assert.ok(
		drawnLines(row, width).some((line) => line.includes(" ✓ edit")),
		"a click collapses the block back to its band",
	);
	click();
	const again = block(row);
	assertOneFrame(again, "expanded again");
	assert.deepEqual(again, settledBlock, "expanding again draws the same block");
});

test("an expanded row repaints when the result arrives, and expands again", { skip }, () => {
	const themed = themeFor("dark");
	const width = 40;
	const row = toolRow("read", { path: "a.txt" }, compactRenderers("read", createAllToolRenderers().read));
	row.setExpanded(true);

	for (const line of row.render(width).slice(1)) {
		assert.ok(line.startsWith(themed.getBgAnsi("toolPendingBg")), "a running expanded row is pending");
	}

	row.updateResult(settled("l1\nl2"), false);
	const done = row.render(width);
	for (const line of done.slice(1)) {
		assert.ok(line.startsWith(themed.getBgAnsi("toolSuccessBg")), "the block turns success");
		assert.equal(line.includes(themed.getBgAnsi("toolPendingBg")), false, "no pending line is left behind");
		assert.equal(unpaintedColumns(line), 0, "no column is left unpainted");
	}

	const click = () => row.handleMouse({ type: "click", button: "left", x: 2, y: 1, width, height: done.length });
	click();
	assert.deepEqual(drawnLines(row, width), ["", "", " ✓ read  a.txt · 2 lines · 12ms", ""], "a click collapses it");
	click();
	assert.deepEqual(row.render(width), done, "a second click expands the same block again");
});

test("loads through pi's own extension loader", { skip }, async () => {
	const extension = new URL("../pi/agent/extensions/compact-tools.ts", import.meta.url).pathname;
	const cwd = new URL("..", import.meta.url).pathname;
	const loaded = await loadExtensions([extension], cwd);

	assert.deepEqual(loaded.errors, []);
	assert.equal(loaded.extensions.length, 1);
});
