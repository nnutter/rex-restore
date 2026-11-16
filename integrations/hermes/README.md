# Hermes integration

Hermes has a native `on_session_open` shell hook. rex-restore reads its JSON payload from stdin and records the exact session ID, working directory, and non-default profile.
It only records CLI sessions, identified by `extra.platform = "cli"`.

First install the binary and [zsh initialization](../../README.md).
In the active Hermes profile's `config.yaml`, manually merge this entry into the existing `hooks` mapping:

```yaml
hooks:
  on_session_open:
    - command: '/absolute/path/rex-restore hook hermes'
      timeout: 5
```

Replace the placeholder with your installed binary's absolute path.
If that path contains spaces, shell-quote the executable within the command string.
Do not replace unrelated hooks or profile settings.

Hermes requires consent for shell hooks.
Inspect and approve this specific command yourself when Hermes prompts.
Do not auto-accept all hooks, set blanket hook approval, or let an agent approve the hook for you.
If you decline, session capture will not run.

The helper requires inherited `REX_BLOCK` and `REX_RESTORE_TOKEN`; without either it skips capture.
Start Hermes from a newly initialized Rex shell so these values are available.
No Hermes shell wrapper or Python plugin is installed.

When Rex recreates the pane shell, rex-restore launches the saved session in its working directory:

```sh
hermes --resume <session-id>
hermes --profile <profile> --resume <session-id>
```

The second form applies to non-default profiles.
The hook payload's profile is preserved; other original Hermes startup flags are not reconstructed.
A subsequent session-open event updates the saved identity.
Existing sessions opened before hook installation cannot be recovered retroactively.

This integration is based on the installed Hermes hook implementation and automated stdin-payload tests.
Live interactive Hermes recovery has not been tested.
Neither this documentation nor `rex-restore init zsh` modifies your Hermes configuration or approves hooks.
