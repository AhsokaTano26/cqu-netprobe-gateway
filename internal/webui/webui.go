// Package webui holds the template plumbing shared by the authenticated admin UI
// and the public portal. Keeping it here rather than inside either UI is what
// makes the authentication boundary a package boundary: internal/portal never
// has the session middleware in scope, so a public route cannot be accidentally
// authenticated, and an admin route cannot accidentally lose its guard.
package webui

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"time"
)

// The template pattern is a glob rather than a list of names so a new shared
// partial is picked up just by existing; Parse still names each file it wants,
// because a template set only gets the ones it asks for.
//
//go:embed templates/*.html static/*
var assets embed.FS

// PageData is the layout's view model. The portal leaves Username and CSRF
// empty; a single structure keeps one render path for both UIs.
type PageData struct {
	Title    string
	Username string
	CSRF     string
	Error    string
	Pages    map[string]any
	// PublicPage names which public page this is, and the topbar offers the
	// visitor the *other* one. Naming the current page rather than listing the
	// links is what keeps a page from rendering a button to itself, and what
	// makes the two ends of the site symmetric: from the form you get the list,
	// from the list you get the form.
	//
	// Opt-in, and deliberately not inferred from "no Username": the one-shot token
	// page is anonymous too, and it is the only place a plaintext token ever
	// exists. A link inviting the visitor off that page can cost them the
	// credential for good, so the page that must not have navigation has to be the
	// one that says so. Every other anonymous page sets this.
	PublicPage string
	// Year is the copyright year in the footer. Render fills it with the
	// current one when it is zero, so nobody has to bump a literal every
	// January; a page sets it only to pin the value, which is what a test does.
	Year int
}

// The values PageData.PublicPage accepts. An unrecognised value renders no
// navigation rather than a wrong one, so a typo at a call site costs a missing
// button and never a self-link.
const (
	PublicNone     = ""
	PublicRegister = "register"
	PublicProbes   = "probes"
)

// Templates maps a page file name to a parsed template set with the layout applied.
type Templates map[string]*template.Template

var funcs = template.FuncMap{
	"formatTime": FormatTime,
	"formatAge":  FormatAge,
	"join":       join,
}

// FormatTime renders a timestamp for display. The zero time and the Unix epoch
// render as an em dash rather than 1970: "never" and "1970" are different facts,
// and a bogus epoch reads as real data on a dashboard.
func FormatTime(tm time.Time) string {
	if tm.IsZero() || tm.Unix() <= 0 {
		return "—"
	}
	return tm.UTC().Format("2006-01-02 15:04:05 UTC")
}

// FormatAge renders how long ago tm was, or 从未 if it never happened.
func FormatAge(tm time.Time, now time.Time) string {
	if tm.IsZero() || tm.Unix() <= 0 {
		return "从未"
	}
	d := now.Sub(tm).Round(time.Second)
	if d < 0 {
		d = 0
	}
	return d.String() + " 前"
}

func join(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}

// Parse builds one template set per page: the shared layout plus the calling
// package's page files. Each page file contains only a {{define "content"}}
// block, which the layout renders.
//
// pageFS is the caller's own embed.FS; its files live in a different package
// directory, which is why this cannot be one ParseFS call.
func Parse(pageFS fs.FS, pages ...string) (Templates, error) {
	out := make(Templates, len(pages))
	for _, page := range pages {
		t := template.New("layout.html").Funcs(funcs)

		var err error
		// pageFS holds the calling package's pages; these two come from webui, so
		// every page can reference the shared pager without its package owning a
		// copy of it.
		if t, err = t.ParseFS(assets, "templates/layout.html", "templates/pager.html"); err != nil {
			return nil, err
		}
		if t, err = t.ParseFS(pageFS, page); err != nil {
			return nil, err
		}
		out[page] = t
	}
	return out, nil
}

// Render writes a page. Rendering happens into a buffer first, so a template
// failure produces a clean 500 instead of a half-written body under a status
// that has already been committed.
func Render(w http.ResponseWriter, status int, t Templates, page string, data PageData) {
	tmpl, ok := t[page]
	if !ok {
		http.Error(w, "template not found", http.StatusInternalServerError)
		return
	}
	if data.Year == 0 {
		// Filled here rather than by each caller: Render is the one funnel every
		// page goes through, so this cannot be forgotten on a new page.
		data.Year = time.Now().Year()
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "layout.html", data); err != nil {
		// The buffer absorbed the partial render, so nothing of the page has
		// reached w. Status only: a failure must not write a body it cannot
		// retract, and an empty 500 leaks neither partial HTML nor internals.
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// StaticHandler serves the shared stylesheet. Both UIs link /static/app.css, so
// this is registered once on the public listener rather than per UI.
func StaticHandler() http.Handler {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return http.StripPrefix("/static/", http.FileServer(http.FS(sub)))
}
