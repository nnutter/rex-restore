import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

const source = stripTypeScriptTypes(readFileSync(new URL("./index.ts", import.meta.url), "utf8"));
const { default: rexRestore } = await import(
  `data:text/javascript;base64,${Buffer.from(source).toString("base64")}`
);
const success = { stdout: "", stderr: "", code: 0, killed: false, truncated: false };

function fixture(t, execute = async () => success) {
  const dir = mkdtempSync(join(tmpdir(), "rex-pi-"));
  const keys = ["REX_RESTORE_TOKEN", "REX_BLOCK", "REX_RESTORE_BIN", "HOME", "PATH"];
  const original = new Map(keys.map((key) => [key, process.env[key]]));
  t.after(() => {
    for (const [key, value] of original) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    rmSync(dir, { recursive: true, force: true });
  });
  process.env.REX_RESTORE_TOKEN = "test-secret-token";
  process.env.REX_BLOCK = "test-block";
  delete process.env.REX_RESTORE_BIN;
  // Runtime tests must not depend on the host's SDK, helper, or shell setup.
  process.env.HOME = dir;
  process.env.PATH = "";

  const handlers = new Map();
  const calls = [];
  const warnings = [];
  const ctx = {
    cwd: dir,
    hasUI: true,
    sessionManager: { getSessionFile: () => join(dir, "session ; $(not-a-command).jsonl") },
    ui: { notify: (message, type) => warnings.push({ message, type }) },
  };
  rexRestore({
    on(event, handler) {
      handlers.set(event, handler);
    },
    async exec(command, args, options) {
      calls.push({
        command,
        args,
        options,
        token: process.env.REX_RESTORE_TOKEN,
        block: process.env.REX_BLOCK,
      });
      return execute();
    },
  });
  return {
    ctx,
    calls,
    warnings,
    handlers,
    emit: (event, details = {}) => handlers.get(event)(details, ctx),
    save: () => writeFileSync(ctx.sessionManager.getSessionFile(), "{}\n"),
  };
}

for (const key of ["REX_RESTORE_TOKEN", "REX_BLOCK"]) {
  for (const value of [undefined, ""]) {
    test(`skips recording when ${key} is ${value === undefined ? "absent" : "empty"}`, async (t) => {
      const f = fixture(t);
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
      f.save();
      await f.emit("session_start");
      await f.emit("agent_end");
      assert.equal(f.calls.length, 0);
      assert.equal(f.warnings.length, 0);
    });
  }
}

test("records pending identity, promotes after persistence, and deduplicates saved records", async (t) => {
  const f = fixture(t);
  assert.deepEqual([...f.handlers.keys()].sort(), ["agent_end", "session_start"]);
  await f.emit("session_start", { reason: "startup" });
  assert.deepEqual(f.calls[0], {
    command: "rex-restore",
    args: [
      "record",
      "--program",
      "pi",
      "--session",
      f.ctx.sessionManager.getSessionFile(),
      "--cwd",
      f.ctx.cwd,
      "--pending",
    ],
    options: { cwd: f.ctx.cwd, timeout: 2000, maxBuffer: 16384 },
    token: "test-secret-token",
    block: "test-block",
  });
  // The exact argv and options protect separate arguments and the no-shell API.
  // Credentials remain inherited, not copied into arguments or options.
  await f.emit("agent_end");
  assert.equal(f.calls.length, 1);
  f.save();
  await f.emit("agent_end");
  assert.deepEqual(f.calls[1].args, f.calls[0].args.slice(0, -1));
  await f.emit("agent_end");
  assert.equal(f.calls.length, 2);
  assert.equal(f.warnings.length, 0);
});

test("every session start records its current identity, including switches and reloads", async (t) => {
  const f = fixture(t);
  for (const reason of ["startup", "new", "resume", "fork", "reload"]) {
    const file = join(f.ctx.cwd, `${reason}.jsonl`);
    f.ctx.sessionManager.getSessionFile = () => file;
    if (reason === "resume") f.save();
    await f.emit("session_start", { reason });
    assert.equal(f.calls.at(-1).args[4], file);
    assert.equal(f.calls.at(-1).args.includes("--pending"), reason !== "resume");
  }
  await f.emit("session_start", { reason: "reload" });
  assert.equal(f.calls.length, 6);
});

