// Test for pi/agent/extensions/hide-thinking-label.ts. Run: node --test tests/hide-thinking-label.test.mjs
//
// Covers the two facts the extension is for: it sets the hidden thinking label to
// "" on session_start, and an AssistantMessageComponent drawn with a hidden
// thinking block under that label shows nothing for the block — no "Thinking..."
// line and no blank line a message without thinking would not have. The render
// half drives pi's own AssistantMessageComponent, so it skips when no pi install
// is present on this machine.

import assert from "node:assert/strict";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import test from "node:test";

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
const skip = pi ? false : "no pi install found under ~/.pi/agent/install; skipping the tests that drive pi";
// `theme.bold` is chalk, which reads the terminal once, when pi's theme module
// loads: piped into `node --test` it would report no color and drop every bold
// escape. Ask for the escapes a terminal gets, and ask before anything else
// pulls chalk in.
process.env.FORCE_COLOR = "3";
const { createExtensionRuntime, loadExtensions, ExtensionRunner } = pi
	? await import(`${pi}/pi-coding-agent/dist/core/extensions/index.js`)
	: {};
const { AssistantMessageComponent } = pi
	? await import(`${pi}/pi-coding-agent/dist/modes/interactive/components/assistant-message.js`)
	: {};
const { initTheme } = pi ? await import(`${pi}/pi-coding-agent/dist/modes/interactive/theme/theme.js`) : {};
const { stripTerminalSequences } = pi ? await import(`${pi}/pi-tui/dist/index.js`) : {};
if (pi) initTheme("dark", false);

const extension = new URL("../pi/agent/extensions/hide-thinking-label.ts", import.meta.url).pathname;
const cwd = new URL("..", import.meta.url).pathname;

test("session_start sets the hidden thinking label to the empty string", { skip }, async () => {
	const loaded = await loadExtensions([extension], cwd);
	assert.deepEqual(loaded.errors, []);
	assert.equal(loaded.extensions.length, 1);

	const runner = new ExtensionRunner(loaded.extensions, createExtensionRuntime(), cwd);
	const labels = [];
	runner.setUIContext({ setHiddenThinkingLabel: (label) => labels.push(label) }, "tui");

	await runner.emit({ type: "session_start", reason: "startup" });

	assert.deepEqual(labels, [""]);
});

test("a hidden thinking block under the empty label renders nothing", { skip }, () => {
	const assistant = (...content) => ({ role: "assistant", content });
	const draw = (...content) => {
		const component = new AssistantMessageComponent(assistant(...content), true, undefined, "", 1, []);
		return component.render(80).map(stripTerminalSequences);
	};

	const thinking = { type: "thinking", thinking: "secret reasoning" };
	const text = { type: "text", text: "Here is the answer." };

	const withoutThinking = draw(text);
	const withThinking = draw(thinking, text);

	assert.ok(!withThinking.some((line) => line.includes("Thinking...")));
	assert.deepEqual(withThinking, withoutThinking);
});

test("ctrl+t still reveals the thinking block under the empty label", { skip }, () => {
	const message = {
		role: "assistant",
		content: [
			{ type: "thinking", thinking: "secret reasoning" },
			{ type: "text", text: "Here is the answer." },
		],
	};
	const component = new AssistantMessageComponent(message, false, undefined, "", 1, []);
	const lines = component.render(80).map(stripTerminalSequences);

	assert.ok(lines.some((line) => line.includes("secret reasoning")));
});
