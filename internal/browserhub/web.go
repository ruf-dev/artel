package browserhub

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
)

func NewHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIndex)
	mux.HandleFunc("/services", handleIndex)
	mux.HandleFunc("/browsers", handleBrowserList)
	mux.HandleFunc("/browsers/new", handleBrowserCreate)
	mux.HandleFunc("/browsers/", handleBrowserDetail)
	return mux
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/services" {
		http.NotFound(w, r)
		return
	}
	renderTemplate(w, servicesTpl, nil)
}

func handleBrowserList(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/browsers" {
		http.NotFound(w, r)
		return
	}
	browsers, err := List(r.Context())
	data := map[string]any{
		"Browsers": browsers,
		"Form":     url.Values{},
	}
	if err != nil {
		data["Error"] = err.Error()
	}
	renderTemplate(w, browsersTpl, data)
}

func handleBrowserCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	err := r.ParseForm()
	if err == nil {
		patch := browserFormPatch(r)
		var b *Browser
		b, _, err = Create(r.Context(), r.FormValue("name"), patch, CreateOptions{})
		if err == nil {
			http.Redirect(w, r, "/browsers/"+url.PathEscape(b.ContainerId), http.StatusSeeOther)
			return
		}
	}
	browsers, _ := List(r.Context())
	renderTemplate(w, browsersTpl, map[string]any{"Browsers": browsers, "Error": err.Error(), "Form": r.Form})
}

func handleBrowserDetail(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/browsers/")
	if id, ok := strings.CutSuffix(rest, "/vnc-password"); ok {
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		handleVncPassword(w, r, id)
		return
	}
	if id, ok := strings.CutSuffix(rest, "/open-remote"); ok {
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		handleOpenRemote(w, r, id)
		return
	}
	if rest == "" || strings.Contains(rest, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		handleBrowserSave(w, r, rest)
		return
	}
	b, err := Get(r.Context(), rest)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	renderBrowserDetail(w, b, r.URL.Query().Get("saved") == "1", r.URL.Query().Get("opened") == "1", r.URL.Query().Get("error"))
}

func renderBrowserDetail(w http.ResponseWriter, b Browser, saved, opened bool, errMsg string) {
	renderTemplate(w, detailTpl, map[string]any{
		"VncHref": template.URL(b.VncUrl),
		"Browser": b,
		"Saved":   saved,
		"Opened":  opened,
		"Error":   errMsg,
	})
}

func handleOpenRemote(w http.ResponseWriter, r *http.Request, ref string) {
	b, err := Get(r.Context(), ref)
	if err != nil {
		redirectDetail(w, r, ref, "", err)
		return
	}
	if b.VncUrl == "" {
		redirectDetail(w, r, ref, "", errVncNotPublished)
		return
	}
	if err := openVnc(b.VncUrl); err != nil {
		redirectDetail(w, r, b.ContainerId, "", err)
		return
	}
	http.Redirect(w, r, "/browsers/"+url.PathEscape(b.ContainerId)+"?opened=1", http.StatusSeeOther)
}

var (
	errVncNotPublished = errors.New("VNC port 5900 is not published on this container")
	loadVncPassword    = defaultVncPassword
)

func defaultVncPassword(ctx context.Context, ref string) (string, error) {
	c, err := resolveContainer(ctx, ref)
	if err != nil {
		return "", err
	}
	return ReadVncPassword(ctx, c.Id, c.ProfileDir)
}

func handleVncPassword(w http.ResponseWriter, r *http.Request, ref string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "method not allowed"})
		return
	}
	pw, err := loadVncPassword(r.Context(), ref)
	pw = strings.TrimRight(pw, "\r\n")
	if err != nil || pw == "" {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "VNC password not available"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"password": pw})
}

