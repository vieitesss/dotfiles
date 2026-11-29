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
 * `renderShell: "self"` is kept for both states, so an expanded row loses the
 * Box frame the default shell would have drawn around it.
 */
import { homedir } from "node:os";
import { isAbsolute, relative, sep } from "node:path";
import type { AgentToolResult, ExtensionAPI, Theme, ToolRenderers } from "@earendil-works/pi-coding-agent";
import type { Component } from "@earendil-works/pi-tui";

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

/**
 * Visible width of plain text. Anything past the Hangul Jamo block may be drawn
 * two columns wide, and counting it as two can only shorten a row: the terminal
 * refuses a line wider than itself, so overcounting is the safe direction.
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

/** Draws the parts as one line, colored, clipped to `width` with an ellipsis. */
export function formatLine(parts: Part[], theme: Theme, width: number): string {
	const total = parts.reduce((sum, part) => sum + textWidth(part.text), 0);
	const clipped = total > width;
	const budget = clipped ? Math.max(0, width - 1) : width;
	let line = "";
	let used = 0;
	for (const part of parts) {
		const partWidth = textWidth(part.text);
		if (used + partWidth <= budget) {
			line += theme.fg(part.color, part.text);
			used += partWidth;
			continue;
		}
		const kept = clip(part.text, budget - used);
		if (kept) line += theme.fg(part.color, kept);
		break;
	}
	return clipped ? `${line}…` : line;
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

/** The first line of an argument value, so a prompt stays one line. */
function firstLine(value: string): string {
	return value.split("\n")[0].trim();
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

	const value = firstLine(values[key] as string);
	return pathKeys.has(key) ? displayPath(value, options.cwd, home) : value;
}

/** The result lines a failed call shows under its row. */
export function errorLines(result: AgentToolResult<unknown> | undefined, limit = ERROR_LINES): string[] {
	return resultText(result)
		.split("\n")
		.filter((line) => line.trim() !== "")
		.slice(0, limit);
}

/** The cheap summary of a result: a count, a diff, an exit code, or nothing. */
export function summarize(
	toolName: string,
	args: unknown,
	result: AgentToolResult<unknown> | undefined,
): string | undefined {
	if (!result) return undefined;
	const text = resultText(result);
	switch (toolName) {
		case "read":
			return `${countLines(text)} lines`;
		case "grep":
		case "find":
		case "search":
			return text === "No matches found" ? "0 matches" : `${countLines(text)} matches`;
		case "edit": {
			const values = (args ?? {}) as { edits?: { oldText?: string; newText?: string }[] };
			const edits = values.edits ?? [];
			let added = 0;
			let removed = 0;
			for (const edit of edits) {
				added += countLines(edit?.newText ?? "");
				removed += countLines(edit?.oldText ?? "");
			}
			return `+${added} −${removed}`;
		}
		case "write":
			return `${countLines(((args ?? {}) as { content?: string }).content ?? "")} lines`;
		case "bash":
		case "powershell": {
			const exited = /exited with code (\d+)/.exec(text);
			return `exit ${exited ? exited[1] : "0"}`;
		}
		default:
			return undefined;
	}
}

/** `812ms`, `4.2s`: the duration as the row shows it. */
export function formatDuration(durationMs: number): string {
	return durationMs < 1000 ? `${Math.round(durationMs)}ms` : `${(durationMs / 1000).toFixed(1)}s`;
}

/** A component drawing fixed `lines` of one color, indented by `pad`. */
function outputLines(lines: string[], theme: Theme, pad: number, color: Part["color"]): Component {
	return {
		render: (width: number) =>
			lines.map((line) =>
				formatLine([{ color: "dim", text: " ".repeat(pad) }, { color, text: line }], theme, width),
			),
		invalidate: () => {},
	};
}

/** A component drawing `parts` as one line, indented by `pad`. */
function oneLine(parts: Part[], theme: Theme, pad: number): Component {
	return {
		render: (width: number) => [
			formatLine([{ color: "dim", text: " ".repeat(pad) }, ...parts], theme, width),
		],
		invalidate: () => {},
	};
}

/** A component with no lines: the slot it fills adds nothing to the row. */
const nothing: Component = { render: () => [], invalidate: () => {} };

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
	const parts: Part[] = [mark, { color: "toolTitle", text: ` ${toolName}` }];
	const key = keyArg(toolName, ctx.args, { cwd: ctx.cwd });
	if (key) parts.push({ color: "toolOutput", text: `  ${key}` });
	const summary = summarize(toolName, ctx.args, result);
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
				if (next?.renderCall) return next.renderCall(args, theme, ctx);
				return outputLines(
					[toolName, ...JSON.stringify(args ?? {}, null, 2).split("\n")],
					theme,
					ctx.outputPad,
					"toolTitle",
				);
			}
			// A settled row is the result renderer's line; this one only draws the mark.
			return ctx.isPartial ? oneLine(rowParts(toolName, ctx, undefined), theme, ctx.outputPad) : nothing;
		},
		renderResult(result, options, theme, ctx) {
			if (options.expanded) {
				if (next?.renderResult) return next.renderResult(result, options, theme, ctx);
				const text = resultText(result);
				return text ? outputLines(text.split("\n"), theme, ctx.outputPad, "toolOutput") : nothing;
			}
			if (options.isPartial) return nothing;
			const line = oneLine(rowParts(toolName, ctx, result), theme, ctx.outputPad);
			if (!ctx.isError) return line;
			const failures = errorLines(result);
			if (failures.length === 0) return line;
			// One component, so the row keeps its single mark line above the output.
			return {
				render: (width: number) => [
					...line.render(width),
					...outputLines(failures, theme, ctx.outputPad, "error").render(width),
				],
				invalidate: () => {},
			};
		},
	};
}

export default function (pi: ExtensionAPI) {
	pi.registerToolRenderer((toolName, next) => compactRenderers(toolName, next()));
}
