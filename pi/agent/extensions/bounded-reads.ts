/**
 * Blocks a Subagent's file reads of more than 80 lines in one call, from the
 * read tool or from cat, nl, head, tail and `sed -n` in bash. The launch
 * prompt asks for bounded reads; models ignore it, fill their context with
 * whole files, compact, and read the same files again.
 *
 * Only what is sure to reach the context counts. A pipeline into anything but
 * those commands (`cat x | rg y`), output sent to a file, a path the shell has
 * to expand, and calls a codemode script makes are all allowed.
 *
 * Skills, `.agents/` briefs and reports, and AGENTS.md / CLAUDE.md are meant to
 * be read whole, so they never count. recado sets RECADO_MANAGER for every
 * Subagent it launches; a session without it is not limited.
 */
import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { basename, resolve } from "node:path";

import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export const maxLines = 80;

/** Lines a call prints from one file. */
type Printed = { path: string; lines: number };

/** One command of a pipeline: its words, and whether its output goes to a file. */
type Command = { words: string[]; toFile: boolean };

const readWhole = (path: string): boolean =>
	/\/(skills|\.agents)\//.test(path) || /^(AGENTS|CLAUDE)\.md$/.test(basename(path));

/** The file's line count, or 0 when it is absent, binary, or meant to be read whole. */
function lineCount(path: string): number {
	if (readWhole(path)) return 0;
	try {
		const text = readFileSync(path, "utf8");
		if (text === "" || text.includes("\0")) return 0;
		return text.split("\n").length - (text.endsWith("\n") ? 1 : 0);
	} catch {
		return 0;
	}
}