func openVnc(vncUrl string) error {
	tool := "xdg-open"
	if runtime.GOOS == "darwin" {
		tool = "open"
	}
	cmd := exec.Command(tool, vncUrl)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func handleBrowserSave(w http.ResponseWriter, r *http.Request, ref string) {
	if err := r.ParseForm(); err != nil {
		redirectDetail(w, r, ref, "", err)
		return
	}
	patch := browserFormPatch(r)
	b, _, err := Apply(r.Context(), ref, patch)
	if err != nil {
		redirectDetail(w, r, ref, "", err)
		return
	}
	redirectDetail(w, r, b.ContainerId, "1", nil)
}

func browserFormPatch(r *http.Request) Patch {
	strPtr := func(key string) *string { v := r.FormValue(key); return &v }
	boolPtr := func(key string) *bool {
		v := r.FormValue(key) == "on" || r.FormValue(key) == "true"
		return &v
	}
	return Patch{
		Name:                     strPtr("name"),
		UserAgent:                strPtr("user_agent"),
		Language:                 strPtr("language"),
		ResistFingerprinting:     boolPtr("resist_fingerprinting"),
		FingerprintingProtection: boolPtr("fingerprinting_protection"),
		DisableWebgl:             boolPtr("disable_webgl"),
		WindowSize:               strPtr("window_size"),
	}
}

func redirectDetail(w http.ResponseWriter, r *http.Request, id, saved string, applyErr error) {
	q := url.Values{}
	if saved != "" {
		q.Set("saved", saved)
	}
	if applyErr != nil {
		q.Set("error", applyErr.Error())
	}
	http.Redirect(w, r, "/browsers/"+url.PathEscape(id)+"?"+q.Encode(), http.StatusSeeOther)
}

func renderTemplate(w http.ResponseWriter, tpl *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = tpl.Execute(w, data)
}

var pageHead = `
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Artel Hub</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link href="https://fonts.googleapis.com/css2?family=Comfortaa:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500&display=swap" rel="stylesheet">
<style>
  :root {
    color-scheme: dark;
    --bg: #000;
    --bg-card: #0d0d0d;
    --bg-elevated: #141414;
    --bg-input: #111;
    --bg-hover: rgb(255 255 255 / 4%);
    --coral: #FF4B3E;
    --coral-dim: rgb(255 75 62 / 12%);
    --coral-border: rgb(255 75 62 / 40%);
    --glow: 0 0.625rem 1.75rem -0.75rem rgb(255 75 62 / 35%);
    --text: rgb(255 255 255 / 92%);
    --text-2: rgb(255 255 255 / 58%);
    --text-3: rgb(255 255 255 / 40%);
    --border: rgb(255 255 255 / 7%);
    --border-light: rgb(255 255 255 / 12%);
  }
  * { box-sizing: border-box; }
  body { font-family: Comfortaa, -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; background: var(--bg); color: var(--text); margin: 0; font-size: 14px; line-height: 1.5; }
  a { color: inherit; }
  code, .mono { font-family: 'JetBrains Mono', ui-monospace, monospace; font-size: 0.86em; }
  header.topbar { height: 3.5rem; background: #0d0d0d; border-bottom: 1px solid var(--border); display: flex; align-items: center; padding: 0 1.5rem; }
  .brand { text-decoration: none; font-weight: 700; font-size: 1.05rem; letter-spacing: 0.01em; display: flex; align-items: center; gap: 0.5rem; }
  .brand-dot { width: 0.625rem; height: 0.625rem; border-radius: 999px; background: var(--coral); box-shadow: 0 0 0.75rem rgb(255 75 62 / 60%); display: inline-block; }
  .brand-sub { color: var(--text-3); font-weight: 400; font-size: 0.85rem; margin-left: 0.25rem; padding-left: 0.75rem; border-left: 1px solid var(--border-light); }
  main { max-width: 56rem; margin: 2rem auto; padding: 0 1.25rem; }
  .crumbs { font-size: 0.8rem; color: var(--text-3); margin-bottom: 1.25rem; display: flex; align-items: center; gap: 0.5rem; }
  .crumbs a { color: var(--text-2); text-decoration: none; }
  .crumbs a:hover { color: var(--coral); }
  h1 { font-size: 1.35rem; font-weight: 600; margin: 0 0 1.25rem; }
  h2 { font-size: 1rem; font-weight: 600; margin: 0; }
  .card { background: var(--bg-card); border: 1px solid var(--border); border-radius: 1rem; padding: 1.25rem 1.5rem; margin-bottom: 0.875rem; }
  .banner-card { background: var(--bg-card); border: 1px solid var(--border); border-radius: 1rem; padding: 1.375rem 1.5rem; text-decoration: none; display: flex; align-items: center; gap: 1.1rem; transition: background 0.15s, border-color 0.15s; }
  .banner-card:hover { background: var(--bg-elevated); border-color: var(--coral-border); }
  .icon-chip { width: 2.75rem; height: 2.75rem; border-radius: 0.875rem; background: var(--coral-dim); border: 1px solid var(--coral-border); box-shadow: var(--glow); display: flex; align-items: center; justify-content: center; color: var(--coral); font-size: 1.25rem; flex-shrink: 0; }
  .banner-body { flex: 1; }
  .banner-sub { color: var(--text-2); font-size: 0.82rem; margin-top: 0.2rem; }
  .chevron { color: var(--text-3); font-size: 1.35rem; }
  .browser-row { display: flex; align-items: center; justify-content: space-between; gap: 1rem; text-decoration: none; transition: background 0.15s, border-color 0.15s; }
  .browser-row:hover { background: var(--bg-elevated); border-color: var(--border-light); }
  .browser-meta { display: flex; flex-direction: column; gap: 0.3rem; }
  .muted { color: var(--text-2); font-size: 0.82rem; }
  .tertiary { color: var(--text-3); font-size: 0.78rem; }
  .status { display: inline-flex; align-items: center; gap: 0.45rem; font-size: 0.78rem; color: var(--text-2); padding: 0.2rem 0.7rem; border-radius: 999px; background: var(--bg-elevated); border: 1px solid var(--border-light); }
  .status .dot { width: 0.45rem; height: 0.45rem; border-radius: 999px; background: var(--text-3); }
  .status.running .dot { background: #4ade80; box-shadow: 0 0 0.5rem rgb(74 222 128 / 50%); }
  label { display: block; font-weight: 500; font-size: 0.85rem; color: var(--text-2); margin: 1rem 0 0.4rem; }
  label.check { font-weight: 400; color: var(--text); display: flex; align-items: center; gap: 0.6rem; margin: 0.7rem 0; }
  label.check input { margin: 0; accent-color: var(--coral); width: 1rem; height: 1rem; }
  input[type=text] { width: 100%; background: var(--bg-input); color: var(--text); border: 1px solid var(--border-light); border-radius: 0.625rem; padding: 0.6rem 0.8rem; font-size: 0.88rem; outline: none; transition: border-color 0.15s, box-shadow 0.15s; }
  input[type=text]:focus { border-color: var(--coral); box-shadow: 0 0 0 3px var(--coral-dim); }
  .btn-primary { display: inline-flex; align-items: center; gap: 0.5rem; margin-top: 1.25rem; background: #FF4B3E; color: #fff; text-decoration: none; border: none; border-radius: 999px; padding: 0.6rem 1.25rem; font-size: 0.88rem; font-family: inherit; font-weight: 600; cursor: pointer; box-shadow: var(--glow); }
  .btn-primary:hover { filter: brightness(1.06); }
  .btn-primary.disabled { background: var(--bg-elevated); color: var(--text-3); border: 1px solid var(--border-light); box-shadow: none; cursor: not-allowed; pointer-events: none; }
  .btn-secondary { display: inline-flex; align-items: center; background: var(--bg-elevated); color: var(--text); border: 1px solid var(--border-light); border-radius: 999px; padding: 0.35rem 0.85rem; font-size: 0.78rem; font-family: inherit; cursor: pointer; }
  .btn-secondary:hover { border-color: var(--coral-border); color: #fff; }
  .pass-row { display: flex; align-items: center; flex-wrap: wrap; gap: 0.55rem; margin-top: 1rem; padding-top: 1rem; border-top: 1px solid var(--border); }
  .pass-value { font-family: 'JetBrains Mono', ui-monospace, monospace; font-size: 0.88rem; background: var(--bg-input); border: 1px solid var(--border); border-radius: 0.5rem; padding: 0.3rem 0.65rem; min-width: 9.5rem; }
  .pass-msg { color: #ff8a80; font-size: 0.78rem; display: none; margin-left: 0.25rem; }
  .section-title { font-size: 0.8rem; font-weight: 600; text-transform: uppercase; letter-spacing: 0.08em; color: var(--text-3); margin-top: 1.5rem; padding-top: 1.25rem; border-top: 1px solid var(--border); }
  .notice { padding: 0.7rem 1rem; border-radius: 0.75rem; margin-bottom: 1rem; font-size: 0.84rem; }
  .notice.ok { background: rgb(74 222 128 / 10%); color: #4ade80; border: 1px solid rgb(74 222 128 / 25%); }
  .notice.err { background: var(--coral-dim); color: #ff8a80; border: 1px solid var(--coral-border); }
  .vnc-link { font-family: 'JetBrains Mono', ui-monospace, monospace; font-size: 0.8rem; color: var(--text-2); text-decoration: none; margin-left: 0.9rem; }
  .vnc-link:hover { color: var(--coral); }
  .remote-bar { margin-top: 1rem; display: flex; align-items: center; flex-wrap: wrap; }
</style>
</head>
<body>
<header class="topbar"><a class="brand" href="/"><span class="brand-dot"></span>Artel<span class="brand-sub">Hub</span></a></header>
<main>
`

var pageFoot = `</main></body></html>`

var servicesTpl = template.Must(template.New("services").Parse(pageHead + `
<h1>Services</h1>
<a class="banner-card" href="/browsers">
  <div class="icon-chip">&#9678;</div>
  <div class="banner-body">
    <h2>Browsers</h2>
    <div class="banner-sub">Manage Firefox browser containers and their fingerprint settings</div>
  </div>
  <div class="chevron">&rsaquo;</div>
</a>
` + pageFoot))

var browsersTpl = template.Must(template.New("browsers").Parse(pageHead + `
<div class="crumbs"><a href="/">Services</a><span>/</span><span>Browsers</span></div>
<h1>Browsers</h1>
{{if .Error}}<div class="notice err">{{.Error}}</div>{{end}}
<form class="card" method="post" action="/browsers/new">
  <h2>Add browser</h2>
  <label for="new-name">Container name (optional)</label>
  <input type="text" id="new-name" name="name" value="{{.Form.Get "name"}}">
  <div class="section-title">Fingerprint settings</div>
  <label for="new-user-agent">User agent</label>
  <input type="text" id="new-user-agent" name="user_agent" value="{{.Form.Get "user_agent"}}">
  <label for="new-language">Language (Accept-Language)</label>
  <input type="text" id="new-language" name="language" value="{{.Form.Get "language"}}">
  <label class="check"><input type="checkbox" name="resist_fingerprinting" {{if .Form.Get "resist_fingerprinting"}}checked{{end}}> Resist fingerprinting (privacy.resistFingerprinting)</label>
  <label class="check"><input type="checkbox" name="fingerprinting_protection" {{if .Form.Get "fingerprinting_protection"}}checked{{end}}> Fingerprinting protection (privacy.fingerprintingProtection)</label>
  <label class="check"><input type="checkbox" name="disable_webgl" {{if .Form.Get "disable_webgl"}}checked{{end}}> Disable WebGL (webgl.disabled)</label>
  <label for="new-window-size">Window size (e.g. 1440x900)</label>
  <input type="text" id="new-window-size" name="window_size" value="{{.Form.Get "window_size"}}">
  <button class="btn-primary" type="submit">Create browser</button>
</form>
{{range .Browsers}}
  <a class="card browser-row" href="/browsers/{{.ContainerId}}">
    <div class="browser-meta">
      <h2>{{.Name}}</h2>
      <div class="muted">{{.ContainerName}} &middot; <code class="mono">{{.ShortId}}</code></div>
    </div>
    <span class="status {{if .IsRunning}}running{{end}}"><span class="dot"></span>{{.State}}</span>
  </a>
{{else}}
  {{if not .Error}}<div class="card muted">No browser containers found (label <code>artel.browser=true</code>).</div>{{end}}
{{end}}
` + pageFoot))

var detailTpl = template.Must(template.New("detail").Parse(pageHead + `
<div class="crumbs"><a href="/">Services</a><span>/</span><a href="/browsers">Browsers</a><span>/</span><span>{{.Browser.Name}}</span></div>
<h1>{{.Browser.Name}}</h1>
<div class="card">
  <div class="muted">{{.Browser.ContainerName}} &middot; <code class="mono">{{.Browser.ShortId}}</code></div>
  <div class="remote-bar" style="margin-top:0.75rem">
    <span class="status {{if .Browser.IsRunning}}running{{end}}"><span class="dot"></span>{{.Browser.State}}</span>
  </div>
</div>
{{if .Saved}}<div class="notice ok">Settings saved.</div>{{end}}
{{if .Opened}}<div class="notice ok">Remote control opened &mdash; connect with password if prompted</div>{{end}}
{{if .Error}}<div class="notice err">{{.Error}}</div>{{end}}
<div class="card">
  <h2>Remote control</h2>
  <div class="remote-bar" style="gap:0.6rem">
  {{if .Browser.VncUrl}}
    <a class="btn-primary" style="margin-top:0" href="/browsers/{{.Browser.ContainerId}}/open-remote">Open via VNC</a>
    <a class="vnc-link" href="{{.VncHref}}">{{.Browser.VncUrl}}</a>
  {{else}}
    <span class="btn-primary disabled" style="margin-top:0" aria-disabled="true">Open via VNC</span>
  {{end}}
  {{if .Browser.NoVncUrl}}
    <a class="btn-secondary" style="margin-top:0;padding:0.6rem 1.1rem;font-size:0.88rem" href="{{.Browser.NoVncUrl}}" target="_blank" rel="noopener">Open in browser</a>
  {{else}}
    <span class="btn-secondary" style="margin-top:0;opacity:0.5;cursor:not-allowed" aria-disabled="true">Open in browser</span>
  {{end}}
  </div>
  {{if not .Browser.VncUrl}}
  <div class="tertiary" style="margin-top:0.6rem">VNC port 5900 is not published on this container</div>
  {{end}}
  <div class="pass-row" id="vnc-pass-box" data-endpoint="/browsers/{{.Browser.ContainerId}}/vnc-password">
    <span class="muted">Password</span>
    <span class="pass-value" id="vnc-pass-value">&bull;&bull;&bull;&bull;&bull;&bull;&bull;&bull;</span>
    <button type="button" class="btn-secondary" id="vnc-reveal-btn">Reveal</button>
    <button type="button" class="btn-secondary" id="vnc-copy-btn">Copy password</button>
    <span class="pass-msg" id="vnc-pass-msg" role="status"></span>
  </div>
</div>
<script>
(function () {
  var box = document.getElementById('vnc-pass-box');
  var out = document.getElementById('vnc-pass-value');
  var revealBtn = document.getElementById('vnc-reveal-btn');
  var copyBtn = document.getElementById('vnc-copy-btn');
  var msg = document.getElementById('vnc-pass-msg');
  var mask = '••••••••';
  var cached = null;
  var shown = false;
  var copyTimer = null;

  function fetchPassword() {
    return fetch(box.dataset.endpoint, { headers: { 'Accept': 'application/json' } }).then(function (res) {
      if (!res.ok) { throw new Error('http ' + res.status); }
      return res.json();
    }).then(function (data) {
      if (!data || !data.password) { throw new Error('empty'); }
      cached = data.password;
      msg.style.display = 'none';
      return cached;
    }).catch(function (err) {
      cached = null;
      msg.textContent = 'VNC password not available';
      msg.style.display = 'inline-block';
      throw err;
    });
  }

  revealBtn.addEventListener('click', function () {
    if (shown) {
      shown = false;
      out.textContent = mask;
      revealBtn.textContent = 'Reveal';
      return;
    }
    (cached ? Promise.resolve(cached) : fetchPassword()).then(function (pw) {
      out.textContent = pw;
      shown = true;
      revealBtn.textContent = 'Hide';
    }).catch(function () {});
  });

  function fallbackCopy(text) {
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); } catch (e) {}
    document.body.removeChild(ta);
  }

  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text).catch(function () { fallbackCopy(text); });
    }
    fallbackCopy(text);
    return Promise.resolve();
  }

  copyBtn.addEventListener('click', function () {
    (cached ? Promise.resolve(cached) : fetchPassword()).then(function (pw) {
      return copyText(pw);
    }).then(function () {
      copyBtn.textContent = 'Copied';
      if (copyTimer) { clearTimeout(copyTimer); }
      copyTimer = setTimeout(function () { copyBtn.textContent = 'Copy password'; }, 1500);
    }).catch(function () {});
  });
})();
</script>
<form class="card" method="post" action="/browsers/{{.Browser.ContainerId}}">
  <h2>General</h2>
  <label for="name">Display name</label>
  <input type="text" id="name" name="name" value="{{.Browser.Name}}">

  <div class="section-title">Fingerprint settings</div>
  <label for="user_agent">User agent</label>
  <input type="text" id="user_agent" name="user_agent" placeholder="Mozilla/5.0 ..." value="{{.Browser.Fingerprint.UserAgent}}">

  <label for="language">Language (Accept-Language)</label>
  <input type="text" id="language" name="language" placeholder="en-US,en;q=0.9" value="{{.Browser.Fingerprint.Language}}">

  <label class="check"><input type="checkbox" name="resist_fingerprinting" {{if .Browser.Fingerprint.ResistFingerprinting}}checked{{end}}> Resist fingerprinting (privacy.resistFingerprinting)</label>
  <label class="check"><input type="checkbox" name="fingerprinting_protection" {{if .Browser.Fingerprint.FingerprintingProtection}}checked{{end}}> Fingerprinting protection (privacy.fingerprintingProtection)</label>
  <label class="check"><input type="checkbox" name="disable_webgl" {{if .Browser.Fingerprint.DisableWebgl}}checked{{end}}> Disable WebGL (webgl.disabled)</label>

  <label for="window_size">Window size (e.g. 1440x900)</label>
  <input type="text" id="window_size" name="window_size" placeholder="1440x900" value="{{.Browser.Fingerprint.WindowSize}}">

  <button class="btn-primary" type="submit">Save settings</button>
</form>
` + pageFoot))
