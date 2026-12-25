import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, test } from "node:test";

import extension from "../pi/agent/extensions/bounded-reads.ts";

const root = mkdtempSync(join(tmpdir(), "bounded-reads-"));
after(() => rmSync(root, { recursive: true, force: true }));
const lines = (n) => Array.from({ length: n }, (_, i) => `line ${i + 1}\n`).join("");
mkdirSync(join(root, "src"));
mkdirSync(join(root, ".agents/briefs"), { recursive: true });
mkdirSync(join(root, "skills/tdd"), { recursive: true });
writeFileSync(join(root, "src/big.ts"), lines(300));
writeFileSync(join(root, "src/edge.ts"), lines(80));
writeFileSync(join(root, "src/over.ts"), lines(81));
writeFileSync(join(root, ".agents/briefs/b.md"), lines(300));
writeFileSync(join(root, "skills/tdd/SKILL.md"), lines(300));
writeFileSync(join(root, "AGENTS.md"), lines(300));
writeFileSync(join(root, "image.png"), `\0${lines(300)}`);

/** The extension's tool_call handler as pi would hold it, or undefined when it registers none. */
const load = (manager) => {
	const saved = process.env.RECADO_MANAGER;
	if (manager) process.env.RECADO_MANAGER = "recado://local/test";
	else delete process.env.RECADO_MANAGER;
	let handler;
	extension({ on: (_name, given) => (handler = given) });
	if (saved === undefined) delete process.env.RECADO_MANAGER;
	else process.env.RECADO_MANAGER = saved;
	return handler;
};
const handler = load(true);
const call = (toolName, input, extra = {}) => handler({ toolName, input, ...extra }, { cwd: root });

const blocked = [
	["cat src/big.ts", 300],
	["cat src/over.ts", 81],
	["nl -ba src/big.ts", 300],
	["sed -n '1,260p' src/big.ts", 260],
	['sed -n "200,$p" src/big.ts', 101],
	["sed -n -e '1,50p;100,150p' src/big.ts", 101],
	["sed -n '1,60p' src/big.ts && sed -n '61,120p' src/big.ts; sed -n '121,180p' src/big.ts", 60],
	[`cd ${"src"} && echo '===' && cat big.ts`, 300],
	["cat src/big.ts | head -100", 100],
	["cat src/big.ts 2>/dev/null", 300],
	["cat src/big.ts 2>&1", 300],
	["head -n 200 src/big.ts", 200],
	["tail -n +50 src/big.ts", 251],
	["nl -ba src/big.ts | sed -n '1,120p'", 120],
	["if true; then cat src/big.ts; fi", 300],
	["cat > out.ts <<'EOF'\nit's\nEOF\ncat src/big.ts", 300],
];
for (const [command, count] of blocked)
	test(`blocks: ${command}`, async () => {
		const result = await call("bash", { command });
		assert.equal(result?.block, true);
		assert.match(result.reason, new RegExp(`\\b${count} lines of `));
	});

const allowed = [
	"cat src/edge.ts",
	"sed -n '40,110p' src/big.ts",
	"sed -n '290,900p' src/big.ts",
	"cat src/big.ts | grep 'line 7'",
	"cat src/big.ts | head -20",
	"cat src/big.ts > copy.ts",
	"cat > new.ts <<'EOF'\ncat src/big.ts\nEOF",
	"n=$(cat src/big.ts)",
	"echo 'cat src/big.ts'",
	"sed -i 's/a/b/' src/big.ts",
	"rg -n 'line' src/big.ts",
	"cat missing.ts",
	"cat skills/tdd/SKILL.md .agents/briefs/b.md AGENTS.md",
	"# cat src/big.ts",
];
for (const command of allowed)
	test(`allows: ${command}`, async () => {
		assert.equal(await call("bash", { command }), undefined);
	});

test("limits the read tool by the lines it would print", async () => {
	assert.equal((await call("read", { path: "src/big.ts" }))?.block, true);
	assert.equal((await call("read", { path: "src/big.ts", offset: 10, limit: 130 }))?.block, true);
	assert.equal(await call("read", { path: "src/big.ts", offset: 10, limit: 80 }), undefined);
	assert.equal(await call("read", { path: "src/big.ts", offset: 250 }), undefined);
	assert.equal(await call("read", { path: "src/edge.ts" }), undefined);
	assert.equal(await call("read", { path: join(root, "skills/tdd/SKILL.md") }), undefined);
	assert.equal(await call("read", { path: "image.png" }), undefined);
});

test("leaves other tools and codemode's own calls alone", async () => {
	assert.equal(await call("write", { path: "src/big.ts", content: "" }), undefined);
	assert.equal(await call("read", { path: "src/big.ts" }, { parentToolCallId: "p" }), undefined);
});

test("does nothing in a session recado did not launch", () => {
	assert.equal(load(false), undefined);
});
