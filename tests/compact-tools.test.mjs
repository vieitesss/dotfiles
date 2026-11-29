// Test for pi/agent/extensions/compact-tools.ts. Run: node --test tests/compact-tools.test.mjs
//
// Covers the argument a collapsed row names, the summary it adds, the one line it
// draws, the error lines under it, and how the row hands the two slots back to the
// next renderer once it is expanded. The last half drives pi's own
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

const { compactRenderers, errorLines, formatLine, keyArg, summarize, toolBackground } = await import(
	"../pi/agent/extensions/compact-tools.ts"
);

const skip = pi
	? false
	: "no pi install found under ~/.pi/agent/install; skipping the tests that drive pi's ToolExecutionComponent";
// `theme.bold` is chalk, which reads the terminal once, when pi's theme module
// loads: piped into `node --test` it would report no color and drop every bold
// escape. Ask for the escapes a terminal gets, so the bold tests can read them.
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
const { backgroundAnsi, stripTerminalSequences, visibleWidth } = pi
	? await import(`${pi}/pi-tui/dist/index.js`)
	: {};
if (pi) initTheme("dark", false);

/** The theme pi hands a renderer after `initTheme` picked `name`. */
function themeFor(name) {
	initTheme(name, false);
	return theme;
}

/**
 * A theme that keeps the text and drops the color. It resolves the row color the
 * renderers ask for, so a row is still padded to the width, and it paints nothing,
 * so the line reads as plain text.
 */
const plain = {
	fg: (_color, text) => text,
	bold: (text) => text,
	style: (text) => text,
	colors: { toolPendingBg: { kind: "rgb", r: 48, g: 48, b: 56 } },
};

/** The lines a row draws, with the padding after its text removed. */
const unpadded = (lines) => lines.map((line) => line.replace(/ +$/, ""));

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

/**
 * The distance between two row backgrounds in OKLab, the space their tints live in:
 * lightness first, then chroma and hue as a pair in the a/b plane.
 */
function deltaE(first, second) {
	const axes = (color) => {
		const radians = ((color.h ?? 0) * Math.PI) / 180;
		const chroma = color.c ?? 0;
		return [color.l ?? 0, chroma * Math.cos(radians), chroma * Math.sin(radians)];
	};
	const [l1, a1, b1] = axes(first);
	const [l2, a2, b2] = axes(second);
	return Math.hypot(l1 - l2, a1 - a2, b1 - b2);
}

/** The lines a row draws, with color removed. */
function drawnLines(row, width = 80) {
	return row.render(width).map((line) => stripTerminalSequences(line).trimEnd());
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
	assert.equal(formatLine(parts, plain, 0), "");
});

test("caps the error output at three lines", () => {
	assert.deepEqual(errorLines(result("a\nb\n\nc\nd\ne")), ["a", "b", "c"]);
	assert.deepEqual(errorLines(result("a")), ["a"]);
	assert.deepEqual(errorLines(result("")), []);
	assert.deepEqual(errorLines(undefined), []);
	assert.deepEqual(errorLines(result("\u001b[1ma\u001b[0m\nline\r")), ["a", "line"]);
});

