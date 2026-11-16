# rex-restore

## Install

With [mise][]:

```sh
mise use -g github:nnutter/rex-restore@latest
```

Or with Go:

```sh
go install github.com/nnutter/rex-restore/cmd/rex-restore@latest
```

## Zsh hook

Add to `~/.zshrc`, then open a new Rex shell:

```zsh
eval "$(rex-restore init zsh)"
```

## Hermes hook

*Hermes gateway pane-context forwarding is not yet implemented; this hook alone is insufficient for reliable restoration.*

Merge into the active Hermes profile's `config.yaml`, replace the executable path, and approve this specific hook when prompted:

```sh
hermes config set hooks.on_session_open.command "$(which rex-restore) hook hermes"
hermes config set hooks.on_session_open.timeout 5
```

## Pi extension

```sh
pi install git:github.com/nnutter/rex-restore
```

[mise]: https://mise.jdx.dev/

## Configuration

Minimal example (`$XDG_CONFIG_HOME/rex-restore/config.toml`, or `~/.config/rex-restore/config.toml`):

```toml
include = ["pi", "nvim"]
exclude = ["helix"]
```

Omitting `include` enables the defaults (`pi`, `hermes`, `nvim`, `helix`).
`exclude` always wins.
