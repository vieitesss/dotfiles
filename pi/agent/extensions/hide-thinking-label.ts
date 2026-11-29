/**
 * The "Thinking..." placeholder is gone: with `hideThinkingBlock` on, a hidden
 * thinking block draws nothing at all, and ctrl+t still reveals the reasoning.
 * An empty label sticks because pi only swaps in its default when the label is
 * `undefined`, and `updateContent` skips a hidden run whose label is blank.
 */
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI) {
	pi.on("session_start", async (_event, ctx) => {
		ctx.ui.setHiddenThinkingLabel("");
	});
}
