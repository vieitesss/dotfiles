/**
 * Colours Blood: `.blood` files in the read and write tools, and ```blood fences
 * in messages. pi has no Blood grammar and no way to add one, but it draws a
 * file it knows no language for line by line through `theme.fg("toolOutput")`,
 * and a fence it does not know as plain text. The first gets a theme that
 * colours those lines, the second gets lines that already carry their colours.
 *
 * The words and token shapes follow `editors/textmate/blood.tmLanguage.json` in
 * the Blood repository.
 */
import type { ExtensionAPI, Theme } from "@earendil-works/pi-coding-agent";

type Color = Parameters<Theme["fg"]>[0];
type Paint = (color: Color, text: string) => string;

const words = (list: string) => new Set(list.split(" "));

const keywords = words(
	"fn struct enum trait impl service layer bundle type test prop namespace " +
		"pub priv mut move view linear shareable extern default dyn " +
		"if else match loop while for in continue return break try catch defer errdefer provide " +
		"let const requires ensures needs fails where from is assert fail quote",
);
const scalars = words("bool str u8 u16 u32 u64 i8 i16 i32 i64 f16 f32 f64");

const token = new RegExp(
	[
		String.raw`(?<space>\s+)`,
		String.raw`(?<comment>\/\/.*)`,
		String.raw`(?<attribute>@#?[A-Za-z_][\w.]*)`,
		String.raw`(?<raw>\br#*")`,
		String.raw`(?<block>"""(?=[ \t]*$))`,
		String.raw`(?<bytes>\b[bc]")`,
		String.raw`(?<string>")`,
		String.raw`(?<char>'(?:\\(?:u\{[^}]*\}|x[0-9a-fA-F]{2}|.)|[^\\'])')`,
		String.raw`(?<rawName>\br#[A-Za-z_]\w*)`,
		String.raw`(?<hole>\$\{)`,
		String.raw`(?<splice>\$(?:\([A-Za-z_]\w*\)|[A-Za-z_]\w*))`,
		// Words that are keywords only in front of what they open.
		String.raw`(?<contextual>(?<![.#$])\b(?:scope(?=\s*(?:\{|\(\s*max_concurrency\s*=))|with_timeout(?=\s*\()|(?:fork|all|race_ok|race)(?=\s*\{)))`,
		String.raw`(?<generic>\b(?:simd|buf)(?=\s*<))`,
		String.raw`(?<number>\b\d(?:[eE][+-]\d|\.\d|\w)*)`,
		String.raw`(?<word>[A-Za-z_]\w*)`,
		String.raw`(?<operator>[+\-*\/%&|^!~=<>.?]+)`,
		String.raw`(?<other>.)`,
	].join("|"),
	"uy",
);

/** The colour of each kind of token that has one colour. */
const colors: Record<string, Color> = {
	comment: "syntaxComment",
	attribute: "muted",
	char: "syntaxString",
	rawName: "syntaxVariable",
	splice: "syntaxVariable",
	contextual: "syntaxKeyword",
	generic: "syntaxType",
	number: "syntaxNumber",
	operator: "syntaxOperator",
	other: "syntaxPunctuation",
};

/** A string the reader is inside of, or the code of a `${...}` hole and how many braces it has open. */
type Mode = { close: string; holes: boolean; lines: boolean } | { braces: number };

/** Colours Blood a line at a time, keeping what a block string or a hole leaves open for the next line. */
export class BloodPainter {
	private modes: Mode[] = [];

	constructor(private readonly paint: Paint) {}

	line(text: string): string {
		// A plain string ends with its line, so an unclosed quote cannot colour the rest of the file.
		const cut = this.modes.findIndex((mode) => "close" in mode && !mode.lines);
		if (cut >= 0) this.modes.length = cut;
		// Indentation stays bare: Markdown measures it to take a list's fence out of its list.
		let at = text.length - text.trimStart().length;
		let out = text.slice(0, at);
		while (at < text.length) {
			const mode = this.modes.at(-1);
			const [end, drawn] = mode && "close" in mode ? this.string(text, at, mode) : this.code(text, at, mode);
			out += drawn;
			at = end;
		}
		return out;
	}

