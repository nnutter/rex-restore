# Pi integration

This directory is the extension, with `index.ts` as its entry point.
Load the directory as a Pi extension, for example:

```sh
pi -e /absolute/path/to/rex-restore/integrations/pi/rex-restore
```

For automatic loading, copy the `rex-restore/` directory into `~/.pi/agent/extensions/`.
Use automatic loading for ongoing recovery.
A one-off `-e` option is not included in the restored Pi command.
The extension uses the Pi extension API documented by Pi 1.5.2.

The launcher must provide both `REX_RESTORE_TOKEN` and `REX_BLOCK`.
Without either variable, the extension does nothing.
The helper inherits those variables; the extension never passes them as arguments.
Set `REX_RESTORE_BIN` to select a helper executable, otherwise Pi resolves `rex-restore` through its inherited `PATH`.

Every file-backed `session_start`, including new sessions, resume, fork, and reload, awaits:

```sh
rex-restore record --program pi --session /absolute/session.jsonl --cwd /session/cwd
```

A fresh session can have a file path before Pi creates the file.
The extension adds `--pending` until that file exists.
It then records without `--pending` on `agent_end`.
Successful records are deduplicated between starts; failures are retried on subsequent `agent_end` events once the file exists.
Ephemeral sessions have no session file.
Their `session_start` awaits `rex-restore forget` to clear any previous restore target rather than leave a stale session saved.
A successful clear is deduplicated on `agent_end`; a failed clear retries there and uses the same once-per-instance warning as a failed record.
Returning to a file-backed session records it again, even if it has the same identity as the session before the clear.

The command runs without a shell, with a two-second timeout and a 16 KiB combined output limit.
Failures do not interrupt the session.
They produce one warning per extension instance, through Pi's UI when available or stderr otherwise.
A session switch or reload creates a fresh instance.
No shutdown hook clears the saved record.

## Shared test harness contract

Import the default factory and supply this structural Pi stub.
Type-only SDK imports disappear when TypeScript is stripped.
No Pi package or running Pi process is needed for a runtime test.

```ts
type Context = {
  cwd: string;
  hasUI: boolean;
  sessionManager: { getSessionFile(): string | undefined };
  ui: { notify(message: string, type: "warning"): void };
};
type Handler = (event: unknown, ctx: Context) => Promise<void>;
type Result = {
  stdout: string;
  stderr: string;
  code: number;
  killed: boolean;
  truncated: boolean;
};
type PiStub = {
  on(event: "session_start" | "agent_end", handler: Handler): void;
  exec(
    command: string,
    args: string[],
    options: { cwd: string; timeout: number; maxBuffer: number },
  ): Promise<Result>;
};
```

Capture handlers through `on`, invoke them with a temporary absolute session path, and record `exec` calls.
Use a real temporary file to move from pending to saved.
Restore environment variables and stderr interception after each test.
Since this is only a structural runtime stub, a TypeScript test importing the real SDK types may need a cast at the factory call.

Run the persisted behavior harness with:

```sh
node --test integrations/pi/rex-restore/*.test.mjs
```

It uses `node:test` and `node:module`'s `stripTypeScriptTypes`, and supplies the stub above rather than loading an installed SDK.
Tests cover credential gates, separate argv values with shell characters, pending-to-saved promotion, repeated starts, deduplication, helper override, ephemeral sessions, bounded execution options, awaiting execution, and failure retries with one warning.
Fixtures use an empty `PATH` and a temporary `HOME`.

For a separate real SDK typecheck, use `@earendil-works/pi-coding-agent@1.5.2`, not the former `@mariozechner` scope.
The installed Pi binary reports `1.5.2`; the following npm registry query confirms the published matching package and its `./dist/index.d.ts` type entry:

```sh
npm view @earendil-works/pi-coding-agent@1.5.2 name version types exports --json
```

Root dependency and TypeScript configuration are managed separately from this integration.
The stub tests do not replace that SDK typecheck.
