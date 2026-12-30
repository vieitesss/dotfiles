// recado-shim: "13"
import { execFile, type ExecFileException } from "node:child_process";
import * as fs from "node:fs";
import * as net from "node:net";
import * as os from "node:os";
import * as path from "node:path";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";

const hookTimeout = 5_000;
const rememberedIDs = 1_000;
// An input extension that rewrites a message's first line hides that Pi took it,
// so one message is handed over again only this often.
const handBacks = 3;

function stateDir(): string {
	if (process.env.RECADO_STATE_DIR) return process.env.RECADO_STATE_DIR;
	const base = process.env.XDG_STATE_HOME || path.join(os.homedir(), ".local", "state");
	return path.join(base, "recado");
}

// ownedDir creates a directory recado owns and keeps it at 0700: Node ignores
// the mode of a directory that already exists, so the mode is set again after
// the mkdir.
function ownedDir(dir: string): void {
	fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
	fs.chmodSync(dir, 0o700);
}

// launcherAddr is RECADO_ADDR as the launcher set it, before this extension
// writes a session id. Beside RECADO_HARNESS, even "pi", it was exported by the
// parent session that spawned Pi. Shutdown restores both before /reload
// reevaluates the extension, so this session's own pair reads as neither. An
// empty RECADO_ADDR is unset, as agentID treats it.
const startHarness = process.env.RECADO_HARNESS;
const launcherAddr = startHarness ? undefined : process.env.RECADO_ADDR || undefined;

function agentID(ctx: ExtensionContext): string {
	if (launcherAddr) return launcherAddr.slice(launcherAddr.lastIndexOf("/") + 1);
	const raw = ctx.sessionManager.getSessionId() || `pi-${process.pid}`;
	const id = raw.toLowerCase().replace(/[^a-z0-9._-]+/g, "-").replace(/^[^a-z0-9]+/, "");
	return id || `pi-${process.pid}`;
}

function hookFailure(err: ExecFileException, stderr: string): string {
	if (err.code === "ENOENT") return "recado is not on PATH";
	if (err.killed) return `recado did not answer within ${hookTimeout}ms`;
	return stderr.trim() || err.message;
}

type pending = { id?: string; text: string };

function hook(event: string, sock?: string, model?: string, message?: string, extraEnv?: Record<string, string>): Promise<pending[]> {
	const args = ["hook", "pi", event, "--json"];
	if (sock) args.push("--endpoint", sock);
	if (model) args.push("--model", model);
	if (message) args.push("--message", message);
	if (launcherAddr !== undefined) args.push("--launched");
	// The child may push a backlog to this very socket while draining. Keep
	// the event loop free to acknowledge it before the child can exit.
	const env = { ...process.env, RECADO_PI_REPORTS_READ: "1", ...extraEnv };
	return new Promise((resolve, reject) => {
		execFile("recado", args, { encoding: "utf8", timeout: hookTimeout, env }, (err, stdout, stderr) => {
			if (err) return reject(new Error(hookFailure(err, stderr)));
			try {
				resolve(JSON.parse(stdout).pending ?? []);
			} catch (parseErr) {
				reject(new Error(`recado gave an unusable response: ${parseErr}`));
			}
		});
	});
}

type reply = (ok: boolean, err?: string) => void;
type waiting = { id?: string; text: string; handedOver: boolean; replies: reply[]; again?: number };
// seen: a user message has held the first line, at least as part of a line.
// aged: a run has started since Pi was given the message.
type submittedMessage = { text: string; taken: boolean; seen: boolean; aged: boolean; again: number };

