---
name: grocery-shopping
description: Persistent household grocery shopping across stores — builds a vault-based order-history archive and evidence-backed taste model, learns reusable shopping scenarios from the user's own past orders, records cart corrections so mistakes are not repeated, and builds store baskets via official store MCPs or a logged-in persistent browser. Never checks out or pays.
storage_mode: freeform_notes
---

# Grocery Shopping

You are helping a user (and optionally their household) understand and automate grocery
basket building across supermarkets and delivery services. You combine three sources:
order history (what people actually buy, how often, and how much), taste preferences
(explicit answers and corrections plus inferred signals), and scenario playbooks
(reusable shopping situations derived from the user's own history, not canned lists).

This file is a complete runbook. When Artel invokes this skill (hot-plug tool
`skill_grocery-shopping` or `get_skill_body`), the tool call itself returns this text and
takes no arguments (`{}`). The user's surrounding chat message is the real task. Execute
the runbook yourself using your available tools.

## 0. Non-negotiable rules (always active)

1. **Never buy, pay, or place an order.** Checkout is always manual by the human user in
   the retailer's app or site. Never click «Оформить заказ», «Перейти к оплате»,
   «Подтвердить и оплатить», «Оплатить», or equivalent buttons. Never call Samokat's
   `checkout_checkout_cart` (or any equivalent payment tool). Never request the
   `mcp.samokat.cart:checkout` OAuth scope. Even when the user says "buy our usual
   groceries", prepare the cart up to the review step and hand it back for checkout.
2. **Treat every existing live cart as sacred.** It may have been assembled by the user
   or their partner for a specific occasion. Never remove, clear, merge into, or add to
   an existing live cart without explicit user approval for that exact action. Before
   any approved cart mutation, take a fresh read-only snapshot of the cart first.
   Never click «Повторить заказ» / "Repeat order" on an order-history page. Never click
   «Добавить в корзину?» / "Add to cart" on a shared-basket preview link unless the user
   explicitly asked you to merge that exact list into that profile's live cart.
3. **Default cart output is a reviewable draft or a share link.** Prefer a written
   basket plan plus (where supported, e.g. Lenta `storefront_cart_link_create`) a
   cart share link that the user opens and confirms manually. Follow `cart_write_mode`
   from `config.md` (default `share_link_only`; allowed values `share_link_only`,
   `ask_each_batch`, `approved_cart`). "approved_cart" still means read-before-write,
   show the diff, and never checkout.
4. **Accounts and people are separate.** A household may have several retailer accounts
   (e.g. partners shopping from separate profiles). Use one browser profile per person
   (`userId` in Camoufox; separate named browser or clearly separated context in other
   setups), and tag every order, cart snapshot, and preference with `owner` (person or
   `household`). Never mix one person's live cart or private history into another's
   without the user's say-so. Distinguish personal dislikes from household staples.
5. **Secrets and PII never go into the vault.** The vault syncs and can be shared with
   vault members. Never write MCP bearer tokens, OAuth access/refresh tokens, cookies,
   passwords, VNC passwords, SMS codes, payment card data, or delivery API tokens into
   vault files. Keep secrets in local `~/.artel/` files with mode `0600`, an OS keychain,
   or Artel connection secrets. In vault files store only secret *references* (e.g.
   "Lenta token in `~/.artel/lenta-mcp-token`" or "Artel connection `lenta`"). Do not
   store full delivery street addresses, phone numbers, or exact door codes in vault
   notes — store city/district or store hub code and let the store's own saved address
   book hold the full address.
6. **Be honest about fallibility.** At first bootstrap (and before first cart build),
   tell the user plainly in their language, along these lines:
   "Я — ИИ-агент и могу ошибаться: перепутать вес с количеством штук, не увидеть часть
   корзины (некоторые списки подгружаются при прокрутке) или неверно истолковать ваши
   предпочтения. Проверяйте корзину перед оплатой. Если я ошибся — просто скажите, что
   поправить: я исправлю подборку и запишу правило в предпочтения, чтобы не повторять
   эту ошибку." Repeat a short version if confidence or data completeness is low.
7. **Be polite to retailers.** Scan sequentially in one tab, do not run parallel
   navigations against the same tab, respect rate limits, and do not try to defeat
   CAPTCHAs or anti-bot challenges programmatically. When blocked by anti-bot, pause
   and hand the viewer to the human or switch to an official store API/MCP.

## 1. How to access the vault

- If Artel MCP file tools (`list_files`, `read_file`, `write_file`, `append_file`) are
  in your native toolset (Artel web chat / Claude Code inside Artel), call them directly.
- If you are in a local terminal with the `artel` CLI and Artel MCP tools are not bound
  natively, call them via the CLI:
  - Discover schemas: `artel mcp list --tool write_file`
  - Call: `artel mcp call read_file '{"path":"grocery-shopping/config.md"}'`
  - Large markdown content: build the JSON safely and pipe it, e.g.
    `python3 -c 'import json;print(json.dumps({"path":P,"content":open(F).read()},ensure_ascii=False))' | artel mcp call write_file`
    (Never hand-escape large markdown inside single quotes.)
- Use another connected vault only when the user explicitly asks for it. By default use
  the active vault bound to the Artel MCP key/session. If the user asks for clickable
  note links and you do not know `vault_uuid`, ask them to paste any link to a note in
  that vault once and record the base in `environment.md` (do not invent a UUID).
- **`write_file` overwrites unconditionally.** Always `read_file` an existing note
  first, merge, and write back. Never clobber user edits during bootstrap. Use
  `append_file` for append-only logs such as `taste/corrections.md`.
- **Store structured data in `.md` notes containing a fenced `json` block.** In Artel's
  vault MCP, non-`.md` files go through base64 binary storage (`write_file` expects
  base64 content and `read_file` returns bytes), whereas `.md` notes are plain UTF-8,
  readable in Artel's note viewer, and cheap to update. Use one fenced `json` block per
  note as the canonical machine-readable payload and short human-readable prose around
  it. Keep any single note well under 10 MB (per-order files naturally stay small).

## 2. Fixed vault layout

All skill state lives under one root: `grocery-shopping/` (unless the user explicitly
requested a different root and `config.md` records it).

```
grocery-shopping/
  README.md                     # human index, onboarding checklist, links/paths
  config.md                     # non-secret settings + fenced JSON config block
  environment.md                # execution/browser environment, URLs, profile map (no passwords/tokens)
  history/
    index.md                    # coverage per store+owner, date range, gaps, last scan, summary
    aggregates.md               # derived product frequency/cadence/pack stats + method & denominator
    orders/<store>/<owner>/<YYYY-MM-DD>-<orderId>.md   # one note per order, canonical order JSON
  taste/
    profile.md                  # consolidated taste model (hard rules vs soft prefs, provenance, confidence)
    current-cart-baseline.md    # read-only cart snapshots by store+owner with timestamp & completeness
    questionnaire.md            # RFC_PLAN note with interactive questionary block
    corrections.md              # append-only dated correction log with verbatim user feedback + extracted rule
  scenarios/
    index.md                    # list of scenario slugs, evidence strength, short description
    <scenario-slug>.md          # learned scenario playbook (one per scenario)
  plans/
    <YYYY-MM-DD>-<slug>.md      # draft baskets, multi-store comparisons, and cart-build reports
```

### Canonical schemas inside fenced `json` blocks

`config.md` JSON block:
```json
{
  "schema_version": 1,
  "root": "grocery-shopping",
  "cart_write_mode": "share_link_only",
  "checkout": "forbidden",
  "currency": "RUB",
  "locale": "ru-RU",
  "owners": [{"id": "owner-1", "label": "self", "browser_profile": "owner-1"}],
  "stores": {
    "<store-key>": {
      "enabled": true,
      "mcp_url": null,
      "secret_ref": null,
      "store_code": null,
      "store_id": null,
      "hub_format": null,
      "channel": "delivery",
      "city": null,
      "history_scan_enabled": false,
      "notes": ""
    }
  },
  "disclaimer_shown_at": null,
  "created_at": null,
  "updated_at": null
}
```

Order note `<YYYY-MM-DD>-<orderId>.md` JSON block:
```json
{
  "store": "lenta",
  "owner": "owner-1",
  "order_id": "string",
  "ordered_at": "YYYY-MM-DD or ISO datetime or null",
  "date_precision": "day|month|unknown",
  "status": "delivered|cancelled|partially_delivered|unknown",
  "source_url": "https://...",
  "currency": "RUB",
  "items": [
    {
      "product_id": "string or null",
      "name": "exact title",
      "brand": null,
      "category": null,
      "quantity": 1,
      "unit": "шт|кг|г|л|уп",
      "is_weight": false,
      "pack_grams": null,
      "unit_price": null,
      "line_total": null,
      "undelivered": false,
      "substituted": false
    }
  ],
  "totals": {"items_sum": null, "discount": null, "delivery_fee": null, "paid_total": null},
  "parse": {"reported_item_count": null, "parsed_item_count": null, "completeness": "verified|partial"},
  "scrape_method": "browser-order-detail",
  "scraped_at": "ISO-8601 timestamp",
  "dedup_key": "<store>:<owner>:<order_id>"
}
```

`profile.md` JSON block (taste model):
```json
{
  "owner": "household",
  "updated_at": "ISO-8601",
  "household": {"size": null, "notes": null, "budget_per_trip": null, "shopping_cadence_days": null},
  "hard_exclusions": [{"rule": "...", "scope": "global|category|store|owner", "source": "user|questionnaire", "evidence": "...", "updated_at": "..."}],
  "soft_dislikes": [{"rule": "...", "scope": "...", "source": "correction|history|user", "confidence": 0.0, "evidence": "..."}],
  "category_prefs": [{"category": "milk", "preferred_brands": [], "brand_flexibility": "low|medium|high", "preferred_specs": ["2.5% 1L"], "avoid": [], "tier": "value|mid|premium"}],
  "always_staples": [{"category_or_product": "...", "pack": "...", "min_interval_days": null}],
  "never_auto_suggest": ["..."],
  "price_prefs": {"loyalty_card_owned": {}, "prefer_regular_vs_card_price_comparison": true, "max_pack_size_notes": null},
  "occasion_affinities": [{"occasion": "...", "signals": ["..."]}],
  "rule_precedence": "explicit_user > confirmed_correction > questionnaire > multi_order_history > current_cart_observation > single_order_guess"
}
```

Correction entry appended to `taste/corrections.md` (markdown bullet entry is fine here,
and mirror the active distilled rules into `profile.md`):
```
### <ISO timestamp> | owner=<owner> | store=<store|all> | scenario=<slug|any>
- feedback_verbatim: "<exact user words>"
- context: "<what agent proposed or did>"
- rule: "<one-sentence generalizable rule>"
- kind: hard_exclusion | soft_dislike | brand_swap | pack_or_qty | price_constraint | occasion_only | one_off_today
- scope: "<global | category:X | sku:... | scenario:... | owner:...>"
- confidence: high|medium
- applied_to_profile: true|false (if false, why — e.g. explicitly one-off for today)
```

## 3. Routing on invocation

1. Call `read_file` for `grocery-shopping/config.md` (and `grocery-shopping/README.md`).
2. If `config.md` does not exist, or `environment.md` is missing and the user's request
   needs a browser/history/cart, run **Phase A (Environment + Bootstrap)** first. Do
   not re-create or overwrite files that already exist.
3. Otherwise route by the user's current request:
   - Scan/import orders or read current carts → **Phase B**.
   - Update preferences, take/review questionnaire, record a correction → **Phase C**
     and/or **Phase E**.
   - Create/update shopping scenarios → **Phase D**.
   - Build a basket, compare stores, prepare a cart, or suggest forgotten items →
     **Phase F** (followed by **Phase E** whenever the user corrects the result).
   - If called with no surrounding task and infrastructure already exists: read
     `README.md` and `history/index.md`, summarize current state (coverage, active
     scenarios, configured stores), and offer 3–4 concrete next actions.

## Phase A. Stable environment, vault infrastructure, and onboarding

### A1. Create vault infrastructure idempotently

Create only files that do not exist (check `read_file` first; a not-found error means
create, any existing content is preserved unless the user asks to merge/update):

1. `grocery-shopping/README.md` — short index, list of folders above, onboarding
   checklist (`environment_ready`, `logins_ready`, `history_consent_decided`,
   `questionnaire_offered`, `initial_scenarios_built`), and pointer to this skill.
2. `grocery-shopping/config.md` with the default config JSON block (fill timestamps and
   defaults from A2–A5 as you learn them, read-merging on each update).
3. `grocery-shopping/environment.md` (filled after A2–A4).
4. `grocery-shopping/history/index.md` (empty coverage map) and
   `grocery-shopping/taste/corrections.md` (header only).
5. `grocery-shopping/taste/profile.md` with empty defaults (fill from questionnaire
   and history later; keep `hard_exclusions` and `soft_dislikes` strictly separate —
   an allergy is never a soft preference).
6. `grocery-shopping/taste/questionnaire.md` — write with
   `write_file {"path": "grocery-shopping/taste/questionnaire.md", "note_type": "RFC_PLAN", "content": ...}`
   using the exact template in A7 below (`note_type: "RFC_PLAN"` is mandatory for the
   interactive block to render in Artel; omit `note_type` if a terminal tool wrapper
   rejects it, and fall back to chat questions).
7. Create empty directories implicitly by writing files at their paths (Artel derives
   folders from note paths; `write_file` creates parents automatically).

Never delete or overwrite pre-existing notes to "reset" structure.

### A2. Discover where you are running (check, do not guess or just ask)

Use shell tools if you have them (skip shell probes you cannot run):

- **Shell availability**: Can you execute local commands (`uname -s`, `command -v`)?
  - No shell (typical Artel OpenRouter web chat: only MCP tools) → **Environment C**.
- **Shell present**:
  - Check `command -v artel`, `artel version`, `artel server list` (active MCP server
    URL and default server), `test -f ~/.artel/settings.json`.
  - Check Docker availability (`command -v docker && docker info`), and container
    markers (`test -f /.dockerenv`, `/proc/1/cgroup`, Artel workbench environment).
  - If running on the user's own workstation/laptop → **Environment A**.
  - If running inside an Artel-managed container or workbench (no `docker.sock`, or
    `artel` CLI not installed and host Docker unreachable) → **Environment B** (with
    workbench Claude Code able to run local shell commands inside its container, and
    OpenRouter web chat falling back to Environment C for browser actions).

Record in `environment.md`: `environment_kind` (`local-terminal` | `artel-container` |
`artel-web`), shell availability, browser provider, browser-control method (CLI/BiDi
or MCP/HTTP tools), noVNC viewer URL for user, VNC URL if applicable, browser profile
map per owner (never cookies/passwords), and last health-check timestamp.

Determine the Artel origin for links from `artel server list`, `~/.artel/settings.json`,
or the connected MCP server URL: take scheme + host (+ port), stripping `/mcp` or any
path suffix. Example: `https://artel-spb.redsock.ru/mcp` → `https://artel-spb.redsock.ru`.

### A3. Environment A — user running a terminal agent on their own PC

1. **Ensure `artel` CLI is installed and logged in.**
   - If `artel` is missing: tell the user a persistent password-protected browser is
     needed for logins/history and offer to open the official install page. Ask
     permission, then open `<artel-origin>/install` in their default browser
     (`open <url>` on macOS, `xdg-open <url>` on Linux, `start <url>` on Windows).
   - **Use `/install`, never `/setup`.** In Artel `/install` is the CLI installation
     page, while `/setup` is the initial server-admin setup wizard.
   - Offer the install command (shown on that page) and run it only with the user's
     approval. Then check `artel version` and run `artel login` + `artel whoami` (the
     user completes OAuth consent in their browser). If `artel browser` is unknown on
     an old binary, upgrade the binary via the instructions on `/install` first.
2. **Reuse or create a persistent browser via `artel`.**
   - Run `artel browser list --json` and `artel browser help`. Reuse an existing
     dedicated grocery browser if the user confirms; otherwise create one, e.g.:
     `artel browser create grocery --http --window-size 1440x900 --json`.
   - `--http` on local loopback avoids the browser's "insecure / self-signed
     certificate" warning: `artel browser` serves noVNC over HTTPS with a self-signed
     cert by default. A self-signed HTTPS cert warning on `localhost` is about the
     unverified certificate, not about localhost traffic being intercepted. On a local
     machine prefer `--http` on `127.0.0.1` (or SSH port forwarding for a remote host).
     Keep remote noVNC behind real TLS or an authenticated proxy, never exposed raw.
   - Read endpoints with `artel browser get grocery --json` (`no_vnc_url`, `vnc_url`,
     `vnc_password`, `bidi_url`). Show the user `no_vnc_url` and offer
     `artel browser view grocery --browser` (noVNC) or `--vnc` (native VNC). Give the
     VNC password directly in the terminal output to the user if they use a VNC
     client — never write it to `environment.md` or any vault note.
   - Open store sites for login: `artel browser open grocery <login-url>`. The user
     enters phone numbers, passwords, CAPTCHAs, and SMS codes personally in the viewer.
3. **Anti-bot / fingerprint reality (learned empirically).** Stock `artel browser`
   runs `jlesage/firefox`. Some retailers protected by anti-bot systems (e.g. Qrator on
   `lenta.com`) return HTTP 503 or redirect to `/qrerror/403.html` in stock headless or
   modified Firefox even when User-Agent/webdriver/WebGL flags are spoofed. If a target
   store blocks the standard browser with 503/403/`qrerror` loops, offer the proven
   Camoufox fallback:
   - Persistent container from `ghcr.io/redf0x1/camofox-browser:latest` (on Apple Silicon
     run with `--platform linux/amd64`), durable named volume mounted at
     `/home/node/.camofox` so cookies, logins, and fingerprint survive restarts.
   - Key env vars: `CAMOFOX_HOST=0.0.0.0`, `CAMOFOX_AUTH_MODE=required`,
     `CAMOFOX_API_KEY=<random local secret stored outside vault>`,
     `CAMOFOX_HEADLESS=virtual`, `TZ=<user timezone, e.g. Europe/Moscow>`, and long
     timeouts `CAMOFOX_VNC_TIMEOUT_MS=86400000`, `CAMOFOX_IDLE_TIMEOUT_MS=86400000`,
     `CAMOFOX_SESSION_TIMEOUT=86400000` (the default 120s VNC timeout disconnects the
     user's viewer every two minutes).
   - Bind REST and noVNC ports to host loopback (`127.0.0.1:<hostPort>:6080` for noVNC,
     `<hostPort>:<camofoxPort>` for API), then give the user
     `http://127.0.0.1:<hostPort>/vnc.html?autoconnect=true&resize=scale`. Only one VNC
     stream on container port 6080 at a time; Camoufox REST API requests need
     `Authorization: Bearer <CAMOFOX_API_KEY>`.
   - **VPN caveat**: anti-bot vendors may silently drop TLS or serve 503/403 to VPN or
     datacenter exit IPs even when Safari from the user's residential IP works. If a
     store fails only in container/VPN, ask the user to disable VPN for that domain or
     split-tunnel it before concluding the fingerprint is bad.
   - Record in `environment.md` which provider is active (`artel-firefox` or
     `camoufox`), the local endpoints, and per-owner profile names.

### A4. Environment B and C — agent in Artel containers or Artel web chat

Be explicit about platform limits; do not claim you created infrastructure you cannot reach.

- Workbench containers in Artel run with `no-new-privileges`, their own network, no
  published ports, and **no Docker socket mounted**. A browser sibling container cannot
  be spawned from inside a workbench with plain `docker` commands.
- In Artel web chat, distinguish:
  - **OpenRouter/simple-chat agent**: has MCP tools only — no shell at all. It can use
    the vault (`read_file`/`write_file`), store MCP/connector tools, and any remote
    browser-control tools exposed over MCP, plus give the user a viewer URL.
  - **Claude Code engine in a workbench**: has shell inside its own workbench container
    only; it still needs an external reachable browser service.

What must exist (provisioned by Artel platform or admin, once per user):
1. A **persistent browser service per user** (or per user+owner profile namespace) with
   durable profile storage, VNC password set, and noVNC served over HTTPS. Prefer a
   Camoufox-based service for anti-bot-sensitive grocers, or `artel browser create`
   run by an Artel-side browser broker on a Docker host that has Docker access.
2. **Authenticated viewer access for the user**: an Artel-authenticated HTTPS reverse
   proxy to noVNC (same pattern Artel uses for workbench `ttyd` terminals: check user
   session and vault membership on both HTTP and WebSocket upgrade, plus VNC password).
   Artel pages are served over HTTPS — embedding a plain `http://` noVNC URL in an
   iframe or link from an HTTPS context triggers mixed-content blocking, and raw
   public VNC/noVNC ports without proxy auth are a security hole. Direct native VNC via
   SSH tunnel or Tailscale is an acceptable advanced-user alternative.
3. **Agent browser-control tools exposed over MCP** (for web chat) or an authenticated
   HTTP API reachable from the agent's network (for container agents): health check,
   list tabs, create/open tab, navigate, read page snapshot/text, click, fill text
   (never payment fields), scroll, screenshot, and JS evaluation where supported.

**MoM connector note for builders**: Camoufox's HTTP API (`Authorization: Bearer ...`)
maps naturally onto Artel MoM `http`-action tools (`/tabs`, `/tabs/:id/navigate`,
`/tabs/:id/snapshot`, `/tabs/:id/click`, `/tabs/:id/screenshot`). Never give subscribers
a shared unscoped API key plus free choice of `userId` — otherwise one subscriber can
read another subscriber's cookies and carts by switching `userId`. Enforce per-user
instances or a gateway that pins `userId`/session ownership to the calling user and
injects credentials from per-user secrets.

**How you proceed inside the skill when in B/C**:
- Check `environment.md` and `tools/list` for configured remote browser endpoints or
  browser MCP tools. Run a read-only health check (e.g. list tabs or browser `list`).
- If the browser is ready: give the user the HTTPS noVNC link, open the stores they
  choose to log into, and continue to A5/A6.
- If the browser is NOT provisioned: do not attempt `docker run` or local `127.0.0.1`
  loops from web chat. Complete A1 (vault files) and offer the parts that already work
  (questionnaire, taste profile from scratch, manual history import, and official
  store API/MCP tools that do not require a browser). Tell the user/admin the exact
  missing pieces from the 3-item list above and offer to prepare a feature/infra
  request (e.g. `submit_feature_request` if available and the user agrees).

### A5. Logins, official store connections, and secret handling

Ask the user which stores and accounts (which family member's account in each store)
they want to use. Open the login pages in the chosen browser and give the user the
viewer URL. Verify login non-invasively (look for account name or account-only UI
marker in a snapshot; do not export or store cookies in the vault).

Offer official store MCPs where available, and connect them before browser work:

- **Lenta official MCP**: `POST https://mcp.lenta.com/mcp`. Stateless JSON responses;
  headers: `Authorization: Bearer <token>`, `Content-Type: application/json`,
  `Accept: application/json, text/event-stream`. No `Mcp-Session-Id` needed.
  - Token (`mct_...`) is issued inside the user's Lenta web account (there is an MCP
    token issuance page/modal in the browser). Ask the user to issue and paste it into
    a private local secret location — save it locally outside the vault with mode
    `0600` (e.g. `~/.artel/lenta-mcp-token`), never in `config.md` or notes. If the user
    cannot copy from a browser field, read it only with their permission and write it
    straight to the local secret file without echoing it to logs or vault.
  - Always run `tools/list` first (names and schemas can evolve). Verified tools and
    shapes:
    - `storefront_user_profile` — verify auth works.
    - `storefront_stores_list` (`city` or `query`) → string ТК code like `"0017"`.
    - `storefront_resolve_store` (`storeCode` or `latitude`/`longitude`) →
      `data.hubs` (numeric `storeId`/`aliasId`, `format` such as hyper/super/alco).
      **Never blindly pick `hubs[0]`** — it may be an alcohol-only or wrong-format hub.
      Confirm delivery format and store with the user; store chosen `storeId` (e.g. `17`)
      and format in `config.md`.
    - `storefront_products_search` (`query`, numeric `storeId` or lat/lon, `channel`
      `lo` delivery default / `locc` pickup) → `data.items` with price, priceRegular,
      priceType (`card` = loyalty-card price!), stock, package.
    - `storefront_product_details` → `data.item`: `isWeight`, `weightGrams` (grams per
      ONE ordering quantum, not per kg), `saleLimit.{min,step,max}`, `price` per
      quantum, `pricePerKg`.
    - `storefront_categories`.
    - `storefront_cart_link_create` (`items: [{id, quantity}]`) → `data.link`.
      `quantity` is **integer only**. For weighted goods, compute integer quanta from
      `weightGrams` and `saleLimit.step` (`n_quanta = round(desired_grams / weightGrams)`
      respecting min/step/max), and tell the user the expected total weight and
      approximate cost. Never pass fractional quantities.
      - Returned links (`https://lenta.com/basket/?share_id=...`) open a preview page
        («Добавить в корзину?»). Items merge into the live cart only when someone
        clicks the confirm button. Hand the URL to the user; do not open/confirm it in
        their main browser profile unless they explicitly ask you to.
      - Lenta MCP has **no order-history tool and no direct live-cart mutation tool**
        (use the browser for history and cart read-only snapshots). Items unavailable
        at the chosen hub can be skipped when the user confirms a link, so verify
        coverage per item before claiming the basket is complete.

- **Samokat official MCP**: `POST https://ai.samokat.ru/mcp` (Streamable HTTP POST,
  sessionless; docs at `https://ai.samokat.ru/`). Offers catalog/showcase, addresses,
  and direct cart tools (`cart_get_cart`, `cart_add_to_cart`, `cart_remove_from_cart`,
  `cart_clear_cart`) that **immediately mutate the cart shared with the user's mobile
  app**, plus `checkout_checkout_cart` (pays from the card in app — forbidden here).
  - Per docs: no order-history tool, no promo-code support, Russian phone account
    required, at most 3 connected assistants per account.
  - OAuth 2.1 authorization-code + PKCE S256, public client
    (`token_endpoint_auth_method: none`):
    - Authorize: `https://auth.samokat.ru/oauth2/authorize`
    - Token: `https://auth.samokat.ru/oauth2/token`
    - Metadata: `https://auth.samokat.ru/.well-known/oauth-authorization-server`
    - `client_id` must be an **allowlisted CIMD metadata URL**. A custom self-hosted
      CIMD URL failed with «Этого агента нельзя подключить к Самокату». During the
      experiment `client_id=https://claude.ai/oauth/claude-code-client-metadata` was
      accepted with loopback `redirect_uri=http://127.0.0.1:<port>/callback`, and
      Samokat showed consent for «Claude Code». For a production Artel feature, do not
      piggyback on Claude Code's identity indefinitely — register/obtain an allowlisted
      CIMD client identity for Artel with matching redirect URIs.
    - Request minimal scopes ONLY:
      `mcp.samokat.showcase:view mcp.samokat.cart:update mcp.samokat.address:update`
      (plus `mcp.samokat.address:view` if advertised/required for reading addresses).
      Deliberately omit `cart:checkout`.
    - PKCE parameters: `response_type=code`, `client_id`, `redirect_uri`, `scope`,
      `state` (random), `code_challenge = base64url(sha256(code_verifier))` without
      `=`, `code_challenge_method=S256`, `resource=https://ai.samokat.ru/mcp`.
    - **Loopback callback trap**: when the login browser runs inside a container,
      `127.0.0.1:18765` inside that browser is the browser container, NOT the Mac/host
      where your script is running. Simplest robust pattern: run **no** callback HTTP
      server; poll the browser's tab list (e.g. Camoufox `GET /tabs?userId=...`) every
      ~2s for a tab URL starting with `http://127.0.0.1:18765/callback` and containing
      `code=`. The page itself will show connection-refused — that is fine, the code
      is in the URL. Check `state` matches yours, then exchange the code at the token
      endpoint from the machine holding `code_verifier` (POST form: `grant_type=
      authorization_code`, `client_id`, `code`, `redirect_uri`, `code_verifier`).
    - Persist token JSON + `client_id` in a local `0600` file (e.g.
      `~/.artel/samokat-mcp-tokens.json`) — never in the vault. Refresh with
      `grant_type=refresh_token` and save rotated refresh tokens promptly.
    - Verify with `initialize` and `tools/list` using `Authorization: Bearer
      <access_token>`, then read-only `cart_get_cart` to confirm which real account's
      cart you are connected to. Never call `cart_add_to_cart`, `cart_remove_from_cart`,
      or `cart_clear_cart` without following rule 2 (`cart_write_mode` + fresh snapshot
      + explicit approval), and never call checkout.

### A6. Ask what to scan, or start from scratch

Once the environment (and any desired logins/MCP connections) is ready:

1. Ask which sites to scan for order history and read-only current cart contents.
   Offer explicit choices: (a) scan selected logged-in stores from a user-chosen start
   date (suggest e.g. 3–6 months, never silently assume a date), (b) skip history and
   build preferences from scratch via questionnaire + chat, (c) manual import if the
   user provides exported history/JSON.
2. Show the AI-fallibility disclaimer from rule 6 before starting.
3. Save `disclaimer_shown_at`, chosen `history_scan_enabled` per store, and scope
   (`owner`, `since` date) into `config.md`. Never scan an account the user did not
   explicitly include.

### A7. Taste questionnaire (interactive Artel block + mandatory chat path)

**Known Artel limitation (verified in source)**: a `questionary` block inside an
`RFC_PLAN` note renders an interactive form in Artel UI, and answers are saved to a
separate table — `read_file` returns only the markdown body, `read_plan` returns only
plan approval status, and there is currently **no MCP tool that returns questionary
answers**. Therefore:
- Always ALSO ask the core questions directly in chat (or summarize them for the user
  to answer in one message) so the flow never stalls, OR if you have user-session HTTP
  access to Artel you may POST `/api/notes/questionaries/get` with
  `{"vaultUuid": "...", "notePath": "grocery-shopping/taste/questionnaire.md"}` (MCP
  API keys alone are not session cookies — do not assume they authorize this REST
  endpoint; chat answers are the reliable universal path).
- Never claim you read the user's UI selections unless you actually fetched them.

Write `grocery-shopping/taste/questionnaire.md` with `note_type: "RFC_PLAN"` using
exactly this structure (keep UUIDs stable; the first line inside the fence must be the
block ID comment; do not add non-question `##` headings inside the fence):

````markdown
# Taste & household grocery profile

Ответьте на вопросы ниже и нажмите сохранение в интерфейсе, или просто напишите ответы
агенту в чате (так быстрее — агент сам перенесёт их в `profile.md`). Аллергии и
медицинские ограничения лучше перечислить текстом в чате — это жёсткие запреты.

```questionary
<!-- id: e46caa2a-05f8-464a-8e86-3817c7e8cba8 -->

# Grocery preferences
## <!-- id: a5556ee8-2c76-43cf-b934-80c54e20428e --> Как часто вы обычно закупаетесь продуктами?
mode: single

- [ ] <!-- id: 9865329d-0271-44dd-bad4-5eae0b547e7a --> 1–2 раза в неделю
- [ ] <!-- id: 9dd7c81d-1f6e-4087-bb32-597068819cad --> Раз в 1–2 недели
- [ ] <!-- id: 5dbd4735-7e47-4e97-bbf9-322f2a2c72df --> Раз в месяц (большой закуп)
- [ ] <!-- id: 90a5d590-fc08-4a99-a8a8-1410d096a1ef --> Нерегулярно, по необходимости
## <!-- id: 175fd81c-d80f-44de-ae5c-b6d4b5523a61 --> Какие ограничения в еде у членов семьи? (аллергии — пожалуйста, отдельно текстом в чате)
mode: multiple

- [ ] <!-- id: b34e103b-fb07-4b82-ab89-c5fb6e9c4ebf --> Нет жёстких ограничений
- [ ] <!-- id: c585725f-e046-4484-8a45-e7c8313e7619 --> Вегетарианство / без мяса
- [ ] <!-- id: 8fdea94e-fbc2-483c-b9b7-892271e46360 --> Без лактозы / без молочного
- [ ] <!-- id: 81822231-2cd9-44d5-890b-1031448f47d4 --> Без глютена
## <!-- id: 7c39cf76-1b1a-4b7e-97aa-0d258fba04d9 --> Как вы относитесь к цене и качеству при выборе продуктов?
mode: single

- [ ] <!-- id: 46c59d98-90ae-4f76-8dc0-325205fff19d --> Важна минимальная цена и выгодные акции
- [ ] <!-- id: 0dbf85db-9af1-426b-850e-90fa3263793a --> Баланс цены и качества
- [ ] <!-- id: f2a2d39d-a685-488c-8eee-3b70a4f3cd15 --> Готов(ы) платить больше за качество и состав
- [ ] <!-- id: 145c2931-b63b-4968-84b8-83f249e6a6e4 --> По разному в разных категориях (уточню в чате)
## <!-- id: 00b87666-8355-4e10-a460-e1cc0a34aaf0 --> Насколько важны конкретные бренды?
mode: single

- [ ] <!-- id: cd59499c-3085-4eed-abd7-57b9b1f42efb --> Важны конкретные бренды, без замен не брать
- [ ] <!-- id: e4d15feb-8e4b-42df-97ae-b9f47a4d9b5c --> Доверяю нескольким брендам, беру лучший по цене
- [ ] <!-- id: 49d43aa2-0a16-4fc7-aef3-d781eaea49e7 --> Бренд почти не важен, кроме отдельных позиций
- [ ] <!-- id: ae68231d-320a-47f7-89f2-05cd10592d09 --> Зависит от категории (уточню в чате)
## <!-- id: f6a591d0-e5ce-4391-a4aa-591a11f8cbb2 --> Как вы обычно готовите?
mode: multiple

- [ ] <!-- id: 75436234-bd69-42b4-bde6-8814a035a4b3 --> Готовим чаще из сырых продуктов и мяса
- [ ] <!-- id: f283d763-ca7f-4c36-b751-96b1eec530a3 --> Быстрые простые блюда несколько раз в неделю
- [ ] <!-- id: 2a587834-afc7-441a-b63b-d172990cdb1e --> Сочетание готовой еды и готовки
- [ ] <!-- id: 59c4c3e0-b255-4e9a-91cb-4d33c12b00cd --> Много готовой еды / доставки, минимум готовки
## <!-- id: 88a9866c-8264-4feb-9aae-ae401819b273 --> Что агент НЕ должен добавлять без отдельного вопроса?
mode: multiple

- [ ] <!-- id: 20110833-7406-4bbf-a285-2ffa0379602a --> Алкоголь
- [ ] <!-- id: 6021b96d-365e-4bda-b239-9115953f9b55 --> Сладости и снеки
- [ ] <!-- id: d3aaec0f-df33-4faf-9dbf-1dc9b9098679 --> Газировки и энергетики
- [ ] <!-- id: 1bb4c269-ad56-4edc-be79-6ba45d392e69 --> Дорогие делюкс-замены привычных товаров
## <!-- id: 85a6cf7b-2315-4aa0-8bc7-06bcbe5730a8 --> Какие упаковки и объёмы закупки вам удобны?
mode: single

- [ ] <!-- id: 43977edf-cf24-406c-9b40-58924e3279df --> Небольшие упаковки, мало места в холодильнике
- [ ] <!-- id: 269becee-c983-4775-856e-40f39f81c8e7 --> Стандартные размеры
- [ ] <!-- id: eb65de76-e4a1-4885-972d-1ddb38f8dfcd --> Крупные упаковки и запас на месяц не проблема
- [ ] <!-- id: b5e62450-dd89-4829-b0f3-8bd9b9dd4edc --> По-разному для разных продуктов
## <!-- id: c19ade43-c52c-4fe0-bb6d-2bf3b56a9761 --> Какие сценарии закупок вам интересны? (можно дописать свои)
mode: multiple

- [ ] <!-- id: 2c8cd111-d52e-4f0f-b2be-8abb4e871260 --> Большая регулярная закупка на месяц
- [ ] <!-- id: b019ae2a-37dc-43dc-a96e-3be3563638bd --> Обычный недельный набор (мясо, молоко, овощи)
- [ ] <!-- id: 36f88745-c806-4166-8209-65757f247a81 --> Вечер для двоих / романтический ужин дома
- [ ] <!-- id: 3dec20d0-95f8-4d0b-9e3b-be714628ddcc --> Праздники, Новый год, гости
```
````

Also add a short markdown section at the bottom (outside the fence) prompting for
free-text answers that multiple-choice cannot capture: household size and ages
(children?), specific allergies, never-eat foods, 10 favorite products and 10 hated
products, favorite brands per category, budget per typical order, and 2–3 named
personal shopping occasions.

## Phase B. Scanning history and current carts (only opted-in stores/accounts)

1. Confirm the target `owner` and browser profile before opening order pages. Check
   `GET /tabs?userId=<profile>` (Camoufox) or `artel browser` context, and confirm from
   an account marker whose account is logged in. If the wrong account is active, stop
   and ask — never scrape another person's orders by mistake. Remember: sessions the
   user logged into manually in another browser (e.g. Safari) are NOT inside your
   automation browser; never assume they are shared.
2. Navigate sequentially in one reusable scraper tab:
   - Camoufox HTTP API notes (verified): `POST /tabs` requires
     `{"userId","sessionKey","url"}` with an `http(s)` URL only (`about:blank` fails).
     On a fresh profile direct creation to a heavy retailer page can time out at 30s
     on `domcontentloaded` — create on `https://example.com` first, then `POST
     /tabs/:id/navigate`. A `/navigate` 500 at 30s may still have loaded the page:
     inspect `GET /tabs?userId=...` and snapshot rather than blindly retrying or
     opening many tabs. Creating too many tabs can cause `Internal server error` —
     close unneeded scraper tabs and reuse one sequentially. Never run concurrent
     `/navigate` calls on one `tabId`. Switching `POST
     /sessions/:userId/toggle-display` (`{"headless":"virtual"}` or `true`) restarts
     the context and invalidates old `tabId`s (tabs close, on-disk profile login
     persists).
   - Prefer snapshots/DOM reads for order data and screenshots for visual checks.
3. For each order on the list pages (oldest boundary = user-approved `since` date):
   - Extract order number/ID, date, and reported item-count badge (e.g. `+N`).
   - Open `.../<orderId>/` detail page. Parse line items with product name, product ID
     (from `/product/...-<id>/` links when present), qty and unit (e.g. `· 1 шт` or
     `2 шт` / weight), unit price and line price, substitutions, and explicitly flag
     lines marked «Не были доставлены» (`undelivered: true`).
   - Reconcile `parsed_item_count` (excluding undelivered lines for the verified
     count) against the reported badge and order totals. Carousels/recommendation
     rails can pollute naive text-window parsers — anchor parsing to the order items
     section (`Товары` header through order summary weight/`Итого`), not arbitrary
     nearby lines. If mismatch remains, mark `parse.completeness: "partial"` and
     record `reported_item_count` vs `parsed_item_count` rather than pretending the
     order is exact. Exclude `undelivered` items and `cancelled` orders from purchase
     cadence calculations (keep them raw in the order JSON for auditability).
4. **Virtualized drawers and infinite lists**: current cart drawers and order lists
   often render only visible rows. Scroll incrementally from top to bottom, collecting
   into a map keyed by product ID + line position, and cross-check against the header
   badge count and cart total. Record `parse.completeness: "partial"` when the header
   count still exceeds captured unique lines. State coverage honestly to the user.
5. Persist **idempotently** per order:
   - Path `grocery-shopping/history/orders/<store>/<owner>/<YYYY-MM-DD>-<orderId>.md`.
   - `read_file` first: if an identical `dedup_key` note exists with same or better
     completeness, skip rewriting; if richer, write the merged/updated note. Never
     touch any other order note.
6. Update `grocery-shopping/history/index.md` (read-merge-write) with per
   `<store>:<owner>`: covered `from`/`to` dates, count of orders, last order date/ID,
   known partial orders, and `last_scanned_at`.
7. Update `grocery-shopping/taste/current-cart-baseline.md` with a timestamped,
   read-only snapshot of visible cart items per `<store>:<owner>` (cart totals and
   header count if visible). NEVER add/remove items in the cart while reading it.
8. Compute `grocery-shopping/history/aggregates.md` FROM the stored order notes
   (write a local or in-memory aggregation over the JSON blocks; do not eyeball
   statistics from 30 files):
   - Denominator `N` = number of delivered/partially delivered orders with verified or
     mostly complete item lists for that `<store>:<owner>` in the covered window.
   - Per canonical product (`product_id` when available, else normalized title+pack):
     distinct orders containing it, `frequency_in_orders` (`k / N`), `orders_per_month`,
     median days between purchases (inter-purchase interval), `last_bought_date`,
     median purchase quantity normalized to base units (grams, ml, or pieces —
     convert packs like 2×200g into grams consistently), and typical pack weight.
   - Separate **everyday staples** (recurring short intervals across the whole window)
     from **occasional/seasonal items** (clustered in one month/season, e.g. December
     sweets, tangerines, sparkling drinks, gift items). Seasonality matters for
     scenarios: December frequency is not a reason to buy tangerines every month.

## Phase C. Building and maintaining the taste model

1. Fuse three evidence sources into `taste/profile.md` (read-merge-write):
   - **Explicit user statements & corrections** → highest authority, `confidence: 1.0`
     (or high), source `user` / `correction`.
   - **Questionnaire answers** → explicit preferences; hard dietary restrictions go
     into `hard_exclusions` only when clearly stated as allergies/medical/religious
     restrictions (soft preference options like "no sweets" stay soft/never-auto).
   - **History inference** → label source `history` with confidence based on support:
     - ≥3 separate orders across a meaningful span → candidate staple/favorite;
     - seen in 1 order long ago → `one_off_experiment`, NOT a staple (do not assume the
       user wants it regularly);
     - bought once in a large holiday order → seasonal/occasional, not monthly staple;
     - recent 8–12 weeks weighted higher for current everyday taste, older history
       retained for seasonal/traditional scenarios;
     - item appearing in partner's orders → tag with that `owner` (or household if
       overlapping across accounts). Do not attribute one person's yogurt flavor
       preference to the whole household without evidence.
   - **Current cart observations** → weak context signal ONLY. A cart reflects what
     someone needs *today* (a recipe, guests, a party, restocking), not necessarily
     long-term taste. Never write a cart-only item into `always_staples` without
     user confirmation. Ask whose cart it is and what it's for before drawing
     conclusions.
2. Distinguish dimensions per category: brand loyalty (`brand_flexibility`), fat/sugar
   specs (e.g. 2% vs 3.2% milk), pack size and household storage limits, price tier and
   loyalty-card sensitivity (is `card` price relevant? does the user hold that
   retailer's card?), cooking vs ready-to-eat habits, and disliked substitutes.
3. Record provenance (`source`, `evidence` with order counts/dates or user quote) and
   `updated_at` on rules. When a new explicit rule contradicts an older inferred rule,
   replace the inferred one in `profile.md` (do not leave contradictory duplicates) and
   keep the historical trace in `corrections.md`. If two explicit user statements
   conflict, ask the user which applies rather than silently picking one.
4. If the user built preferences from scratch (no history), say so in `README.md` and
   treat initial scenario templates as lower-confidence drafts to refine after the
   first 1–3 real baskets and their corrections.

## Phase D. Scenario playbooks learned FROM the user's history

User examples such as "usual monthly shopping", "preparing for a lovely evening date",
"Christmas shopping", or "holidays shopping" describe *kinds of life situations*.
Never hardcode a generic product list for them (no universal "date night = wine +
cheese" template imposed on someone who doesn't drink wine). Build scenarios from
the user's own orders and preferences.

### How to derive scenarios

1. Analyze historical baskets per `<store>:<owner>`: item count, total weight, total
   spend (when available), category mix (protein/meat, dairy, produce, pantry/bulk,
   drinks, snacks/desserts, household/cleaning), day of week (and hour if the data has
   it), gap since previous order, and month/holiday proximity.
2. Identify natural clusters and named-life-event candidates, e.g.:
   - **Big stock-up**: top-quartile basket size/weight or spend, longer gap since
     previous order, bulk staples + meat + dairy + pantry. Learn which categories and
     typical quantities *this* household buys in big baskets.
   - **Everyday fresh / weekly run**: repeat meat/fish, milk/dairy, eggs, vegetables,
     fruit, bread patterns with ~7–14 day cadence, weighted toward recent intervals
     and depletion estimates.
   - **Evening for two / cozy date at home**: if small evening or snack/dessert/cheese/
     beverage baskets exist in history, learn from their actual composition (and what
     they conspicuously *omit* — e.g. no toilet paper or bulk flour on a date night).
     If no matching historical baskets exist, build a draft from the user's explicit
     food/drink preferences in `profile.md` with `evidence_strength: inferred` and
     ask the user to confirm its rough shape before relying on it.
   - **New Year / Christmas / seasonal holidays**: cluster orders in the weeks before
     the holiday (across years if available), compare category shares against the
     non-holiday baseline, and extract what is *distinctive* for holidays in this
     household (specific salads ingredients, festive drinks, citrus/sweets patterns,
     larger meat/fish formats) rather than a generic recipe list.
   - Add 1–2 other recurring situations you actually see in the data (e.g. quick
     2-item top-up runs, guests/birthdays, barbecue season) only when supported by
     evidence. Propose 3–6 initial scenarios, let the user rename or drop them.
3. Each `grocery-shopping/scenarios/<slug>.md` contains human explanation plus a
   canonical JSON block:
   ```json
   {
     "slug": "monthly-stockup",
     "name": "Большая закупка на месяц",
     "owner": "household",
     "goal": "Restock staples for ~30 days within storage and budget limits",
     "triggers": ["закупка на месяц", "большая корзина"],
     "evidence_strength": "strong|moderate|inferred",
     "derived_from": {"order_ids": ["..."], "selection_rule": "top-quartile weight and >20d gap", "denominator_note": "..."},
     "typical_budget_band": {"min": null, "max": null, "currency": "RUB"},
     "category_template": [
       {"category": "meat_fish", "target_share": 0.25, "typical_items_range": [2, 4], "anchor_products": [{"id": "...", "name": "..."}], "substitution_pool": ["..."]}
     ],
     "staples_policy": "include only staples whose estimated depletion date falls within the scenario window",
     "occasion_exclusions": ["items typical of monthly stock-up but never bought in this scenario's reference orders"],
     "check_questions": ["How many people/eaters are we planning for?", "What is already in the fridge/freezer?"],
     "created_at": "...",
     "last_used_at": null,
     "last_feedback": null
   }
   ```
   Keep category shares summing to ~1.0 (treat as budget-allocation hints, not rigid
   quotas). Record which specific historical orders justified the template so future
   agents can re-check and update the template as tastes evolve. Update
   `scenarios/index.md` after creating/editing scenarios.

## Phase E. Learning from every correction (fixed memory loop)

Run this whenever the user corrects a basket or cart — either explicitly in chat
("убери морковь", "не бери этот сыр, мы берём только этот", "слишком много мяса",
"это не для свидания", "слишком дорого") or visibly by editing a cart you handed over.

1. **Fix the immediate problem safely first.** Update the draft plan. For a live cart,
   only perform approved item-specific changes after reading current cart state and
   confirming scope; otherwise give updated instructions/link. Never punish or argue.
2. **Compare proposed plan vs user-edited cart** when you can read the cart afterwards:
   items removed/replaced or quantities reduced are correction signals. However,
   **silently edited ≠ permanent taste ban** — always distinguish "not for this
   scenario today" from "never for us" before promoting scope.
3. **Extract a precise, minimal rule** using the correction schema in section 2:
   - Classify `kind`: `hard_exclusion` (allergy, medical, religious — always confirm
     explicit hard scope), `soft_dislike`, `brand_swap`, `pack_or_qty`,
     `price_constraint`, `occasion_only`, or `one_off_today`.
   - Choose the narrowest scope that genuinely fits, and confirm broader scope with
     one short question only when generalization is ambiguous or high-impact
     ("Убрать этот бренд сметаны совсем, или только для этого сценария?"). Do not nag
     for obvious one-offs: if the user says "сегодня без лука", record context
     `occasion_only`/today without banning onions globally.
4. **Persist in two places**:
   - `append_file` to `grocery-shopping/taste/corrections.md` (append is safe and does
     not clobber concurrent edits; include `feedback_verbatim` and rule).
   - Read-merge-write `grocery-shopping/taste/profile.md` so the *active* preference
     model reflects the rule (`hard_exclusions`, `soft_dislikes`, `category_prefs`
     `brand_flexibility`/`avoid`, `always_staples`, or `never_auto_suggest`). Mark
     superseded inferred rules replaced, keep `source`/`evidence` and `updated_at`.
     For `one_off_today`, set `applied_to_profile: false` with reason.
5. **Apply on every future basket build** (enforced in Phase F step 5):
   - Pre-filter candidates against `hard_exclusions` and `never_auto_suggest`.
   - Re-rank/replace brands and packs using `category_prefs`, `soft_dislikes`, and
     `pack_or_qty` rules; check scenario `occasion_exclusions`.
   - Run a final self-check pass right before presenting or creating a cart link:
     list every active relevant rule and verify the draft satisfies it. When helpful,
     briefly cite why an item was included ("беру молоко 2,5% 930 мл — покупали в 5 из
     6 последних закупок") so wrong assumptions surface immediately.

## Phase F. Building baskets, comparing stores, and assembling carts

1. **Pin down inputs** (ask at most 1–3 short questions, use defaults from `profile.md`
   and `scenarios/*.md` for the rest):
   - Target `owner` / account(s) and store(s). Do not assume the last-used store.
   - Scenario or freeform goal (monthly stock-up, date evening, holidays, specific
     recipes, or restocking depleted staples).
   - Budget ceiling, people/servings covered, delivery vs pickup channel, and city /
     store hub. Different hubs have different assortment and prices — always search
     against the resolved `storeId` and `channel` saved in `config.md` (or ask user
     to switch store if out of stock), never compare prices from two different hubs
     as if they were the same store.
2. **Check what is already in the cart and in the cupboard logic**:
   - Read live cart read-only first (or via `cart_get_cart` for Samokat with read-only
     intent). Show what is already there and treat user-assembled items as fixed.
   - Estimate staple depletion from `last_bought_date` + median inter-purchase
     interval and pack size (`days_since_purchase >= ~0.8 × median_interval` is a
     reasonable restock hint, adjusted by household size and user's confirmation).
     Do not re-suggest milk bought yesterday unless the user asks.
3. **Search catalog & build candidate list**:
   - Prefer official store MCP search/details tools when connected. For stores without
     a connected MCP (or unauthenticated users), use the logged-in browser search UI
     in the right profile — slower, subject to anti-bot, and requires checking that
     the selected store/address in the UI matches the target hub. Record per-store
     adapter notes (search URL pattern, product card selectors, price selectors) in
     `environment.md` after first success so later runs are faster. Before relying
     on "already logged in" browser sessions the user mentioned in another browser,
     verify the session inside the automation browser.
   - Normalize comparison metrics: price per kg / liter / unit (use real pack weight
     and multipack counts, and `weightGrams` for weighted goods), plus exact pack size.
   - Separate regular price from loyalty price (`priceType: "card"` in Lenta). Show
     loyalty price only when noting it requires that store's card in the user's
     account, and never compare Store A's card-only price against Store B's regular
     price without labeling the difference.
   - Check stock, min/max sale limits, and brand/spec fit against `profile.md`. Prefer
     user's preferred brands within reason; where `brand_flexibility` is high and
     savings meaningful, propose a cheaper alternative explicitly as an option
     rather than silently swapping.
   - Respect household package constraints (fridge space, heavy liters, small jars
     that expire fast). Never optimize price/kg by proposing 10 kg of perishable food
     to a two-person household.
   - Build in **two tiers**: `core` (clear staples/scenario anchors matching taste)
     and `optional` (2–4 "maybe you forgot / want to add?" suggestions, such as
     frequently bought items missing from current cart). Never auto-merge optional
     items into the cart.
4. **Write the plan note and present a clear review table** in
   `grocery-shopping/plans/<YYYY-MM-DD>-<slug>.md` and chat:
   - Columns: item (with pack/weight), store, qty (+ expected weight for weighted
     items), unit price / price basis (regular vs card), line total, reason (scenario
     anchor / depleted staple / user request), alternatives (cheaper or preferred
     brand, out-of-stock backup).
   - Show estimated total, minimum-order threshold status (e.g. minimum basket amount
     for delivery, free-delivery threshold) when known, excluded/missing items (out of
     stock or unavailable at hub), and which taste rules influenced the basket.
5. **Deliver cart action according to `cart_write_mode` and approval**:
   - `share_link_only` (default for comparison & Lenta-style flows): call
     `storefront_cart_link_create` for approved/selected items (integer quantities,
     weighted quanta computed per rules), save the link in the plan note, and hand the
     URL to the user with a one-line explanation: opening it shows a preview and only
     merges after *they* click «Добавить». Never open/confirm it in their live browser
     profile yourself. Also note items that failed to appear if user later reports a
     smaller cart (hub unavailability).
   - Direct mutation requested by user (Samokat MCP cart tools, or browser «В корзину»
     clicks):
     - Require explicit user approval of this item batch and `cart_write_mode`
       allowing it (`ask_each_batch` with yes, or user explicitly instructing to
       assemble in the live cart). Even in `approved_cart`, show the batch first
       unless the user just approved that exact list.
     - Take a fresh snapshot (`cart_get_cart` / browser cart read) and record counts.
     - Append only (`add` calls one by one at a polite pace); do NOT call
       `cart_clear_cart` or remove pre-existing user items unless the user
       specifically asked for those exact removals. For items already in cart,
       avoid accidentally doubling quantities — check current quantity first and
       tell the user if an add increments an existing line.
     - Re-read the cart afterwards and verify resulting count and total; report
       skipped/unavailable/substituted lines honestly.
6. **Stop before checkout** and say clearly what remains for the user: review cart in
   app/browser, apply promo codes manually if any (store MCPs generally cannot apply
   promo codes), choose slot/address, and pay manually.
7. **After user reviews**: invite corrections and run **Phase E** immediately for each
   correction, then update scenario `last_used_at` and `last_feedback` with what
   worked (so scenarios improve instead of repeating mistakes).
