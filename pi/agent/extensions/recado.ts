// recado-shim: "9"
import { execFile, type ExecFileException } from "node:child_process";
import * as fs from "node:fs";
import * as net from "node:net";
import * as os from "node:os";
import * as path from "node:path";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";

const hookTimeout = 5_000;
const rememberedIDs = 1_000;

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

function hook(event: string, sock?: string, model?: string): Promise<pending[]> {
	const args = ["hook", "pi", event, "--json"];
	if (sock) args.push("--endpoint", sock);
	if (model) args.push("--model", model);
	if (launcherAddr !== undefined) args.push("--launched");
	// The child may push a backlog to this very socket while draining. Keep
	// the event loop free to acknowledge it before the child can exit.
	return new Promise((resolve, reject) => {
		execFile("recado", args, { encoding: "utf8", timeout: hookTimeout }, (err, stdout, stderr) => {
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
type waiting = { id?: string; text: string; handedOver: boolean; replies: reply[] };

export default function (pi: ExtensionAPI) {
	let sock = "";
	let server: net.Server | undefined;
	let running = false;
	let openPrompts = 0;
	const queued: waiting[] = [];
	const submitted = new Set<string>();

	// recado sends a message again when it gives up on the acknowledgement, in
	// another push or in a hook's pending list. A repeat joins the copy still
	// waiting and shares its outcome; one Pi already took is only acknowledged.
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
			if (msg.id) submitted.add(msg.id);
			if (submitted.size > rememberedIDs) submitted.delete(submitted.values().next().value!);
			for (const answer of msg.replies) answer(true);
		}
	}

	async function report(ctx: ExtensionContext, event: string, endpoint?: string) {
		const model = ctx.model && typeof ctx.model.id === "string" ? ctx.model.id : undefined;
		try {
			for (const msg of await hook(event, endpoint, model)) enqueue(msg);
		} catch (err) {
			ctx.ui.notify(`recado: hook ${event} failed: ${(err as Error).message}`, "error");
		}
		flush(ctx);
	}

	pi.on("session_start", async (_event, ctx) => {
		openPrompts = 0;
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
		await report(ctx, "session-start", sock);
	});

	pi.on("agent_start", (_event, ctx) => {
		running = true;
		openPrompts = 0;
		return report(ctx, "turn-start", sock);
	});
	pi.on("agent_end", async (_event, ctx) => {
		try {
			await report(ctx, "turn-end", sock);
		} finally {
			running = false;
			openPrompts = 0;
		}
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