test("ephemeral sessions forget the saved target and allow recording the same saved session again", async (t) => {
  const f = fixture(t);
  const file = f.ctx.sessionManager.getSessionFile();
  f.save();
  await f.emit("session_start");
  const saved = f.calls[0];

  f.ctx.sessionManager.getSessionFile = () => undefined;
  await f.emit("session_start", { reason: "new" });
  assert.deepEqual(f.calls[1], { ...saved, args: ["forget"] });
  await f.emit("agent_end");
  assert.equal(f.calls.length, 2);

  f.ctx.sessionManager.getSessionFile = () => file;
  await f.emit("agent_end");
  assert.deepEqual(f.calls[2], saved);
  await f.emit("agent_end");
  assert.equal(f.calls.length, 3);
  assert.equal(f.warnings.length, 0);
});

for (const [name, fail] of [
  ["nonzero exit", async () => ({ ...success, code: 1 })],
  [
    "rejected execution",
    async () => {
      throw new Error("forget failed");
    },
  ],
]) {
  test(`ephemeral ${name} retries forgetting and warns once`, async (t) => {
    let failing = false;
    const f = fixture(t, () => (failing ? fail() : success));
    const file = f.ctx.sessionManager.getSessionFile();
    f.save();
    await f.emit("session_start");

    failing = true;
    f.ctx.sessionManager.getSessionFile = () => undefined;
    await f.emit("session_start", { reason: "new" });
    await f.emit("agent_end");
    assert.deepEqual(
      f.calls.slice(1).map((call) => call.args),
      [["forget"], ["forget"]],
    );
    assert.equal(f.warnings.length, 1);
    assert.equal(f.warnings[0].type, "warning");

    failing = false;
    await f.emit("agent_end");
    await f.emit("agent_end");
    assert.equal(f.calls.length, 4);
    assert.deepEqual(f.calls[3].args, ["forget"]);
    assert.equal(f.warnings.length, 1);

    f.ctx.sessionManager.getSessionFile = () => file;
    await f.emit("agent_end");
    assert.deepEqual(f.calls[4], f.calls[0]);
  });
}

test("uses the executable override as one executable path", async (t) => {
  const f = fixture(t);
  process.env.REX_RESTORE_BIN = "/helper path/rex-restore ; not-a-shell";
  await f.emit("session_start");
  assert.equal(f.calls[0].command, process.env.REX_RESTORE_BIN);
});

for (const [name, fail] of [
  ["nonzero exit", async () => ({ ...success, code: 1 })],
  [
    "rejected execution",
    async () => {
      throw new Error("test-secret-token test-block");
    },
  ],
  ["terminated execution", async () => ({ ...success, killed: true })],
  ["truncated output", async () => ({ ...success, truncated: true })],
]) {
  test(`${name} warns once, remains nonfatal, and retries until success`, async (t) => {
    let failing = true;
    const f = fixture(t, () => (failing ? fail() : success));
    f.save();
    await f.emit("session_start");
    await f.emit("agent_end");
    assert.equal(f.calls.length, 2);
    assert.equal(f.warnings.length, 1);
    assert.equal(f.warnings[0].type, "warning");
    assert.match(f.warnings[0].message, /rex-restore.*could not record/);
    assert.doesNotMatch(f.warnings[0].message, /test-secret-token|test-block/);
    failing = false;
    await f.emit("agent_end");
    await f.emit("agent_end");
    assert.equal(f.calls.length, 3);
    assert.equal(f.warnings.length, 1);
  });
}

test("warns on stderr rather than using UI when no UI is available", async (t) => {
  const f = fixture(t, async () => ({ ...success, code: 1 }));
  const error = t.mock.method(console, "error", () => {});
  f.ctx.hasUI = false;
  f.save();
  await f.emit("session_start");
  await f.emit("agent_end");
  assert.equal(f.warnings.length, 0);
  assert.equal(error.mock.callCount(), 1);
  assert.match(error.mock.calls[0].arguments[0], /rex-restore.*could not record/);
});

test("session_start awaits recording instead of detaching the helper", async (t) => {
  let finish;
  const pending = new Promise((resolve) => {
    finish = resolve;
  });
  const f = fixture(t, () => pending);
  let settled = false;
  const event = f.emit("session_start").then(() => {
    settled = true;
  });
  await Promise.resolve();
  assert.equal(f.calls.length, 1);
  assert.equal(settled, false);
  finish(success);
  await event;
  assert.equal(settled, true);
});
