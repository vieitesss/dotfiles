/**
 * Rex Rename Tab
 *
 * Names the Rex tab after the task, like Claude Code does. On the first
 * prompt of an unnamed session, asks the active model for a short topic and
 * stores it with pi.setSessionName(). Pi then sets the terminal title (OSC 0),
 * which Rex shows as the tab name, to "π - <topic> - <cwd>". The extension
 * strips the "π - " prefix from every title Pi writes to stdout, so the tab
 * reads "<topic> - <cwd>". Pi has no hook after its own title writes (one
 * comes after an async startup step), so rewriting the output is the only
 * reliable way.
 *
 * Runs only inside Rex (REX_BLOCK set). Naming runs in the background and
 * never blocks the prompt; failures are ignored.
 */

import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const PROMPT = `Summarise the task in the user's message as a terminal tab title.
Rules: 2 to 4 words, sentence case, no quotes, no trailing punctuation.
Reply with the title only.

Message:
`;

const MAX_INPUT_CHARS = 2000;
const MAX_TITLE_CHARS = 40;
const PI_TITLE_PREFIX = "\x1b]0;π - ";
const WRAPPED = Symbol.for("rex-rename-tab.stdout-wrapped");

// Idempotent across /reload, which loads the extension again.
function stripPiTitlePrefix() {
	const stdout = process.stdout as typeof process.stdout & { [WRAPPED]?: true };
	if (stdout[WRAPPED]) return;
	stdout[WRAPPED] = true;
	const write = stdout.write.bind(stdout);
	stdout.write = ((chunk: unknown, ...rest: unknown[]) => {
		if (typeof chunk === "string" && chunk.includes(PI_TITLE_PREFIX)) {
			chunk = chunk.replaceAll(PI_TITLE_PREFIX, "\x1b]0;");
		}
		return write(chunk as string, ...(rest as []));
	}) as typeof stdout.write;
}

function cleanTitle(text: string): string | undefined {
	const line = text.split("\n").find((l) => l.trim())?.trim() ?? "";
	const title = line.replace(/^["'`*\s]+|["'`*.\s]+$/g, "").slice(0, MAX_TITLE_CHARS).trim();
	return title || undefined;
}

export default function (pi: ExtensionAPI) {
	if (!process.env.REX_BLOCK) return;

	stripPiTitlePrefix();

	let pending = false;

	pi.on("input", (event, ctx) => {
		const text = event.text.trim();
		// Built-in commands (/model, /name, ...) never reach this event; only
		// prompts, /skill:<name> and prompt templates do, and all describe work.
		if (pending || pi.getSessionName() || !text) return;
		const model = ctx.model;
		if (!model) return;

		pending = true;
		ctx.modelRegistry
			.streamSimple(
				model,
				{
					messages: [
						{
							role: "user",
							content: PROMPT + text.slice(0, MAX_INPUT_CHARS),
							timestamp: Date.now(),
						},
					],
				},
				{ reasoning: "low", maxTokens: 1024 },
			)
			.result()
			.then((message) => {
				const reply = message.content
					.filter((part) => part.type === "text")
					.map((part) => part.text)
					.join("");
				const title = cleanTitle(reply);
				if (title && !pi.getSessionName()) pi.setSessionName(title);
			})
			.catch(() => {})
			.finally(() => {
				pending = false;
			});
	});
}