/** Drops heredoc bodies: they are data, not commands. */
function withoutHeredocs(command: string): string {
	const kept: string[] = [];
	const pending: string[] = [];
	for (const line of command.split("\n")) {
		if (pending.length > 0) {
			if (line.trim() === pending[0]) pending.shift();
			continue;
		}
		kept.push(line);
		for (const m of line.matchAll(/(?<!<)<<-?[ \t]*(['"]?)(\w+)\1/g)) pending.push(m[2]);
	}
	return kept.join("\n");
}

/** Splits a shell command into pipelines of commands. */
export function pipelines(source: string): Command[][] {
	const text = withoutHeredocs(source);
	const all: Command[][] = [];
	let line: Command[] = [];
	let command: Command = { words: [], toFile: false };
	let word: string | null = null;
	let redirect: "out" | "other" | null = null;
	const endWord = () => {
		if (word === null) return;
		if (redirect === null) command.words.push(word);
		else if (redirect === "out") command.toFile = true;
		redirect = null;
		word = null;
	};
	const endCommand = () => {
		endWord();
		redirect = null;
		if (command.words.length > 0) line.push(command);
		command = { words: [], toFile: false };
	};
	const endLine = () => {
		endCommand();
		if (line.length > 0) all.push(line);
		line = [];
	};
	for (let i = 0; i < text.length; i++) {
		const c = text[i];
		if (c === "'") {
			const end = text.indexOf("'", i + 1);
			if (end < 0) return [];
			word = (word ?? "") + text.slice(i + 1, end);
			i = end;
		} else if (c === '"') {
			word ??= "";
			for (i++; i < text.length && text[i] !== '"'; i++) {
				if (text[i] === "\\" && /["\\$`]/.test(text[i + 1] ?? "")) i++;
				word += text[i];
			}
		} else if (c === "\\") {
			i++;
			if (text[i] !== "\n") word = (word ?? "") + (text[i] ?? "");
		} else if (c === "$" && text[i + 1] === "(") {
			// A substitution's output goes into the command, not to the context.
			let depth = 0;
			const start = i;
			for (i++; i < text.length; i++) {
				if (text[i] === "(") depth++;
				else if (text[i] === ")" && --depth === 0) break;
			}
			word = (word ?? "") + text.slice(start, i + 1);
		} else if (c === ">" || c === "<") {
			// `2>` and `2>&1` leave stdout alone; `>`, `1>` and `&>` move it.
			const fd: string = word !== null && /^\d+$/.test(word) ? word : "";
			if (fd) word = null;
			endWord();
			while (text[i + 1] === c) i++;
			if (text[i + 1] === "&") {
				i++;
				redirect = "other";
			} else redirect = c === ">" && (fd === "" || fd === "1") ? "out" : "other";
		} else if (c === "&" && text[i + 1] === ">") {
			endWord();
		} else if (c === "|" && text[i + 1] !== "|") {
			endCommand();
			if (text[i + 1] === "&") i++;
		} else if (/[;&|\n()]/.test(c)) {
			endLine();
		} else if (/\s/.test(c)) {
			endWord();
		} else if (c === "#" && word === null) {
			while (i + 1 < text.length && text[i + 1] !== "\n") i++;
		} else word = (word ?? "") + c;
	}
	endLine();
	return all;
}

/** How many of `total` lines a `sed -n` script prints, or null when it is not plain line ranges. */
function sedLines(script: string, total: number): number | null {
	let printed = 0;
	for (const part of script.split(/[;\n]/).map((each) => each.trim())) {
		if (part === "" || /^(\d+|\$)?q$/.test(part)) continue;
		const range = /^(?:(\d+|\$)(?:\s*,\s*(\d+|\$))?)?\s*p$/.exec(part);
		if (!range) return null;
		const at = (address: string) => (address === "$" ? total : Number(address));
		const from = range[1] === undefined ? 1 : at(range[1]);
		const to = range[2] === undefined ? (range[1] === undefined ? total : from) : at(range[2]);
		if (from <= total) printed += Math.max(1, Math.min(to, total) - from + 1);
	}
	return printed;
}

/** What `words` prints, given its files: how many of a file's lines, and the files. Null for any other command. */
function reader(words: string[]): { files: string[]; keep: (total: number) => number } | null {
	const [name, ...args] = words;
	const program = basename(name ?? "");
	if (program === "cat" || program === "nl")
		return { files: args.filter((arg) => !arg.startsWith("-")), keep: (total) => total };
	if (program === "head" || program === "tail") {
		let count = "10";
		const files: string[] = [];
		for (let i = 0; i < args.length; i++) {
			const flag = /^(?:-n|--lines=|-)([+-]?\d+)$/.exec(args[i]);
			if (flag) count = flag[1];
			else if (args[i] === "-n" || args[i] === "--lines") count = args[++i] ?? "10";
			else if (/^(-c|--bytes)/.test(args[i])) return null;
			else if (!args[i].startsWith("-")) files.push(args[i]);
		}
		const n = Math.abs(Number(count));
		if (Number.isNaN(n)) return null;
		// `head -n -5` drops the last 5 lines; `tail -n +5` starts at line 5.
		if (program === "head" && count.startsWith("-")) return { files, keep: (total) => Math.max(0, total - n) };
		if (program === "tail" && count.startsWith("+")) return { files, keep: (total) => Math.max(0, total - Math.max(n, 1) + 1) };
		return { files, keep: (total) => Math.min(total, n) };
	}
	if (program === "sed") {
		if (!args.some((arg) => /^(-[Er]*n[Er]*|--quiet|--silent)$/.test(arg))) return null;
		const rest = args.filter((arg) => !/^(-[nEr]+|-e|--quiet|--silent)$/.test(arg));
		const [script, ...files] = rest;
		if (script === undefined || rest.some((arg) => arg.startsWith("-")) || sedLines(script, 1) === null) return null;
		return { files, keep: (total) => sedLines(script, total) ?? 0 };
	}
	return null;
}

/** The lines a bash command prints from files, file by file. */
export function bashPrints(command: string, cwd: string): Printed[] {
	const printed: Printed[] = [];
	let dir = cwd;
	const locate = (path: string) => resolve(dir, path.replace(/^~(?=\/|$)/, homedir()));
	for (const line of pipelines(command)) {
		const stages = line.map(({ words, toFile }) => {
			const start = words.findIndex((word) => !/^(do|then|else|\{|!|time|command|\w+=.*)$/.test(word));
			return { words: start < 0 ? [] : words.slice(start), toFile };
		});
		const first = stages[0];
		if (first.words[0] === "cd" && stages.length === 1 && first.words[1]) {
			dir = locate(first.words[1]);
			continue;
		}
		const readers = stages.map((stage) => (stage.toFile ? null : reader(stage.words)));
		if (readers.some((each) => each === null)) continue;
		const [source, ...filters] = readers.filter((each) => each !== null);
		for (const file of source.files) {
			const path = locate(file);
			const lines = filters.reduce((total, filter) => filter.keep(total), source.keep(lineCount(path)));
			if (lines > 0) printed.push({ path: file, lines });
		}
	}
	return printed;
}

/** The lines a read tool call prints. */
export function readPrints(input: { path: string; offset?: number | null; limit?: number | null }, cwd: string): Printed[] {
	const total = lineCount(resolve(cwd, input.path.replace(/^@/, "").replace(/^~(?=\/|$)/, homedir())));
	const left = Math.max(0, total - Math.max(input.offset ?? 1, 1) + 1);
	return [{ path: input.path, lines: Math.min(left, input.limit ?? left) }];
}

/** The block reason, or undefined when the call is within the limit. */
export function check(printed: Printed[]): string | undefined {
	const total = printed.reduce((sum, each) => sum + each.lines, 0);
	if (total <= maxLines) return undefined;
	const files = printed.map(({ path, lines }) => `${lines} lines of ${path}`).join(", ");
	return (
		`Blocked: this call prints ${files}; one call may print at most ${maxLines} lines of files. ` +
		`Find the symbol or heading you need with \`rg -n\`, then use the read tool on the lines around it ` +
		`(offset, and limit up to ${maxLines}).`
	);
}

export default function (pi: ExtensionAPI) {
	if (!process.env.RECADO_MANAGER) return;
	pi.on("tool_call", async (event, ctx) => {
		if (event.parentToolCallId) return;
		let reason: string | undefined;
		if (event.toolName === "bash") reason = check(bashPrints((event.input as { command: string }).command, ctx.cwd));
		else if (event.toolName === "read") reason = check(readPrints(event.input as { path: string }, ctx.cwd));
		return reason === undefined ? undefined : { block: true, reason };
	});
}
