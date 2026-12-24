# artel (CLI)

`artel` — the user-facing CLI for the artel harness. Single static Go binary, stdlib only.

## Commands

| Command | What it does |
| --- | --- |
| `artel login [--server-url <url>] [--name <name>]` | Browser OAuth flow (dynamic client registration → `/authorize` consent → localhost callback → PKCE `/token` exchange, same flow Kimi Code uses). Warns and asks before replacing an existing token for a server. |
| `artel logout [--server <url>]` | Removes the stored token. |
| `artel whoami [--server <url>]` | Validates the token against `/mcp`. |
| `artel server list` / `artel server set --default <name>` | Multi-server management; `*` marks the default. `<name>` may be the server key or its URL; `artel server default <name>` is an alias. |
| `artel harness list [--server <url>]` | Lists Harness setups in the key's vault (scans `.harness/*/setup`). |
| `artel harness install <name> [--server <url>] [--yes]` | Calls MCP `get_harness_download_link`, downloads the setup ZIP, previews changes, then installs natively: payload files are stored in `~/.artel/harness/<server>/<name>/payload/` and symlinked into `$HOME`, `kimi-hooks.toml` is merged into `~/.kimi-code/config.toml`, and both replaced targets and unrelated files under `.agents/{profiles,skills,configs}` and `.kimi-code/hooks` are moved into `~/.artel/harness/.archives/<timestamp>-<name>/` (machine-local `.agents/.machine-facts/` files not managed by the harness are left in place). `--yes` applies the preview without prompting. Records `<name>` as the server's default harness. |
| `artel harness pull [name] [--server <url>] [--force]` | Fetches the setup composition + every mapped file from the vault and writes them to their local targets (updating the payload in place when symlinked, regenerating the agents file from block sources). Refuses to overwrite local changes made since the last sync unless `--force` (backs up first). |
| `artel harness push [name] [--server <url>] [--force]` | Uploads local files + the setup document back to the vault. Refuses to overwrite vault changes that were never pulled — run `pull` first or use `--force`. |
| `artel harness sync [name] [--take-local \| --take-vault]` | Three-way status per file (in-sync / local-only / vault-only / conflict / missing) against the last-synced hashes in `~/.artel/harness/<server>/<name>/state.json`; the flags resolve non-clean files. |

When `[name]` is omitted from `pull`/`push`/`sync`, the CLI uses the harness recorded for the resolved server in `settings.json` (falling back to `default_server`). Sync state — the setup JSON (`setup.json`), unpacked `payload/`, and per-file sha256 bases (`state.json`) — lives under `~/.artel/harness/<server>/<setup>/`. `harness install` records the same state, so `push`/`sync` work right after an install.
| `artel mcp list [--server <name>] [--tool <name>]` | Generic JSON-RPC `tools/list` pass-through: prints raw `result` JSON (`tools` with `name`, `description`, `inputSchema`). With `--tool`, prints just that tool's entry (or exits 1 if absent from `tools/list`). No per-tool wrappers. |
| `artel mcp call <tool> [json_args] [--server <name>]` | Generic JSON-RPC `tools/call` pass-through: takes arguments from `json_args`, else piped stdin, else `{}`; prints raw `result` JSON (`content` + `structuredContent`) to stdout. On JSON-RPC error or `isError: true` prints details to stderr and exits 1. Non-favorite tools omitted from `tools/list` still work by name; discover their schemas via `artel mcp call list_connection_tools '{"connection":"trello"}'`. |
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
    "artel.redsock.ru": {"url": "https://artel.redsock.ru", "token": "...", "harness": "slim"}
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

## Browser containers

`artel browser create my-browser --window-size 1280x720` starts a persistent Firefox container. BiDi is enabled by default; `--remote-debugging` remains accepted. noVNC uses HTTPS by default with a self-signed certificate (`SECURE_CONNECTION=1`); custom certificates may be placed in `/config/certs`. Use `--http` for HTTP, and `--viewer browser|vnc` or `--open` to open a viewer. `artel browser help` provides a guide for agents. `artel browser get my-browser --json` reports `vnc_url`, `vnc_password`, `no_vnc_url`, and `bidi_url`.

```sh
artel browser open my-browser https://example.com
artel browser eval my-browser --js 'document.title'
artel browser screenshot my-browser --out capture.png --crop 0,0,400,300 --scale 0.5
printf 'Привет' | artel browser clipboard set my-browser
artel browser clipboard get my-browser
```

Clipboard get/set transfers UTF-8 through the container independently of secure contexts and the browser Clipboard API, including when using a remote Docker context over SSH. Classic VNC cut-text uses Latin-1, which can turn Cyrillic into question marks or mojibake. `navigator.clipboard` can fail with `NotAllowedError` without user activation. noVNC's Sync with Host Clipboard requires HTTPS or localhost and browser Clipboard permission; noVNC disables synchronization when permission is denied.

For remote or datacenter access from a Mac, use an HTTPS URL for a secure context: configure a TLS reverse proxy with WebSocket upgrades and `WEB_AUTHENTICATION=1`, or use Tailscale Serve. Alternatively, forward the noVNC port with `ssh -N -L 5800:127.0.0.1:5800 user@host` and open `http(s)://localhost:5800`; SSH `-J` also works. Forward VNC with `-L 5900:127.0.0.1:5900` for a native client; classic VNC cut-text is ASCII-only in practice and does not use the Clipboard API. Use the actual host ports reported by `get` in these forwarding commands.
