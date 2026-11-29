/**
 * Every tool row, collapsed, is one line: a mark, the tool, the argument that
 * says what the call touches, a cheap summary, and how long it took. A left
 * click on the row, or ctrl+o, expands it into the tool's own rendering.
 *
 * The line lives in whichever slot can carry it: the call slot while the tool
 * runs (its renderer never sees the result), the result slot once the result is
 * in (so the summary and duration can be read from it). The other slot returns
 * an empty component, so a collapsed row is one line and not two.
 *
 * The collapsed row is painted edge to edge on the theme's neutral tool row,
 * tinted with a hue of its own per tool, so a column of calls reads as bands of
 * one tool each. The status stays in the mark, and expanded lines are left to
 * the tool, so nothing is painted over the tool's own colors.
 *
 * `renderShell: "self"` is kept for both states, so an expanded row loses the
 * Box frame the default shell would have drawn around it. A component drawn
 * here is never handed back to `next()` as `lastComponent`: pi's renderers adopt
 * that field as their own and would call `.setText()` on it.
 */
import { homedir } from "node:os";
import { isAbsolute, relative, sep } from "node:path";
import type { AgentToolResult, ExtensionAPI, Theme, ToolRenderers } from "@earendil-works/pi-coding-agent";
import { visibleWidth, type Color, type Component } from "@earendil-works/pi-tui";

/** The render context fields a row reads; pi passes more. */
export interface RowContext {
	args: unknown;
	cwd: string;
	expanded: boolean;
	isPartial: boolean;
	isError: boolean;
	durationMs: number | undefined;
	outputPad: number;
}

/** One colored piece of the row. Text holds no escape codes. */
export interface Part {
	color: "success" | "error" | "accent" | "dim" | "toolTitle" | "toolOutput";
	text: string;
	/** Draw the text bold, leaving the color and the row's background as they are. */
	bold?: boolean;
}

/** A part's text, colored, and bold when the part asks for it: the bold reset closes bold alone, so the background stays open. */
function painted(part: Part, text: string, theme: Theme): string {
	return theme.fg(part.color, part.bold ? theme.bold(text) : text);
}

/** Up to how many lines of a failed result the collapsed row shows. */
const ERROR_LINES = 3;

/** Argument names that say what a call touches, for the tools we know. */
const toolKeys: Record<string, string[]> = {
	bash: ["command"],
	powershell: ["command"],
	grep: ["pattern", "query"],
	find: ["pattern", "query"],
	read: ["path", "file_path"],
	edit: ["path", "file_path"],
	write: ["path", "file_path"],
	ls: ["path", "directory"],
};

/** The same names, for a tool nobody listed. */
const genericKeys = [
	"path",
	"file_path",
	"filePath",
	"command",
	"pattern",
	"query",
	"url",
	"name",
	"prompt",
	"objective",
	"description",
	"title",
	"id",
];

/** Whether an argument names a filesystem path, so it can be shortened. */
const pathKeys = new Set(["path", "file_path", "filePath", "directory", "cwd"]);

/** The text of a result, as the row reads it. */
function resultText(result: AgentToolResult<unknown> | undefined): string {
	if (!result) return "";
	return result.content
		.map((block) => (block.type === "text" ? block.text : ""))
		.join("\n");
}

/** How many lines `text` holds; empty text holds none. */
function countLines(text: string): number {
	const trimmed = text.replace(/\n+$/, "");
	return trimmed === "" ? 0 : trimmed.split("\n").length;
}

/** Glyphs this extension draws itself, which the terminal gives one cell. */
const narrowGlyphs = new Set([0x00b7, 0x2026, 0x2713, 0x2717]);