test("collapsed rows draw one line and never more", () => {
	const renderers = compactRenderers("read", undefined);
	assert.equal(renderers.renderShell, "self");

	const running = renderers.renderCall({ path: "a.ts" }, plain, context({}));
	assert.deepEqual(unpadded(running.render(80)), [" … read  a.ts"]);

	const settled = renderers.renderCall({ path: "a.ts" }, plain, context({ isPartial: false }));
	assert.deepEqual(settled.render(80), []);

	const done = renderers.renderResult(
		result("l1\nl2\nl3"),
		{ expanded: false, isPartial: false },
		plain,
		context({ isPartial: false, durationMs: 12 }),
	);
	assert.deepEqual(unpadded(done.render(80)), [" ✓ read  a.ts · 3 lines · 12ms"]);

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
	assert.deepEqual(unpadded(failed.render(80)), [
		" ✗ bash  make · 5ms",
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

	const fallback = renderers.renderResult(
		result("first\nsecond"),
		{ expanded: true, isPartial: false },
		plain,
		context({ expanded: true }),
	);
	assert.deepEqual(fallback.render(80), [" first", " second"]);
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
	assert.deepEqual(expandedCall.render(80), ["inner call"]);
	assert.deepEqual(expandedResult.render(80), ["inner result"]);
	assert.deepEqual(seen, [undefined, undefined]);
});

test("an expanded row hands the tool its own renderers back", { skip }, () => {
	const renderers = createAllToolRenderers();
	const calls = [
		["bash", { command: "echo hello" }, "hello"],
		["read", { path: "a.txt" }, "file body"],
		["edit", { path: "a.txt", edits: [{ oldText: "a", newText: "b" }] }, "ok"],
	];
	for (const [tool, args, text] of calls) {
		const next = renderers[tool];
		const row = toolRow(tool, args, compactRenderers(tool, next));
		row.updateResult(settled(text), false);
		row.render(80);
		row.handleMouse({ type: "click", button: "left", x: 2, y: 1, width: 80, height: 1 });
		const expanded = drawnLines(row);

		const reference = toolRow(tool, args, { ...next, renderShell: "self" });
		reference.updateResult(settled(text), false);
		reference.setExpanded(true);

		assert.deepEqual(expanded, drawnLines(reference), `${tool} expands into its own rendering`);
		assert.ok(expanded.length > 2, `${tool} really expanded`);
	}
});

test("a failed command reports only the exit code pi appended", { skip }, () => {
	const line = (text, isError) => {
		const row = toolRow("bash", { command: "make" }, compactRenderers("bash", undefined));
		row.updateResult(settled(text, isError), false);
		return drawnLines(row)[1];
	};
	assert.equal(line("Command aborted", true).includes("exit"), false);
	assert.equal(line("Command timed out after 5 seconds", true).includes("exit"), false);
	assert.ok(line("child exited with code 1", false).includes("· exit 0 ·"));
	assert.ok(line("child exited with code 1\n\nCommand exited with code 2", true).includes("· exit 2 ·"));
});

test("a search that found nothing counts zero matches", { skip }, () => {
	const row = toolRow("find", { pattern: "*.zzz" }, compactRenderers("find", undefined));
	row.updateResult(settled("No files found matching pattern"), false);
	assert.ok(drawnLines(row)[1].includes("· 0 matches ·"));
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
		assert.equal(lines.length, 2, `${tool} stays blank plus one line`);
		assert.equal(lines[0], "");
		assert.ok(lines[1].includes(` ${tool}`));
	}
});

test("escape sequences and carriage returns never reach a row", { skip }, () => {
	const colored = toolRow("bash", { command: "test" }, compactRenderers("bash", undefined));
	colored.updateResult(settled("1234567890\u001b[38;2;255;0;0mRED\u001b[0m", true), false);
	const error = colored.render(15)[2];
	assert.equal(error.includes("\u001b[38;2;255"), false, "no fragment of the source sequence is drawn");
	assert.equal(stripTerminalSequences(error).trimEnd(), " 1234567890RED");

	const cr = toolRow("bash", { command: "hello\rworld" }, compactRenderers("bash", undefined));
	cr.updateResult(settled("ok"), false);
	const line = cr.render(80)[1];
	assert.equal(line.includes("\r"), false, "no carriage return is drawn");
	assert.ok(stripTerminalSequences(line).trimEnd().includes("hello world"));
});

test("tints every row of one tool with the same background", { skip }, () => {
	const dark = themeFor("dark");
	assert.deepEqual(toolBackground("bash", dark), toolBackground("bash", dark));
	assert.notDeepEqual(toolBackground("bash", dark), toolBackground("read", dark));
});

test("tints a tool and its aliases with one hue", { skip }, () => {
	const dark = themeFor("dark");
	assert.deepEqual(toolBackground("grep", dark), toolBackground("ffgrep", dark));
	assert.deepEqual(toolBackground("find", dark), toolBackground("fffind", dark));
	assert.deepEqual(toolBackground("ls", dark), toolBackground("fffind", dark));
	assert.deepEqual(toolBackground("subagent", dark), toolBackground("bg_run", dark));
	assert.notDeepEqual(toolBackground("grep", dark), toolBackground("find", dark));
});

test("keeps a tool's hue and takes its lightness from the theme", { skip }, () => {
	const darkBg = toolBackground("bash", themeFor("dark"));
	const lightBg = toolBackground("bash", themeFor("light"));
	themeFor("dark");
	assert.equal(darkBg.h, lightBg.h, "the tool's hue does not change with the theme");
	assert.notEqual(darkBg.l, lightBg.l, "the theme's lightness does");
	assert.notDeepEqual(darkBg, lightBg);
});

test("gives a tool nobody listed a stable background of its own", { skip }, () => {
	const dark = themeFor("dark");
	assert.deepEqual(toolBackground("mcp__srv__do", dark), toolBackground("mcp__srv__do", dark));
	assert.notDeepEqual(toolBackground("mcp__srv__do", dark), toolBackground("mcp__srv__other", dark));
	assert.notDeepEqual(toolBackground("mcp__srv__do", dark), toolBackground("bash", dark));
});

test("paints the collapsed row and its error lines the full width", { skip }, () => {
	const width = 60;
	const paint = (name) => backgroundAnsi(toolBackground(name, theme), theme.getColorMode());
	const renderers = compactRenderers("bash", undefined);
	const args = { command: "make" };

	const running = renderers.renderCall(args, theme, context({ args }));
	assert.equal(running.render(width).length, 1);
	assert.ok(running.render(width)[0].startsWith(paint("bash")));
	assert.equal(visibleWidth(running.render(width)[0]), width);

	const read = compactRenderers("read", undefined);
	const readLine = read
		.renderResult(result("l1"), { expanded: false, isPartial: false }, theme, context({ isPartial: false }))
		.render(width)[0];
	assert.ok(readLine.startsWith(paint("read")), "the row carries its own tool's background");

	const failed = renderers.renderResult(
		result("one\ntwo\nthree\nfour"),
		{ expanded: false, isPartial: false },
		theme,
		context({ args, isPartial: false, isError: true, durationMs: 5 }),
	);
	assert.equal(failed.render(width).length, 4);
	for (const line of failed.render(width)) {
		assert.ok(line.startsWith(paint("bash")), "every line of the row is painted");
		assert.equal(visibleWidth(line), width, "and fills the width, padding included");
	}

	// A row too long for the width is clipped, and still fills it exactly.
	for (const narrow of [41, 12]) {
		for (const line of failed.render(narrow)) {
			assert.equal(visibleWidth(line), narrow, `a clipped row stops at ${narrow} columns`);
		}
	}
	assert.ok(stripTerminalSequences(failed.render(12)[0]).includes("…"), "and shows it was clipped");
});

test("leaves every collapsed line free of a background", { skip }, () => {
	const painted = /\u001b\[(?:48;|49m)/;
	const width = 40;
	const themes = [
		themeFor("dark"),
		themeFor("light"),
		loadThemeFromPath(
			join(pi, "pi-coding-agent", "dist", "modes", "interactive", "theme", "dark.json"),
			"256color",
		),
	];
	const args = { command: "make" };

	for (const themed of themes) {
		const renderers = compactRenderers("bash", undefined);
		const lines = [
			...renderers.renderCall(args, themed, context({ args })).render(width),
			...renderers
				.renderResult(
					result("ok"),
					{ expanded: false, isPartial: false },
					themed,
					context({ args, isPartial: false, durationMs: 5 }),
				)
				.render(width),
			...renderers
				.renderResult(
					result("one\ntwo"),
					{ expanded: false, isPartial: false },
					themed,
					context({ args, isPartial: false, isError: true }),
				)
				.render(width),
		];

		assert.ok(lines.length >= 4, "the rows above are all drawn");
		for (const line of lines) {
			const text = stripTerminalSequences(line);
			assert.equal(painted.test(line), false, `no background is painted on ${JSON.stringify(text)}`);
			assert.ok(visibleWidth(line) <= width, `${JSON.stringify(text)} stays within ${width} columns`);
		}
	}
});

/** Where `text` sits in `line` between the two escapes `open` and `close`. */
function between(line, open, close) {
	const start = line.indexOf(open);
	const end = line.indexOf(close, start + open.length);
	assert.ok(start >= 0 && end > start, `the line carries ${JSON.stringify(open)} … ${JSON.stringify(close)}`);
	return { before: line.slice(0, start), inside: line.slice(start + open.length, end), after: line.slice(end + close.length) };
}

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
		const line = row.render(40)[0];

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

		// The bold reset closes bold alone, so the band still reaches the last column.
		const paint = backgroundAnsi(toolBackground("read", themed), themed.getColorMode());
		assert.ok(line.startsWith(paint), `${name} paints the row from its first column`);
		assert.ok(line.endsWith("\u001b[49m"), `${name} closes the background only at the row's end`);
		for (const width of [40, 20, 5, 1]) {
			for (const painted of row.render(width)) {
				assert.equal(visibleWidth(painted), width, `${name} fills ${width} columns`);
			}
		}

		// A running row carries the same bold name, and error lines carry none.
		const running = renderers.renderCall(args, themed, context({ args })).render(40)[0];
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
		for (const painted of failed.slice(1)) {
			assert.equal(painted.split(boldOpen).length - 1, 0, `${name} leaves error lines unbolded`);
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
	const line = row.render(12)[0];
	const plain = stripTerminalSequences(line);

	assert.ok(plain.includes("…"), "the name is clipped");
	const bold = between(line, boldOpen, boldClose);
	const clipped = stripTerminalSequences(bold.inside).trim();
	assert.ok(clipped.length > 0, "the clipped name keeps a bold run");
	assert.ok("bash_longish_name".startsWith(clipped), `what bold holds (${clipped}) is the name's prefix`);
	assert.ok(!plain.includes("bash_longish_name"), "and the name is cut short");
});

test("leaves an expanded row unpainted", { skip }, () => {
	const renderers = compactRenderers("read", {
		renderShell: "self",
		renderCall: () => component("inner call"),
		renderResult: () => component("inner result"),
	});
	const call = renderers.renderCall({ path: "a.ts" }, theme, context({ expanded: true }));
	const settledRow = renderers.renderResult(
		result("x"),
		{ expanded: true, isPartial: false },
		theme,
		context({ expanded: true }),
	);
	assert.deepEqual(call.render(60), ["inner call"]);
	assert.deepEqual(settledRow.render(60), ["inner result"]);
});

test("paints without throwing in a 256color theme", { skip }, () => {
	const path = join(pi, "pi-coding-agent", "dist", "modes", "interactive", "theme", "dark.json");
	const indexed = loadThemeFromPath(path, "256color");
	assert.equal(indexed.getColorMode(), "256color");
	assert.notDeepEqual(toolBackground("bash", indexed), toolBackground("read", indexed));

	const line = formatLine([{ color: "toolTitle", text: "bash" }], indexed, 20, toolBackground("bash", indexed));
	assert.ok(line.startsWith("\u001b[48;5;"));
	assert.equal(visibleWidth(line), 20);
});

test("paints a row to the width whatever glyphs it holds", { skip }, () => {
	const glyphs = {
		minus: "−",
		quote: "’",
		arrow: " → ",
		box: "──",
		combining: "e\u0301",
		variationSelector: "❤️",
		zwj: "👨‍👩‍👧",
		zeroWidthSpace: "a\u200bb",
		softHyphen: "a\u00adb",
		flag: "🇪🇸",
	};
	const shown = (tool, args, text, isError = false) => {
		const row = toolRow(tool, args, compactRenderers(tool, undefined));
		row.updateResult(settled(text, isError), false);
		return row;
	};

	for (const width of [40, 20, 5]) {
		for (const [name, glyph] of Object.entries(glyphs)) {
			// A failed call paints its row and its error lines, both carrying the glyph.
			const row = shown("bash", { command: `echo ${glyph}` }, `echo ${glyph}\n${glyph} again\n${glyph} last`, true);
			const lines = row.render(width).slice(1);
			assert.equal(lines.length, 4, `${name} keeps its row and three error lines`);
			for (const line of lines) {
				assert.equal(visibleWidth(line), width, `${name} fills its row at ${width} columns`);
			}
		}
		// Every edit row counts with U+2212, the one glyph a summary always holds.
		for (const line of shown("edit", { path: "a.ts" }, "ok").render(width).slice(1)) {
			assert.equal(visibleWidth(line), width, `an edit row fills its row at ${width} columns`);
		}
	}
});

test("gives every hand-picked tool a hue of its own", { skip }, () => {
	const dark = themeFor("dark");
	const picked = ["bash", "powershell", "codemode", "grep", "read", "find", "edit", "write", "subagent"];
	const close = [];
	for (let first = 0; first < picked.length; first++) {
		for (let second = first + 1; second < picked.length; second++) {
			const gap = deltaE(toolBackground(picked[first], dark), toolBackground(picked[second], dark));
			if (gap < 0.02) close.push(`${picked[first]}~${picked[second]} ${gap.toFixed(4)}`);
		}
	}
	assert.deepEqual(close, [], "every hand-picked pair is a just-noticeable step apart");
});

test("keeps a hashed hue clear of the hand-picked ones", { skip }, () => {
	const dark = themeFor("dark");
	const picked = ["bash", "powershell", "codemode", "grep", "read", "find", "edit", "write", "subagent"];
	const named = ["fusion_reason", "todo", "question", "mcp__sh__search", "mcp__srv__do"];

	for (const tool of named) {
		for (const known of picked) {
			const gap = deltaE(toolBackground(tool, dark), toolBackground(known, dark));
			assert.ok(gap >= 0.02, `${tool} stays a step away from ${known} (${gap.toFixed(4)})`);
		}
	}
	// The tools the review found sitting on each other's hue now read apart.
	const hues = new Set(named.map((tool) => toolBackground(tool, dark).h));
	assert.equal(new Set(["fusion_reason", "todo", "question"].map((tool) => toolBackground(tool, dark).h)).size, 3);
	assert.ok(hues.size >= 3, `hashed tools spread over ${hues.size} of the slots the grid allows`);
});

test("separates the hand-picked tools as far as a 256color palette can", { skip }, () => {
	const picked = ["bash", "powershell", "codemode", "grep", "read", "find", "edit", "write", "subagent"];
	const themed = (name) => loadThemeFromPath(join(pi, "pi-coding-agent", "dist", "modes", "interactive", "theme", name), "256color");
	// The emitted index is what the terminal paints, so it is the index that counts.
	const indexes = (name) => {
		const loaded = themed(name);
		return new Set(
			picked.map((tool) => {
				const line = formatLine([{ color: "toolTitle", text: tool }], loaded, 20, toolBackground(tool, loaded));
				assert.ok(line.startsWith("\u001b[48;5;"), `${name} paints ${tool} from the palette`);
				return line.match(/\u001b\[48;5;(\d+)/)[1];
			}),
		);
	};

	// A 6x6x6 cube cannot resolve every subtle tint of a dark base: five of the nine
	// keep a band of their own in light, four in dark, where every one of them but
	// write/codemode/bashes shared a single index before the hues were spread apart.
	const dark = [...indexes("dark.json")];
	const light = [...indexes("light.json")];
	assert.ok(dark.length >= 4, `dark keeps ${dark.length} bands (${dark.join(",")})`);
	assert.ok(light.length >= 5, `light keeps ${light.length} bands (${light.join(",")})`);
});
