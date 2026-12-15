# artel (CLI)

`artel` — the user-facing CLI for the artel harness. Single static Go binary, stdlib only.

## Commands

| Command | What it does |
| --- | --- |
| `artel login [--server-url <url>] [--name <name>]` | Browser OAuth flow (dynamic client registration → `/authorize` consent → localhost callback → PKCE `/token` exchange, same flow Kimi Code uses). Warns and asks before replacing an existing token for a server. |
| `artel logout [--server <url>]` | Removes the stored token. |
| `artel whoami [--server <url>]` | Validates the token against `/mcp`. |
| `artel server list` / `artel server default <url>` | Multi-server management; `*` marks the default. |
| `artel harness list [--server <url>]` | Lists Harness setups in the key's vault (scans `.harness/*/setup`). |
| `artel harness install <name> [--server <url>] [--yes]` | Calls MCP `get_harness_download_link`, downloads the setup ZIP, previews changes, then installs natively (manifest validation, sha256 checks, backups under `~/.agents/backups`, atomic writes, `kimi-hooks.toml` merging into `~/.kimi-code/config.toml`) — no `install.py` involved. |
| `artel version` | Print version (injected via ldflags by goreleaser). |

## Release

Pushing a `v*` tag runs tests + goreleaser via GitHub Actions (`.github/workflows/release.yml`),
publishing darwin/linux/windows × amd64/arm64 archives and checksums to the GitHub release.

## Config

`~/.artel/settings.json`, mode 0600:

```json
{
  "default_server": "artel.redsock.ru",
  "servers": {
    "artel.redsock.ru": {"url": "https://artel.redsock.ru", "token": "..."}
  }
}
```

## Build

```sh
go build -o artel .
```

## Status

Functional: login (browser OAuth), multi-server management, whoami/logout,
`harness list`, and `harness install` (native, no python).
Missing: Linux/Windows browser open, shell completion, Homebrew scoop packaging,
version pinning of the server API.
