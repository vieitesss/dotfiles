/**
 * Every tool row, collapsed, is a band: one blank line, one row holding a mark, the
 * tool, the argument that says what the call touches, a cheap summary, and how long
 * it took, then one more blank line. A left click on the row, or ctrl+o, expands it
 * into the tool's own rendering. The band is painted edge to edge on the theme's
 * status background — pending while it runs, success when it is done, error when it
 * failed — and a failed call puts up to three lines of its own output between the
 * row and the lower blank line.
 *
 * The band lives in whichever slot can carry it: the call slot while the tool
 * runs (its renderer never sees the result), the result slot once the result is
 * in (so the summary and duration can be read from it). The other slot returns
 * an empty component, so a collapsed row is one band and not two.
 *
 * `renderShell: "self"` is kept for both states, so pi draws no frame of its own
 * around the row; an expanded row is painted here instead, in the same status
 * background: one blank painted line above the call part, one below the result
 * part, every line edge to edge. A tool component that draws a frame of its own is
 * handed through instead of wrapped, so it keeps its own edges rather than getting a
 * second frame nested inside this one. The result part, drawn after the call part,
 * marks the row's shared renderer state, so a row with no result part yet closes the
 * block itself. A component drawn here is never handed back to `next()` as
 * `lastComponent`: pi's renderers adopt that field as their own and would call
 * `.setText()` on it.
 */
import { homedir } from "node:os";
import { isAbsolute, relative, sep } from "node:path";
import type { AgentToolResult, ExtensionAPI, Theme, ThemeBg, ToolRenderers } from "@earendil-works/pi-coding-agent";
import { Box, visibleWidth, type Component } from "@earendil-works/pi-tui";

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
	color: "success" | "error" | "accent" | "borderMuted" | "dim" | "toolTitle" | "toolOutput";
	text: string;
	/** Draw the text bold, leaving the color as it is. */
	bold?: boolean;
}

/** A part's text, colored, and bold when the part asks for it. */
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
 * Visible width of plain text. Anything past the Hangul Jamo block may be drawn
 * two columns wide, and counting it as two can only shorten a row: the terminal
 * refuses a line wider than itself, so overcounting is the safe direction.
 * Padding is measured with pi-tui's `visibleWidth` instead, the way the terminal
 * counts, so a row holding a `−`, `’`, `→`, a combining mark or an emoji still
 * reaches the last column.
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

/**
 * Draws the parts as one line, colored, clipped to `width` with an ellipsis, and
 * spread edge to edge over `background` when the row has one. `theme.fg` and the
 * bold codes close only their own attribute, so the band an outer `theme.bg` opens
 * stays open underneath them.
 */
export function formatLine(parts: Part[], theme: Theme, width: number, background?: ThemeBg): string {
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
		}
		break;
	}
	if (clipped) {
		line += "…";
		plain += "…";
	}
	if (!background) return line;
	// `textWidth` may have overstated the row, which is safe to clip by, but padding
	// by it stops the band short of the last column.
	return theme.bg(background, line + " ".repeat(Math.max(0, width - visibleWidth(plain))));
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

/** The fixed `lines`, each indented by `pad` and painted, one per line of width. */
function outputText(
	lines: string[],
	theme: Theme,
	pad: number,
	width: number,
	color: Part["color"],
	background?: ThemeBg,
): string[] {
	return lines.map((line) =>
		formatLine([{ color: "dim", text: " ".repeat(pad) }, { color, text: line }], theme, width, background),
	);
}

/** A component drawing fixed `lines` of one color, indented by `pad`. */
function outputLines(lines: string[], theme: Theme, pad: number, color: Part["color"], background?: ThemeBg): Component {
	const kept = lines.map(printable);
	return own({
		render: (width: number) => outputText(kept, theme, pad, width, color, background),
		invalidate: () => {},
	});
}

/** The row as one line, indented by `pad`, painted edge to edge. */
function rowText(parts: Part[], theme: Theme, pad: number, width: number, background: ThemeBg): string {
	return formatLine([{ color: "dim", text: " ".repeat(pad) }, ...parts], theme, width, background);
}

/**
 * A component drawing `rows` as a band: one blank line above them, one below, all
 * painted on `background` so the band runs edge to edge. Width 0 draws nothing.
 */
function band(rows: (width: number) => string[], theme: Theme, background: ThemeBg): Component {
	return own({
		render: (width: number) => {
			if (width <= 0) return [];
			const blank = formatLine([], theme, width, background);
			return [blank, ...rows(width), blank];
		},
		invalidate: () => {},
	});
}

/** A component drawing `parts` as one banded line, indented by `pad`. */
function oneLine(parts: Part[], theme: Theme, pad: number, background: ThemeBg): Component {
	return band((width) => [rowText(parts, theme, pad, width, background)], theme, background);
}