	/** Reads string text up to its close, a hole, or the end of the line. */
	private string(text: string, from: number, mode: Extract<Mode, { close: string }>): [number, string] {
		const block = mode.close === '"""';
		let at = from;
		while (at < text.length) {
			// A block string closes only at the start of a line.
			if (text.startsWith(mode.close, at) && (!block || text.slice(0, at).trim() === "")) {
				this.modes.pop();
				at += mode.close.length;
				break;
			}
			if (mode.holes && text.startsWith("$$", at)) at += 2;
			else if (mode.holes && /^\$[{A-Za-z_]/.test(text.slice(at, at + 2))) {
				const drawn = at > from ? this.paint("syntaxString", text.slice(from, at)) : "";
				if (text[at + 1] === "{") {
					this.modes.push({ braces: 0 });
					return [at + 2, drawn + this.paint("syntaxPunctuation", "${")];
				}
				const name = /^\$\w+/.exec(text.slice(at))![0];
				return [at + name.length, drawn + this.paint("syntaxVariable", name)];
			} else if (text[at] === "\\" && (block || !mode.lines)) at += 2;
			else at++;
		}
		at = Math.min(at, text.length);
		return [at, this.paint("syntaxString", text.slice(from, at))];
	}

	private code(text: string, from: number, hole: { braces: number } | undefined): [number, string] {
		token.lastIndex = from;
		const match = token.exec(text);
		if (!match) return [text.length, text.slice(from)];
		const read = match[0];
		const end = from + read.length;
		const kind = Object.entries(match.groups!).find(([, value]) => value !== undefined)![0];
		switch (kind) {
			case "space":
				return [end, read];
			case "raw":
				this.modes.push({ close: `"${read.slice(1, -1)}`, holes: false, lines: true });
				return [end, this.paint("syntaxString", read)];
			case "block":
				this.modes.push({ close: '"""', holes: true, lines: true });
				return [end, this.paint("syntaxString", read)];
			case "bytes":
			case "string":
				this.modes.push({ close: '"', holes: kind === "string", lines: false });
				return [end, this.paint("syntaxString", read)];
			case "hole":
				this.modes.push({ braces: 0 });
				return [end, this.paint("syntaxPunctuation", read)];
			case "word":
				return [end, this.paint(wordColor(read, text.slice(end)), read)];
			case "other":
				if (hole && read === "{") hole.braces++;
				else if (hole && read === "}" && hole.braces-- === 0) this.modes.pop();
		}
		return [end, this.paint(colors[kind], read)];
	}
}

function wordColor(word: string, rest: string): Color {
	if (keywords.has(word)) return "syntaxKeyword";
	if (word === "true" || word === "false") return "syntaxNumber";
	if (word === "self" || word === "Self") return "syntaxVariable";
	if (scalars.has(word) || /^[A-Z]/.test(word)) return "syntaxType";
	return /^\s*\(/.test(rest) ? "syntaxFunction" : "text";
}

/** Colours the lines of every ```blood fence, leaving the fences and the rest of the Markdown alone. */
export function paintFences(markdown: string, paint: Paint): string {
	if (!/(`{3}|~{3})[ \t]*blood\b/i.test(markdown)) return markdown;
	let open: { fence: string; painter: BloodPainter | null } | null = null;
	return markdown
		.split("\n")
		.map((line) => {
			if (open === null) {
				const start = /^\s*(?:(?:[-*+]|\d+[.)])\s+)*(`{3,}|~{3,})[ \t]*([^\s`]*)[^`]*$/.exec(line);
				if (start) open = { fence: start[1], painter: start[2].toLowerCase() === "blood" ? new BloodPainter(paint) : null };
				return line;
			}
			const close = /^\s*(`{3,}|~{3,})\s*$/.exec(line)?.[1];
			if (close?.startsWith(open.fence)) {
				open = null;
				return line;
			}
			return open.painter?.line(line) ?? line;
		})
		.join("\n");
}

/** `theme`, except that the lines of an unknown language come out coloured as Blood, in the order they are drawn. */
function bloodTheme(theme: Theme): Theme {
	const painter = new BloodPainter((color, text) => theme.fg(color, text));
	const fg: Paint = (color, text) => (color === "toolOutput" ? painter.line(text) : theme.fg(color, text));
	return new Proxy(theme, {
		get(target, key) {
			if (key === "fg") return fg;
			const value = Reflect.get(target, key, target);
			return typeof value === "function" ? value.bind(target) : value;
		},
	});
}

function isBlood(args: unknown): boolean {
	const input = args as { path?: unknown; file_path?: unknown } | undefined;
	const path = input?.file_path ?? input?.path;
	return typeof path === "string" && path.toLowerCase().endsWith(".blood");
}

export default function (pi: ExtensionAPI) {
	let theme: (() => Theme) | undefined;
	pi.on("session_start", async (_event, ctx) => {
		theme = () => ctx.ui.theme;
	});

	pi.registerToolRenderer((name, next) => {
		const base = next();
		if (name === "write" && base?.renderCall) {
			const { renderCall } = base;
			return {
				...base,
				renderCall: (args, theme, context) => renderCall(args, isBlood(args) ? bloodTheme(theme) : theme, context),
			};
		}
		if (name === "read" && base?.renderResult) {
			const { renderResult } = base;
			return {
				...base,
				renderResult: (result, options, theme, context) =>
					renderResult(result, options, isBlood(context.args) && !context.isError ? bloodTheme(theme) : theme, context),
			};
		}
		return base;
	});

	pi.registerMarkdownTransformer((markdown) => {
		const now = theme?.();
		return now ? paintFences(markdown, (color, text) => now.fg(color, text)) : markdown;
	});
}
