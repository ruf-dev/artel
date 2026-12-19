package browserhub

import (
	"html/template"
	"net/http"
	"net/url"
	"strings"
)

func NewHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIndex)
	mux.HandleFunc("/services", handleIndex)
	mux.HandleFunc("/browsers", handleBrowserList)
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
	}
	if err != nil {
		data["Error"] = err.Error()
	}
	renderTemplate(w, browsersTpl, data)
}

func handleBrowserDetail(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimPrefix(r.URL.Path, "/browsers/")
	if ref == "" || strings.Contains(ref, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		handleBrowserSave(w, r, ref)
		return
	}
	b, err := Get(r.Context(), ref)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	renderTemplate(w, detailTpl, map[string]any{
		"Browser": b,
		"Saved":   r.URL.Query().Get("saved") == "1",
		"Error":   r.URL.Query().Get("error"),
	})
}

func handleBrowserSave(w http.ResponseWriter, r *http.Request, ref string) {
	if err := r.ParseForm(); err != nil {
		redirectDetail(w, r, ref, "", err)
		return
	}
	strPtr := func(key string) *string { v := r.FormValue(key); return &v }
	boolPtr := func(key string) *bool {
		v := r.FormValue(key) == "on" || r.FormValue(key) == "true"
		return &v
	}
	patch := Patch{
		Name:                     strPtr("name"),
		UserAgent:                strPtr("user_agent"),
		Language:                 strPtr("language"),
		ResistFingerprinting:     boolPtr("resist_fingerprinting"),
		FingerprintingProtection: boolPtr("fingerprinting_protection"),
		DisableWebgl:             boolPtr("disable_webgl"),
		WindowSize:               strPtr("window_size"),
	}
	b, _, err := Apply(r.Context(), ref, patch)
	if err != nil {
		redirectDetail(w, r, ref, "", err)
		return
	}
	redirectDetail(w, r, b.ContainerId, "1", nil)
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
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #f6f7f9; color: #1c1e21; margin: 0; }
  header { background: #fff; border-bottom: 1px solid #e2e5ea; padding: 14px 28px; font-weight: 600; font-size: 18px; }
  header a { color: inherit; text-decoration: none; }
  main { max-width: 880px; margin: 28px auto; padding: 0 20px; }
  .card { background: #fff; border: 1px solid #e2e5ea; border-radius: 10px; padding: 20px 24px; margin-bottom: 14px; display: block; text-decoration: none; color: inherit; }
  a.card:hover { border-color: #4b6bfb; }
  h1 { font-size: 22px; margin: 0 0 16px; }
  h2 { font-size: 17px; margin: 0 0 6px; }
  .muted { color: #667085; font-size: 13px; }
  .badge { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 12px; background: #eceff3; color: #475467; }
  .badge.running { background: #dcfae6; color: #067647; }
  label { display: block; font-weight: 500; font-size: 14px; margin: 14px 0 5px; }
  label.check { font-weight: 400; display: flex; align-items: center; gap: 8px; }
  label.check input { margin: 0; }
  input[type=text] { width: 100%; box-sizing: border-box; padding: 8px 10px; border: 1px solid #cfd4dc; border-radius: 6px; font-size: 14px; }
  button { margin-top: 20px; background: #4b6bfb; color: #fff; border: none; border-radius: 6px; padding: 9px 18px; font-size: 14px; cursor: pointer; }
  .notice { padding: 11px 14px; border-radius: 8px; margin-bottom: 16px; font-size: 14px; }
  .notice.ok { background: #ecfdf3; color: #067647; border: 1px solid #abefc6; }
  .notice.err { background: #fef3f2; color: #b42318; border: 1px solid #fecdca; }
  .back { display: inline-block; margin-bottom: 16px; font-size: 13px; color: #4b6bfb; text-decoration: none; }
</style>
</head>
<body><header><a href="/">Artel Hub</a></header><main>
`

var pageFoot = `</main></body></html>`

var servicesTpl = template.Must(template.New("services").Parse(pageHead + `
<h1>Services</h1>
<a class="card" href="/browsers">
  <h2>Browsers</h2>
  <div class="muted">Manage Firefox browser containers and their fingerprint settings</div>
</a>
` + pageFoot))

var browsersTpl = template.Must(template.New("browsers").Parse(pageHead + `
<h1>Browsers</h1>
{{if .Error}}<div class="notice err">Docker error: {{.Error}}</div>{{end}}
{{if .Browsers}}
  {{range .Browsers}}
  <a class="card" href="/browsers/{{.ContainerId}}">
    <h2>{{.Name}} <span class="badge {{if .IsRunning}}running{{end}}">{{.State}}</span></h2>
    <div class="muted">Container: {{.ContainerName}} &middot; ID: {{.ShortId}}</div>
  </a>
  {{end}}
{{else if not .Error}}
  <div class="card muted">No browser containers found (label <code>artel.browser=true</code>).</div>
{{end}}
` + pageFoot))

var detailTpl = template.Must(template.New("detail").Parse(pageHead + `
<a class="back" href="/browsers">&larr; All browsers</a>
<h1>{{.Browser.Name}}</h1>
<div class="muted" style="margin-bottom:12px">Container: {{.Browser.ContainerName}} &middot; ID: {{.Browser.ShortId}} &middot; Status: {{.Browser.State}}</div>
{{if .Saved}}<div class="notice ok">Settings saved.</div>{{end}}
{{if .Error}}<div class="notice err">{{.Error}}</div>{{end}}
<form class="card" method="post" action="/browsers/{{.Browser.ContainerId}}">
  <label for="name">Display name</label>
  <input type="text" id="name" name="name" value="{{.Browser.Name}}">

  <label for="user_agent">User agent</label>
  <input type="text" id="user_agent" name="user_agent" placeholder="Mozilla/5.0 ..." value="{{.Browser.Fingerprint.UserAgent}}">

  <label for="language">Language (Accept-Language)</label>
  <input type="text" id="language" name="language" placeholder="en-US,en;q=0.9" value="{{.Browser.Fingerprint.Language}}">

  <label class="check"><input type="checkbox" name="resist_fingerprinting" {{if .Browser.Fingerprint.ResistFingerprinting}}checked{{end}}> Resist fingerprinting (privacy.resistFingerprinting)</label>
  <label class="check"><input type="checkbox" name="fingerprinting_protection" {{if .Browser.Fingerprint.FingerprintingProtection}}checked{{end}}> Fingerprinting protection (privacy.fingerprintingProtection)</label>
  <label class="check"><input type="checkbox" name="disable_webgl" {{if .Browser.Fingerprint.DisableWebgl}}checked{{end}}> Disable WebGL (webgl.disabled)</label>

  <label for="window_size">Window size (e.g. 1440x900)</label>
  <input type="text" id="window_size" name="window_size" placeholder="1440x900" value="{{.Browser.Fingerprint.WindowSize}}">

  <button type="submit">Save settings</button>
</form>
` + pageFoot))
