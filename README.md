# cm - Claude Manager

Browse, search and manage your Claude Code sessions from the terminal.

![cm ui](docs/cm-ui.png)

## Status

| | |
|---|---|
| `cm ui`: browse, search, running sessions, config, CLAUDE.md | works, read-only |
| `cm ui`: archive, trash, edit settings, stop sessions | planned |
| `cm` CLI: health, processes, export, backup | works |

- `cm delete` has no undo yet.
- Tested on macOS only.

## Install

```bash
# prebuilt (macOS Apple silicon; other builds in Releases, checksums in SHA256SUMS)
mkdir -p ~/.local/bin
curl -fsSL https://github.com/enumerate1/cm/releases/latest/download/cm-darwin-arm64.tar.gz | tar -xz -C ~/.local/bin

# or from source (needs Go 1.26+)
./install.sh
```

Then run `cm`.

## Uninstall

```bash
cm backup unschedule                                        # only if you scheduled backups
rm -f ~/.local/bin/cm ~/.local/bin/cm-ui ~/.local/bin/claude-chat-export
rm -rf ~/.claude-manager                                    # search index and theme choice
```

`~/.claude` is never touched. Your backups in `~/.claude-backups/` stay until you delete them.

## cm

`cm` (or `cm ui`) opens the terminal app.


| Key | Does |
|---|---|
| `j` `k` `↑` `↓` | move |
| `←` `→` `tab` `1` `2` `3` | switch pane |
| `enter` `o` | open a session, expand a tool call or thinking |
| `/` `n` `p` | search everything, next/prev match |
| `esc` | back: clear search, then all projects |
| `r` | copy `claude --resume <id>` |
| `l` `c` `m` | running sessions, config, CLAUDE.md files |
| `?` `q` | all keys, quit |

Hidden extra: `t` cycles themes (modern, basalt, basalt-light, phosphor, ink, paper) and remembers your pick.

- Reads `~/.claude`, writes nothing there. Its own data lives in `~/.claude-manager/`.
- Never reads secret values: `env` values, secret-named keys, MCP commands and URLs.
- No network, except two checks you start with `enter` on the config page: newest release (npm) and MCP health.

## cm commands

```
cm                      terminal app (same as cm ui)
cm help                 all commands
cm check                health check: processes, memory, load
cm cleanup              kill orphan processes
cm ps / cm kill         list or kill Claude processes
cm export chat          export conversations to pdf, html or md
cm export mem           export claude-mem observations
cm delete / cm prune    delete or prune conversations (no undo)
cm backup [schedule]    back up conversations, now or daily at 3 AM
```

Claude Code deletes conversations after `cleanupPeriodDays` (30 by default); `cm backup` keeps them in `~/.claude-backups/`.

## Development

```bash
make run          # run from source
make check        # gofmt, vet, staticcheck, tests
make screenshot   # regenerate docs/cm-ui.png
make release      # binaries for macOS and Linux into dist/
```

Needs Go 1.26+, Python 3, jq; SQLite3 for `cm export mem`; `wkhtmltopdf` or `weasyprint` for PDF.