/** The theme background of a row in this state: running, failed, or done. */
function statusBackground(ctx: RowContext): ThemeBg {
	return ctx.isError ? "toolErrorBg" : ctx.isPartial ? "toolPendingBg" : "toolSuccessBg";
}

/** A component with no lines: the slot it fills adds nothing to the row. */
const nothing: Component = own({ render: () => [], invalidate: () => {} });

/**
 * The row's shared renderer state, written by the result part and read by the call
 * part: pi runs both renderers before it draws either component, and the call part
 * closes the expanded block only when no result part follows it.
 */
const resultPart = "compactToolsResultPart";

/**
 * The row's shared renderer state, written by the call part and read by the result
 * part: whether the call part was a component drawing its own frame, whose lower
 * edge the block already ends on.
 */
const callFrame = "compactToolsCallFrame";

/**
 * One part of an expanded row: `inner`'s lines painted edge to edge on
 * `background`, indented by `pad`, with a blank painted line on each edge `edges`
 * asks for when the part is drawn. Width 0 draws nothing.
 */
function expandedPart(
	inner: Component,
	theme: Theme,
	pad: number,
	background: ThemeBg,
	edges: (lines: string[]) => { top?: boolean; bottom?: boolean },
): Component {
	const box = new Box(pad, 0, (text) => theme.bg(background, text));
	box.addChild(inner);
	return own({
		render: (width: number) => {
			if (width <= 0) return [];
			const lines = box.render(width);
			const { top, bottom } = edges(lines);
			const blank = theme.bg(background, " ".repeat(width));
			return [...(top && lines.length > 0 ? [blank] : []), ...lines, ...(bottom ? [blank] : [])];
		},
		invalidate: () => box.invalidate(),
	});
}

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
	if (key) parts.push({ color: "borderMuted", text: `  ${key}` });
	const summary = summarize(toolName, ctx.args, result, ctx.isError);
	if (summary) parts.push({ color: "borderMuted", text: ` · ${summary}` });
	if (ctx.durationMs !== undefined) parts.push({ color: "borderMuted", text: ` · ${formatDuration(ctx.durationMs)}` });
	return parts;
}

/** The renderers that replace whatever `next` returned, for one tool. */
export function compactRenderers(toolName: string, next: ToolRenderers | undefined): ToolRenderers {
	return {
		renderShell: "self",
		renderCall(args, theme, ctx) {
			if (ctx.expanded) {
				const inner = next?.renderCall
					? next.renderCall(args, theme, handoff(ctx))
					: outputLines(
							[toolName, ...JSON.stringify(args ?? {}, null, 2).split("\n")],
							theme,
							0,
							"toolTitle",
						);
				// A component that draws its own frame holds the block's edges already:
				// wrapping it would nest a second frame around the same lines.
				const framed = inner instanceof Box;
				if (ctx.state) ctx.state[callFrame] = framed;
				if (framed) return inner;
				// The call part opens the block; a row with no result part closes it too.
				return expandedPart(inner, theme, ctx.outputPad, statusBackground(ctx), () => ({
					top: true,
					bottom: !ctx.state?.[resultPart],
				}));
			}
			// A settled row is the result renderer's line; this one only draws the mark.
			if (!ctx.isPartial) return nothing;
			return oneLine(rowParts(toolName, ctx, undefined), theme, ctx.outputPad, statusBackground(ctx));
		},
		renderResult(result, options, theme, ctx) {
			if (options.expanded) {
				const text = resultText(result);
				const inner = next?.renderResult
					? next.renderResult(result, options, theme, handoff(ctx))
					: text
						? outputLines(text.split("\n"), theme, 0, "toolOutput")
						: nothing;
				// Set after the tool's own renderer returns: a renderer that throws must leave
				// the call part closing the block, and pi draws its own fallback below it.
				if (ctx.state) ctx.state[resultPart] = true;
				// A framed component ends the block itself.
				if (inner instanceof Box) return inner;
				// The result part closes the block, drawing its lower blank line alone when
				// the tool's own renderer has nothing to show — unless the call part's own
				// frame already ended there.
				return expandedPart(inner, theme, ctx.outputPad, statusBackground(ctx), (lines) => ({
					bottom: lines.length > 0 || !ctx.state?.[callFrame],
				}));
			}
			if (options.isPartial) return nothing;
			const background = statusBackground(ctx);
			const parts = rowParts(toolName, ctx, result);
			const failures = ctx.isError ? errorLines(result) : [];
			if (failures.length === 0) return oneLine(parts, theme, ctx.outputPad, background);
			// One band for the whole failure: the row, its output, and the lower blank line.
			return band(
				(width) => [
					rowText(parts, theme, ctx.outputPad, width, background),
					...outputText(failures.map(printable), theme, ctx.outputPad, width, "error", background),
				],
				theme,
				background,
			);
		},
	};
}

export default function (pi: ExtensionAPI) {
	pi.registerToolRenderer((toolName, next) => compactRenderers(toolName, next()));
}