export default function (pi: ExtensionAPI) {
	let sock = "";
	let server: net.Server | undefined;
	let running = false;
	let openPrompts = 0;
	const queued: waiting[] = [];
	const submitted = new Map<string, submittedMessage>();
	const pendingRead = new Set<string>();

	// recado sends a message again when it gives up on the acknowledgement, in
	// another push or in a hook's pending list. A repeat joins the copy still
	// waiting and shares its outcome; one already handed to Pi is only
	// acknowledged. Each id keeps its text so message_start can tell which
	// recado message Pi took into the run.
	function enqueue({ id, text }: pending, answer?: reply) {
		if (id && submitted.has(id)) return answer?.(true);
		let msg = id ? queued.find((msg) => msg.id === id) : undefined;
		if (!msg) queued.push((msg = { id, text, handedOver: false, replies: [] }));
		if (answer) msg.replies.push(answer);
		else msg.handedOver = true;
	}

	// flush refuses when Pi is busy outside a run (such as manual compaction)
	// or has no usable model. Pi's extension API returns void and swallows
	// asynchronous errors, so it cannot confirm admission beyond these checks.
	// Refused pushes return to recado's store; messages a hook handed over have
	// no owner to return to and stay queued for the next event.
	function flush(ctx: ExtensionContext) {
		while (queued.length > 0) {
			const msg = queued[0];
			try {
				const idle = ctx.isIdle();
				if (!idle && !running) throw new Error("the session is busy outside a turn");
				if (idle && !ctx.model) throw new Error("the session has no model");
				if (idle && ctx.model && typeof ctx.modelRegistry.hasConfiguredAuth === "function" &&
					!ctx.modelRegistry.hasConfiguredAuth(ctx.model)) throw new Error("the session has no configured model authentication");
				pi.sendUserMessage(msg.text, { deliverAs: "steer" });
			} catch (err) {
				const reason = String(err);
				const refused = queued.splice(0);
				queued.push(...refused.filter((msg) => msg.handedOver));
				for (const msg of refused) for (const answer of msg.replies.splice(0)) answer(false, reason);
				return;
			}
			queued.shift();
			if (msg.id) {
				submitted.set(msg.id, { text: msg.text, taken: false, seen: false, aged: false, again: msg.again ?? 0 });
				if (submitted.size > rememberedIDs) submitted.delete(submitted.keys().next().value!);
			}
			for (const answer of msg.replies) answer(true);
		}
	}

	function messageText(content: unknown): string {
		if (typeof content === "string") return content;
		if (!Array.isArray(content)) return "";
		return content
			.filter((part) => part && typeof part === "object" && part.type === "text" && typeof part.text === "string")
			.map((part) => part.text)
			.join("");
	}

	// Pi takes a pushed message when its first line appears as a whole line in
	// a user message: Pi joins restored messages with a blank line, the owner
	// may type around them, and an input extension may add lines.
	function tookMessages(message: { role?: string; content?: unknown } | undefined): string[] {
		if (message?.role !== "user") return [];
		const text = messageText(message.content);
		const lines = new Set(text.split("\n"));
		const took: string[] = [];
		for (const [id, sent] of submitted) {
			const first = sent.text.split("\n")[0];
			if (text.includes(first)) sent.seen = true;
			if (!sent.taken && first && lines.has(first)) {
				sent.taken = true;
				took.push(id);
			}
		}
		return took;
	}

	// Escape moves the messages waiting inside Pi to the editor, where the owner
	// may clear them. One that Pi no longer has anywhere is queued again.
	function handBack(ctx: ExtensionContext) {
		// Outside its TUI Pi reports an empty editor whatever the owner holds.
		if (ctx.mode && ctx.mode !== "tui") return;
		if (typeof ctx.ui.getEditorText !== "function" || typeof ctx.hasPendingMessages !== "function") return;
		// Pi does not say which messages wait, so any one of them holds all back.
		if (ctx.hasPendingMessages()) return;
		const editor = ctx.ui.getEditorText();
		for (const [id, sent] of submitted) {
			if (!sent.aged || sent.seen || sent.again >= handBacks) continue;
			if (editor.includes(sent.text.split("\n")[0])) continue;
			submitted.delete(id);
			queued.push({ id, text: sent.text, handedOver: true, replies: [], again: sent.again + 1 });
		}
	}

	async function reportRead(id: string) {
		try {
			await hook("message-read", sock, undefined, id);
		} catch {
			// An older recado does not know this event. The message stays queued and
			// is delivered again rather than lost.
		}
	}

	async function report(ctx: ExtensionContext, event: string, endpoint?: string, reason?: string) {
		const model = ctx.model && typeof ctx.model.id === "string" ? ctx.model.id : undefined;
		const extra = reason ? { RECADO_PI_SESSION_REASON: reason } : undefined;
		try {
			for (const msg of await hook(event, endpoint, model, undefined, extra)) enqueue(msg);
		} catch (err) {
			ctx.ui.notify(`recado: hook ${event} failed: ${(err as Error).message}`, "error");
		}
		flush(ctx);
	}

	pi.on("session_start", async (event, ctx) => {
		openPrompts = 0;
		pendingRead.clear();
		queued.length = 0;
		submitted.clear();
		process.env.RECADO_ADDR = agentID(ctx);
		process.env.RECADO_HARNESS = "pi";
		const dir = path.join(stateDir(), "run");
		try {
			ownedDir(dir);
		} catch (err) {
			ctx.ui.notify(`recado: cannot keep ${dir} at 0700: ${err}`, "error");
		}
		sock = path.join(dir, `pi-${process.pid}.sock`);
		try {
			fs.unlinkSync(sock);
		} catch {}
		server = net.createServer((conn) => {
			conn.on("error", () => {});
			conn.setEncoding("utf8");
			let buf = "";
			conn.on("data", (chunk) => {
				buf += chunk;
				let nl: number;
				while ((nl = buf.indexOf("\n")) >= 0) {
					const line = buf.slice(0, nl);
					buf = buf.slice(nl + 1);
					if (!line.trim()) continue;
					let id: unknown;
					let text: unknown;
					try {
						({ id, text } = JSON.parse(line));
					} catch {
						text = undefined;
					}
					if (typeof text !== "string") {
						conn.end(JSON.stringify({ ok: false, error: "not a recado message" }) + "\n");
						continue;
					}
					enqueue({ id: typeof id === "string" ? id : undefined, text }, (ok, err) =>
						conn.end(JSON.stringify(ok ? { ok: true } : { ok: false, error: err ?? "refused" }) + "\n"),
					);
				}
				flush(ctx);
			});
		});
		try {
			await new Promise<void>((resolve, reject) => {
				server!.on("error", reject);
				server!.listen(sock, resolve);
			});
			fs.chmodSync(sock, 0o600);
		} catch (err) {
			ctx.ui.notify(`recado: cannot listen on ${sock}: ${err}`, "error");
			return;
		}
		const reason = typeof event?.reason === "string" ? event.reason : undefined;
		await report(ctx, "session-start", sock, reason);
	});

	pi.on("agent_start", (_event, ctx) => {
		running = true;
		openPrompts = 0;
		for (const sent of submitted.values()) sent.aged = true;
		return report(ctx, "turn-start", sock);
	});
	pi.on("agent_end", async (_event, ctx) => {
		try {
			handBack(ctx);
			await report(ctx, "turn-end", sock);
		} finally {
			running = false;
			openPrompts = 0;
		}
	});
	pi.on("message_start", (event) => {
		for (const id of tookMessages(event.message)) pendingRead.add(id);
	});
	pi.on("message_end", async (event) => {
		const message = event.message as { role?: string; stopReason?: string } | undefined;
		if (message?.role !== "assistant") return;
		if (message.stopReason === "aborted" || message.stopReason === "error") return;
		const ids = [...pendingRead];
		pendingRead.clear();
		await Promise.all(ids.map(reportRead));
	});
	pi.on("ui_prompt_start", (_event, ctx) => {
		if (!running) return;
		openPrompts++;
		if (openPrompts === 1) return report(ctx, "asking", sock);
	});
	pi.on("ui_prompt_end", (_event, ctx) => {
		if (openPrompts === 0) return;
		openPrompts--;
		if (openPrompts > 0) return;
		return report(ctx, "resumed", sock);
	});

	pi.on("session_shutdown", () => {
		openPrompts = 0;
		pendingRead.clear();
		queued.length = 0;
		submitted.clear();
		if (launcherAddr === undefined) delete process.env.RECADO_ADDR;
		else process.env.RECADO_ADDR = launcherAddr;
		if (startHarness === undefined) delete process.env.RECADO_HARNESS;
		else process.env.RECADO_HARNESS = startHarness;
		server?.close();
		server = undefined;
		try {
			fs.unlinkSync(sock);
		} catch {}
	});
}
