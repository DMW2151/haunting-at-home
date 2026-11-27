package main

import (
	_ "embed"
	"encoding/json"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

//go:embed stories.html
var storiesHTML string

// page is the stories page. It lists the finds newest first, each with its
// date.
var page = template.Must(template.New("stories").Parse(storiesHTML))

// stories serves the finds newest first, as a page at /stories and as
// JSON at /stories.json. ?q= keeps only the finds whose text contains it,
// ignoring case. ?n= sets how many finds to show, 200 by default.
func (a *archive) stories(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if err != nil || n < 1 {
		n = 200
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	a.mu.Lock()
	finds := slices.Clone(a.finds)
	a.mu.Unlock()
	if q != "" {
		lower := strings.ToLower(q)
		finds = slices.DeleteFunc(finds, func(f find) bool {
			return !strings.Contains(strings.ToLower(f.Text), lower)
		})
	}
	matched := len(finds)
	finds = finds[max(0, matched-n):]
	slices.Reverse(finds)
	if r.URL.Path == "/stories.json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(finds)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, map[string]any{"Q": q, "Finds": finds})
}