/** Escape sequences a line must not carry: CSI, and OSC with its terminator. */
const escapeSequence = /\x1b\[[0-9;:?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g;

/** C0 and C1 control characters, which move or corrupt the cursor. */
const controlCharacter = /[\u0000-\u001f\u007f-\u009f]+/g;

/**
 * One line of `text` as the terminal should get it: no escape sequences, no
 * control characters (a bare `\r` would overwrite the row from column 0), and
 * no trailing space left where a control character stood at the end.
 */
export function printable(text: string): string {
	return text.replace(escapeSequence, "").replace(controlCharacter, " ").trimEnd();
}

/**
 * Width of plain text, counted so that it can only overstate: anything past the
 * Hangul Jamo block may be drawn two columns wide, and counting it as two can only
 * shorten a clipped line, which is the safe direction. Padding is measured with
 * pi-tui's `visibleWidth` instead, the way the terminal counts.
 */
export function textWidth(text: string): number {
	let width = 0;
	for (const char of text) {
		const code = char.codePointAt(0) ?? 0;
		if (code === 0x09) width += 3;
		else if (code < 0x20 || code === 0x7f) continue;
		else width += code >= 0x1100 && !narrowGlyphs.has(code) ? 2 : 1;
	}
	return width;
}

/** The longest prefix of `text` that fits in `width` columns. */
function clip(text: string, width: number): string {
	let kept = "";
	let used = 0;
	for (const char of text) {
		const charWidth = textWidth(char);
		if (used + charWidth > width) break;
		kept += char;
		used += charWidth;
	}
	return kept;
}

/** Draws the parts as one line, colored, clipped to `width` with an ellipsis.
 *
 * With a `background`, the line is padded to `width` and painted end to end, so
 * the row reads as a band and never runs past the terminal.
 */
export function formatLine(parts: Part[], theme: Theme, width: number, background?: Color): string {
	if (width <= 0) return "";
	const total = parts.reduce((sum, part) => sum + textWidth(part.text), 0);
	const clipped = total > width;
	const budget = clipped ? Math.max(0, width - 1) : width;
	let line = "";
	let plain = "";
	let used = 0;
	for (const part of parts) {
		const partWidth = textWidth(part.text);
		if (used + partWidth <= budget) {
			line += painted(part, part.text, theme);
			plain += part.text;
			used += partWidth;
			continue;
		}
		const kept = clip(part.text, budget - used);
		if (kept) {
			line += painted(part, kept, theme);
			plain += kept;
			used += textWidth(kept);
		}
		break;
	}
	if (clipped) {
		line += "…";
		plain += "…";
	}
	if (!background) return line;
	// `textWidth` overstated the row, so it is safe to clip by, but padding by it
	// stops the band short of the last column on rows holding a `−`, a combining
	// mark, a joiner or a flag. Measure what was drawn the way the terminal does.
	const pad = Math.max(0, width - visibleWidth(plain));
	return theme.style(line + " ".repeat(pad), { bg: background });
}

/** The sRGB channels of a color, one byte each. */
interface Rgb {
	r: number;
	g: number;
	b: number;
}

/** The OKLCH channels of a color: lightness 0-1, chroma, hue in degrees. */
interface Oklch {
	l: number;
	c: number;
	h: number;
}

/** One sRGB channel as the linear light OKLab is measured in. */
function linear(channel: number): number {
	const value = channel / 255;
	return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
}

/**
 * The OKLCH channels of an sRGB color. The matrices are Björn Ottosson's, as
 * pi-tui's own color module uses them.
 */
function oklchOfRgb({ r, g, b }: Rgb): Oklch {
	const red = linear(r);
	const green = linear(g);
	const blue = linear(b);
	const long = Math.cbrt(0.4122214695 * red + 0.5363325373 * green + 0.0514459933 * blue);
	const medium = Math.cbrt(0.2119034958 * red + 0.6806995506 * green + 0.1073969535 * blue);
	const short = Math.cbrt(0.0883024592 * red + 0.2817188391 * green + 0.6299787017 * blue);
	const l = 0.2104542683 * long + 0.7936177747 * medium - 0.004072043 * short;
	const a = 1.9779985324 * long - 2.428592242 * medium + 0.4505937096 * short;
	const bb = 0.0259040425 * long + 0.7827717125 * medium - 0.8086757549 * short;
	const h = (Math.atan2(bb, a) * 180) / Math.PI;
	return { l, c: Math.hypot(a, bb), h: h < 0 ? h + 360 : h };
}

/**
 * The hue, in degrees, that tints each tool's row. These sit on a 25° grid, so two
 * neighbours are one step apart: a smaller step and the two bands tint alike.
 */
const toolHues: Record<string, number> = {
	bash: 25,
	powershell: 50,
	codemode: 75,
	grep: 175,
	ffgrep: 175,
	read: 200,
	find: 225,
	fffind: 225,
	ls: 225,
	edit: 250,
	subagent: 275,
	write: 300,
};

/** The hue of a background call's row, shared with the subagent that runs it. */
const bgHue = 275;

/** How far a tool's own hue pulls the row away from the theme's neutral row. */
const TINT_CHROMA = 0.06;

/** How far apart two hues are on the circle, in degrees. */
function hueGap(first: number, second: number): number {
	const apart = Math.abs(first - second) % 360;
	return Math.min(apart, 360 - apart);
}

/**
 * The hues a tool nobody hand-picked draws from: a 30° grid with every hue within
 * a step of a hand-picked one struck out. An unlisted tool then never tints like a
 * listed one, and two unlisted tools are as far apart as the grid allows.
 */
const slotHues = Array.from({ length: 12 }, (_, slot) => slot * 30).filter((hue) =>
	[...Object.values(toolHues), bgHue].every((taken) => hueGap(hue, taken) >= 25),
);

/** The hue that paints a tool's row: hand-picked when known, else from its name. */
function toolHue(toolName: string): number {
	if (toolName.startsWith("bg_")) return bgHue;
	const known = toolHues[toolName];
	if (known !== undefined) return known;
	// Folded into a prime, so two names that differ do not land on one slot the way
	// they did when the fold itself wrapped at 360.
	let hash = 0;
	for (const char of toolName) hash = (hash * 31 + (char.codePointAt(0) ?? 0)) % 100003;
	return slotHues[hash % slotHues.length];
}

/** Row backgrounds, by tool and by the theme color they were tinted from. */
const backgrounds = new Map<string, Color>();

/**
 * The background a tool's collapsed row is painted with: the theme's neutral
 * tool row, at its own lightness and with the tool's hue. It is a theme color,
 * not a fixed hex, so it follows the theme between light and dark.
 */
export function toolBackground(toolName: string, theme: Theme): Color {
	const base = theme.colors.toolPendingBg;
	// An indexed color is the terminal's own, and only its index is known here, so
	// there is no lightness to tint: the row keeps the theme's color as it is.
	if (base.kind === "indexed") return base;
	const key = `${toolName}|${base.kind === "rgb" ? `r${base.r},${base.g},${base.b}` : `o${base.l},${base.c},${base.h}`}`;
	const cached = backgrounds.get(key);
	if (cached) return cached;
	const oklch = base.kind === "oklch" ? base : oklchOfRgb(base);
	const tinted: Color = { kind: "oklch", l: oklch.l, c: Math.max(oklch.c, TINT_CHROMA), h: toolHue(toolName) };
	backgrounds.set(key, tinted);
	return tinted;
}

/** `path` seen from `cwd`, then from home, and otherwise as it came. */
function displayPath(path: string, cwd: string | undefined, home: string): string {
	if (!isAbsolute(path)) return path;
	if (cwd) {
		const inside = relative(cwd, path);
		if (inside !== "" && !inside.startsWith("..") && !isAbsolute(inside)) return inside;
		if (inside === "") return ".";
	}
	if (path === home) return "~";
	if (path.startsWith(home + sep)) return `~${path.slice(home.length)}`;
	return path;
}

/** Whether an argument value is a string worth showing. */
function usable(value: unknown): value is string {
	return typeof value === "string" && value.trim() !== "";
}

/** The first non-empty line of an argument value, so a prompt stays one line. */
function firstLine(value: string): string {
	return value.split("\n").map((line) => line.trim()).find((line) => line !== "") ?? "";
}

/**
 * The argument that says what a call touches: the one that names the file, the
 * command, the search, the user's own words, or failing all that the first
 * short string argument.
 */
export function keyArg(
	toolName: string,
	args: unknown,
	options: { cwd?: string; home?: string } = {},
): string {
	const home = options.home ?? homedir();
	const values = (args ?? {}) as Record<string, unknown>;
	const named = toolKeys[toolName] ?? [];
	const keys = [...named, ...genericKeys.filter((key) => !named.includes(key))];
	let key = keys.find((name) => usable(values[name]));
	if (!key) {
		key = Object.keys(values).find((name) => usable(values[name]) && firstLine(values[name]).length <= 80);
	}
	if (!key) key = Object.keys(values).find((name) => usable(values[name]));
	if (!key) return "";

	const value = printable(firstLine(values[key] as string));
	return pathKeys.has(key) ? displayPath(value, options.cwd, home) : value;
}

/** The result lines a failed call shows under its row. */
export function errorLines(result: AgentToolResult<unknown> | undefined, limit = ERROR_LINES): string[] {
	return resultText(result)
		.split("\n")
		.map(printable)
		.filter((line) => line.trim() !== "")
		.slice(0, limit);
}

/** How many lines a possibly-absent argument value holds. */
function countValue(value: unknown): number {
	return typeof value === "string" ? countLines(value) : 0;
}

/** The texts pi's search tools return when the pattern matched nothing. */
const noMatches = new Set(["No matches found", "No files found matching pattern"]);

/** The exit status pi appends to a failed command's own output. */
const exitStatus = /Command exited with code (\d+)\s*$/;

/** The cheap summary of a result: a count, a diff, an exit code, or nothing. */
export function summarize(
	toolName: string,
	args: unknown,
	result: AgentToolResult<unknown> | undefined,
	isError = false,
): string | undefined {
	if (!result) return undefined;
	const text = resultText(result);
	switch (toolName) {
		case "read":
			return isError ? undefined : `${countLines(text)} lines`;
		case "grep":
		case "find":
		case "search":
			if (isError) return undefined;
			return noMatches.has(text.trim()) ? "0 matches" : `${countLines(text)} matches`;
		case "edit": {
			const { edits } = (args ?? {}) as { edits?: unknown };
			let added = 0;
			let removed = 0;
			for (const edit of Array.isArray(edits) ? edits : []) {
				const { newText, oldText } = (edit ?? {}) as { newText?: unknown; oldText?: unknown };
				added += countValue(newText);
				removed += countValue(oldText);
			}
			return `+${added} −${removed}`;
		}
		case "write":
			return `+${countValue(((args ?? {}) as { content?: unknown }).content)}`;
		case "bash":
		case "powershell": {
			if (!isError) return "exit 0";
			const exited = exitStatus.exec(text);
			return exited ? `exit ${exited[1]}` : undefined;
		}
		default:
			return undefined;
	}
}

/** `812ms`, `4.2s`: the duration as the row shows it. */
export function formatDuration(durationMs: number): string {
	return durationMs < 1000 ? `${Math.round(durationMs)}ms` : `${(durationMs / 1000).toFixed(1)}s`;
}

/** Components this extension drew: no `next()` renderer may adopt one. */
const ours = new WeakSet<Component>();

/** Notes a component as this extension's, and returns it. */
function own(component: Component): Component {
	ours.add(component);
	return component;
}

/** A component drawing fixed `lines` of one color, indented by `pad` and painted on `background`. */
function outputLines(
	lines: string[],
	theme: Theme,
	pad: number,
	color: Part["color"],
	background?: Color,
): Component {
	const kept = lines.map(printable);
	return own({
		render: (width: number) =>
			kept.map((line) =>
				formatLine(
					[
						{ color: "dim", text: " ".repeat(pad) },
						{ color, text: line },
					],
					theme,
					width,
					background,
				),
			),
		invalidate: () => {},
	});
}

/** A component drawing `parts` as one line, indented by `pad` and painted on `background`. */
function oneLine(parts: Part[], theme: Theme, pad: number, background?: Color): Component {
	return own({
		render: (width: number) => [
			formatLine([{ color: "dim", text: " ".repeat(pad) }, ...parts], theme, width, background),
		],
		invalidate: () => {},
	});
}

/** A component with no lines: the slot it fills adds nothing to the row. */
const nothing: Component = own({ render: () => [], invalidate: () => {} });

/**
 * The context `next()` gets. Its renderers reuse `lastComponent` as their own, so
 * a row this extension drew must arrive as if no component had been drawn yet.
 */
function handoff<T extends { lastComponent?: Component }>(ctx: T): T {
	if (!ctx.lastComponent || !ours.has(ctx.lastComponent)) return ctx;
	return { ...ctx, lastComponent: undefined };
}

/** The collapsed row: mark, tool, key argument, summary, duration. */
function rowParts(
	toolName: string,
	ctx: RowContext,
	result: AgentToolResult<unknown> | undefined,
): Part[] {
	const mark = ctx.isError
		? { color: "error" as const, text: "✗" }
		: ctx.isPartial
			? { color: "accent" as const, text: "…" }
			: { color: "success" as const, text: "✓" };
	const parts: Part[] = [mark, { color: "toolTitle", text: ` ${toolName}`, bold: true }];
	const key = keyArg(toolName, ctx.args, { cwd: ctx.cwd });
	if (key) parts.push({ color: "toolOutput", text: `  ${key}` });
	const summary = summarize(toolName, ctx.args, result, ctx.isError);
	if (summary) parts.push({ color: "dim", text: ` · ${summary}` });
	if (ctx.durationMs !== undefined) parts.push({ color: "dim", text: ` · ${formatDuration(ctx.durationMs)}` });
	return parts;
}

/** The renderers that replace whatever `next` returned, for one tool. */
export function compactRenderers(toolName: string, next: ToolRenderers | undefined): ToolRenderers {
	return {
		renderShell: "self",
		renderCall(args, theme, ctx) {
			if (ctx.expanded) {
				if (next?.renderCall) return next.renderCall(args, theme, handoff(ctx));
				return outputLines(
					[toolName, ...JSON.stringify(args ?? {}, null, 2).split("\n")],
					theme,
					ctx.outputPad,
					"toolTitle",
				);
			}
			// A settled row is the result renderer's line; this one only draws the mark.
			return ctx.isPartial
				? oneLine(rowParts(toolName, ctx, undefined), theme, ctx.outputPad, toolBackground(toolName, theme))
				: nothing;
		},
		renderResult(result, options, theme, ctx) {
			if (options.expanded) {
				if (next?.renderResult) return next.renderResult(result, options, theme, handoff(ctx));
				const text = resultText(result);
				return text ? outputLines(text.split("\n"), theme, ctx.outputPad, "toolOutput") : nothing;
			}
			if (options.isPartial) return nothing;
			const background = toolBackground(toolName, theme);
			const line = oneLine(rowParts(toolName, ctx, result), theme, ctx.outputPad, background);
			if (!ctx.isError) return line;
			const failures = errorLines(result);
			if (failures.length === 0) return line;
			// One component, so the row keeps its single mark line above the output.
			return own({
				render: (width: number) => [
					...line.render(width),
					...outputLines(failures, theme, ctx.outputPad, "error", background).render(width),
				],
				invalidate: () => {},
			});
		},
	};
}

export default function (pi: ExtensionAPI) {
	pi.registerToolRenderer((toolName, next) => compactRenderers(toolName, next()));
}
