import { existsSync } from "node:fs";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";

export default function rexRestore(pi: ExtensionAPI) {
  let lastRecorded: string | undefined;
  let warned = false;

  function warn(ctx: ExtensionContext) {
    if (warned) return;
    warned = true;
    const message =
      "rex-restore could not record this Pi session. Check REX_RESTORE_BIN and the rex-restore CLI.";
    if (ctx.hasUI) {
      ctx.ui.notify(message, "warning");
    } else {
      console.error(message);
    }
  }

  async function record(ctx: ExtensionContext, starting: boolean) {
    if (!process.env.REX_RESTORE_TOKEN || !process.env.REX_BLOCK) return;
    const file = ctx.sessionManager.getSessionFile();
    const pending = file ? !existsSync(file) : false;
    if (!starting && pending) return;
    const identity = JSON.stringify([file ?? null, ctx.cwd, pending]);
    if (!starting && identity === lastRecorded) return;

    // An ephemeral session must invalidate the previous session's restore target.
    const args = file
      ? ["record", "--program", "pi", "--session", file, "--cwd", ctx.cwd]
      : ["forget"];
    if (pending) args.push("--pending");

    // A failed update must not leave the previous identity deduplicated.
    lastRecorded = undefined;
    try {
      const result = await pi.exec(process.env.REX_RESTORE_BIN || "rex-restore", args, {
        cwd: ctx.cwd,
        timeout: 2000,
        maxBuffer: 16384,
      });
      if (result.code !== 0 || result.killed || result.truncated) {
        warn(ctx);
        return;
      }
      lastRecorded = identity;
    } catch {
      warn(ctx);
    }
  }

  pi.on("session_start", async (_event, ctx) => {
    await record(ctx, true);
  });
  pi.on("agent_end", async (_event, ctx) => {
    // Pi emits message_end before saving that message. agent_end runs afterward.
    await record(ctx, false);
  });
}
